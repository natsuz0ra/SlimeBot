package discord

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
)

const (
	defaultGateway = "wss://gateway.discord.gg"
	gatewayIntents = (1 << 9) | (1 << 12) | (1 << 15)
)

type config struct{ BotToken string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg                config
	client             *http.Client
	api                string
	self               string
	session, resumeURL string
	seq                atomic.Int64
	interval           time.Duration
}

type gatewayFrame struct {
	Op   int             `json:"op"`
	Data json.RawMessage `json:"d"`
	Seq  *int64          `json:"s"`
	Type string          `json:"t"`
}

type user struct {
	ID, Username, GlobalName string
	Bot                      bool
}
type message struct {
	ID, Content string
	Channel     string `json:"channel_id"`
	Guild       string `json:"guild_id"`
	Author      user
	Mentions    []user
	Attachments []struct {
		ID, URL, Filename string
		MIME              string `json:"content_type"`
	}
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second), api: "https://discord.com/api/v10"}
	rt, err := platforms.NewAdapterRuntime("discord", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.seq.Store(-1)
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send, SendButtons: a.buttons}
	return a, nil
}

func (a *adapter) auth() http.Header {
	return http.Header{"Authorization": {"Bot " + a.cfg.BotToken}}
}

func (a *adapter) identity(ctx context.Context) (string, error) {
	var identity user
	err := platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/users/@me", a.auth(), nil, &identity)
	if err != nil {
		return "", err
	}
	if identity.ID == "" {
		return "", platforms.PublicConnectionError("Discord did not return the bot user ID.")
	}
	return identity.ID, nil
}

func (a *adapter) TestConnection(ctx context.Context) error { _, err := a.identity(ctx); return err }

func (a *adapter) Start(ctx context.Context) error {
	id, err := a.identity(ctx)
	if err != nil {
		return err
	}
	a.self = id
	return a.StartSocket(ctx, a.connect, a.read)
}

func (a *adapter) connect(ctx context.Context) (*platforms.Socket, error) {
	endpoint := a.resumeURL
	if endpoint == "" {
		var gateway struct{ URL string }
		if platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/gateway/bot", a.auth(), nil, &gateway) == nil {
			endpoint = gateway.URL
		}
		if endpoint == "" {
			endpoint = defaultGateway
		}
	}
	u, err := url.Parse(endpoint)
	invalid := platforms.PublicConnectionError("Discord did not return a valid Gateway endpoint.")
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "wss" && u.Scheme != "ws") {
		return nil, invalid
	}
	q := u.Query()
	q.Set("v", "10")
	q.Set("encoding", "json")
	u.RawQuery = q.Encode()
	socket, err := platforms.DialPlatformSocket(ctx, u.String(), nil)
	if err != nil {
		return nil, err
	}
	_ = socket.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello gatewayFrame
	var data struct {
		Interval int `json:"heartbeat_interval"`
	}
	if socket.ReadJSON(&hello) != nil || hello.Op != 10 || json.Unmarshal(hello.Data, &data) != nil || data.Interval <= 0 {
		_ = socket.Close()
		return nil, platforms.PublicConnectionError("Discord Gateway did not complete Hello.")
	}
	a.interval = time.Duration(min(data.Interval, 300000)) * time.Millisecond
	op := 2
	var identify any = map[string]any{"token": a.cfg.BotToken, "intents": gatewayIntents,
		"properties": map[string]string{"os": runtime.GOOS, "browser": "SlimeBot", "device": "SlimeBot"}}
	if a.session != "" && a.seq.Load() >= 0 {
		op = 6
		identify = map[string]any{"token": a.cfg.BotToken, "session_id": a.session, "seq": a.seq.Load()}
	}
	if err := socket.JSON(ctx, map[string]any{"op": op, "d": identify}); err != nil {
		_ = socket.Close()
		return nil, err
	}
	return socket, nil
}

func (a *adapter) reset() {
	a.session, a.resumeURL = "", ""
	a.seq.Store(-1)
}

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	var awaiting atomic.Bool
	ping := func(ctx context.Context) error {
		var sequence any
		if s := a.seq.Load(); s >= 0 {
			sequence = s
		}
		awaiting.Store(true)
		return socket.JSON(ctx, map[string]any{"op": 1, "d": sequence})
	}
	stop := platforms.RunSocketHeartbeat(ctx, socket, a.interval, func(ctx context.Context) error {
		if awaiting.Load() {
			return platforms.PublicConnectionError("Discord Gateway missed a heartbeat acknowledgement.")
		}
		return ping(ctx)
	})
	defer stop()
	for {
		_ = socket.SetReadDeadline(time.Now().Add(2*a.interval + 10*time.Second))
		var f gatewayFrame
		if err := socket.ReadJSON(&f); err != nil {
			if websocket.IsCloseError(err, 4007, 4009) {
				a.reset()
			}
			return
		}
		if f.Seq != nil {
			a.seq.Store(*f.Seq)
		}
		switch f.Op {
		case 0:
			switch f.Type {
			case "READY":
				var ready struct {
					Session     string `json:"session_id"`
					Resume      string `json:"resume_gateway_url"`
					Application struct{ ID string }
				}
				if json.Unmarshal(f.Data, &ready) == nil {
					a.session, a.resumeURL = ready.Session, ready.Resume
					if ready.Application.ID != "" {
						a.Control(func(ctx context.Context) { a.registerCommands(ctx, ready.Application.ID) })
					}
				}
			case "MESSAGE_CREATE":
				var e message
				if json.Unmarshal(f.Data, &e) == nil {
					a.inbound(e)
				}
			case "INTERACTION_CREATE":
				a.interaction(f.Data)
			}
		case 1:
			if ping(ctx) != nil {
				return
			}
		case 7:
			return
		case 9:
			var resume bool
			_ = json.Unmarshal(f.Data, &resume)
			if !resume {
				a.reset()
			}
			return
		case 11:
			awaiting.Store(false)
		}
	}
}

func (a *adapter) inbound(e message) {
	if e.Author.Bot || e.Author.ID == a.self {
		return
	}
	text := e.Content
	mentioned := false
	if a.self != "" {
		for _, target := range e.Mentions {
			if target.ID == a.self {
				mentioned = true
				break
			}
		}
		if mentioned {
			text = strings.NewReplacer("<@"+a.self+">", "", "<@!"+a.self+">", "").Replace(text)
		}
	}
	m := platforms.InboundMessage{ChatID: e.Channel, SenderID: e.Author.ID, SenderName: e.Author.Username, MessageID: e.ID,
		IsGroup: e.Guild != "", IsMentioned: mentioned, Text: strings.TrimSpace(text)}
	var prepare func(context.Context, *platforms.InboundMessage) error
	if len(e.Attachments) > 0 {
		prepare = func(ctx context.Context, m *platforms.InboundMessage) error {
			var files []platforms.PlatformMedia
			for _, attachment := range e.Attachments {
				if !platforms.HTTPSHost(attachment.URL, "discordapp.com", "discordapp.net", "discord.com") {
					continue
				}
				files = append(files, platforms.PlatformMedia{ID: attachment.ID, Name: attachment.Filename, MIME: attachment.MIME, Source: "attachment", URL: attachment.URL})
			}
			return a.DownloadMedia(ctx, a.client, m, files)
		}
	}
	a.Dispatch(m, a, prepare)
}

func (a *adapter) interaction(raw []byte) {
	var e interactionEvent
	if json.Unmarshal(raw, &e) != nil || e.ID == "" || e.Token == "" {
		return
	}
	sender := e.Member.User
	if sender.ID == "" {
		sender = e.User
	}
	if e.Type == 2 && e.Data.Name == "slimebot" {
		a.nativeCommand(e, sender)
		return
	}
	if e.Type != 3 || e.Data.Component != 2 {
		return
	}
	if platforms.IsCommandChoice(e.Data.CustomID) {
		a.commandChoice(e, sender)
		return
	}
	if !strings.HasPrefix(e.Data.CustomID, "ap:") && !strings.HasPrefix(e.Data.CustomID, "rj:") {
		return
	}
	a.Control(func(ctx context.Context) {
		_ = a.ackInteraction(ctx, e, 6, "")
		a.Approve(e.Channel, sender.ID, "button:"+e.ID, e.Data.CustomID)
	})
}

func (a *adapter) send(ctx context.Context, chat, text string, _ map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), text), func(chunk string) error {
		return a.deliver(ctx, chat, chunk, nil)
	})
}

func (a *adapter) buttons(ctx context.Context, chat, text, approve, reject string, meta map[string]string) error {
	chunks := platforms.SplitPlatformText(a.Platform(), text)
	for _, chunk := range chunks[:max(0, len(chunks)-1)] {
		if err := a.deliver(ctx, chat, chunk, nil); err != nil {
			return err
		}
	}
	text = platforms.ApprovalText(ctx, "允许执行此工具吗？", "Allow tool execution?")
	if len(chunks) > 0 {
		text = chunks[len(chunks)-1]
	}
	components := []any{map[string]any{"type": 1, "components": []any{discordButton(platforms.ApprovalText(ctx, "同意", "Approve"), approve, 3), discordButton(platforms.ApprovalText(ctx, "拒绝", "Reject"), reject, 4)}}}
	return a.deliver(ctx, chat, text, components)
}

func (a *adapter) deliver(ctx context.Context, chat, text string, components []any) error {
	return platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/channels/"+url.PathEscape(chat)+"/messages", a.auth(), discordMessagePayload(text, components), nil)
}

func discordButton(label, id string, style int) map[string]any {
	return map[string]any{"type": 2, "label": label, "style": style, "custom_id": id}
}

func discordMessagePayload(text string, components []any) map[string]any {
	payload := map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}}}
	if components != nil {
		payload["components"] = components
	}
	return payload
}
