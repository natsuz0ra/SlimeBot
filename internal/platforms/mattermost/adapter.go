package mattermost

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
)

type config struct{ ServerURL, Token, ReplyMode string }

type identity struct{ ID, Username string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    config
	client *http.Client
	self   identity
}

var mention = regexp.MustCompile(`(?i)(^|[^a-z0-9_.@-])@([a-z0-9_.-]+)`)

type event struct {
	Event, Status string
	SeqReply      int `json:"seq_reply"`
	Data          struct {
		Post        string
		ChannelType string `json:"channel_type"`
		SenderName  string `json:"sender_name"`
	}
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second)}
	rt, err := platforms.NewAdapterRuntime("mattermost", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	a.cfg.ServerURL = strings.TrimRight(a.cfg.ServerURL, "/")
	return a, nil
}

func (a *adapter) identify(ctx context.Context) (identity, error) {
	var self identity
	err := platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.cfg.ServerURL+"/api/v4/users/me", platforms.Bearer(a.cfg.Token), nil, &self)
	if err == nil && (self.ID == "" || self.Username == "") {
		err = platforms.PublicConnectionError("Mattermost did not return the bot identity.")
	}
	return self, err
}

func (a *adapter) TestConnection(ctx context.Context) error {
	_, err := a.identify(ctx)
	return err
}

func (a *adapter) Start(ctx context.Context) error {
	self, err := a.identify(ctx)
	if err != nil {
		return err
	}
	a.self = self
	return a.StartSocket(ctx, a.connect, a.read)
}

func (a *adapter) connect(ctx context.Context) (*platforms.Socket, error) {
	endpoint, err := platforms.PlatformSocketURL(a.cfg.ServerURL, "/api/v4/websocket")
	if err != nil {
		return nil, err
	}
	socket, err := platforms.DialPlatformSocket(ctx, endpoint, nil)
	if err != nil {
		return nil, err
	}
	_ = socket.SetReadDeadline(time.Now().Add(15 * time.Second))
	err = socket.JSON(ctx, map[string]any{"seq": 1, "action": "authentication_challenge", "data": map[string]string{"token": a.cfg.Token}})
	if err == nil {
		for {
			var e event
			if socket.ReadJSON(&e) != nil {
				break
			}
			if e.SeqReply == 1 {
				if e.Status == "OK" {
					return socket, nil
				}
				break
			}
		}
	}
	_ = socket.Close()
	return nil, platforms.PublicConnectionError("Mattermost WebSocket authentication failed.")
}

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	socket.SetPongHandler(func(string) error { return socket.SetReadDeadline(time.Now().Add(75 * time.Second)) })
	stop := platforms.RunSocketHeartbeat(ctx, socket, 30*time.Second, func(ctx context.Context) error {
		return socket.Write(ctx, websocket.PingMessage, nil)
	})
	defer stop()
	_ = socket.SetReadDeadline(time.Now().Add(75 * time.Second))
	for {
		var e event
		if socket.ReadJSON(&e) != nil {
			return
		}
		if m, ok := a.message(e); ok {
			a.Dispatch(m, a, nil)
		}
	}
}

func (a *adapter) message(e event) (platforms.InboundMessage, bool) {
	var p struct {
		ID, Message, Type string
		UserID            string `json:"user_id"`
		ChannelID         string `json:"channel_id"`
		RootID            string `json:"root_id"`
	}
	if e.Event != "posted" || json.Unmarshal([]byte(e.Data.Post), &p) != nil ||
		p.UserID == a.self.ID || p.Type != "" && p.Type != "custom_slash_command" || strings.TrimSpace(p.Message) == "" {
		return platforms.InboundMessage{}, false
	}
	thread := p.RootID
	if thread == "" && a.cfg.ReplyMode == "thread" {
		thread = p.ID
	}
	mentioned := false
	message := mention.ReplaceAllStringFunc(p.Message, func(target string) string {
		prefix, username, _ := strings.Cut(target, "@")
		name := strings.TrimRight(username, ".")
		if strings.EqualFold(name, a.self.Username) {
			mentioned = true
			return prefix + username[len(name):]
		}
		return target
	})
	message = strings.TrimSpace(message)
	return platforms.InboundMessage{ChatID: p.ChannelID, SenderID: p.UserID, SenderName: e.Data.SenderName,
		MessageID: p.ID, ThreadID: thread, IsGroup: e.Data.ChannelType != "D",
		IsMentioned: mentioned, Text: message, Metadata: map[string]string{"root_id": thread}}, message != ""
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), text), func(chunk string) error {
		input := map[string]string{"channel_id": chat, "message": chunk}
		if root := meta["root_id"]; root != "" && (a.cfg.ReplyMode == "thread" || meta[platforms.ProactiveMetadataKey] == "true") {
			input["root_id"] = root
		}
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.cfg.ServerURL+"/api/v4/posts", platforms.Bearer(a.cfg.Token), input, nil); err != nil {
			return err
		}
		return nil
	})
}
