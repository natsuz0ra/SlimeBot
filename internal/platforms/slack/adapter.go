package slack

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type config struct{ AppToken, BotToken string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg       config
	client    *http.Client
	api       string
	self, bot string
}

type envelope struct {
	ID      string `json:"envelope_id"`
	Type    string
	Payload json.RawMessage
}

type slackFile struct {
	ID, Name, Mimetype string
	URL                string `json:"url_private"`
	Download           string `json:"url_private_download"`
}

type message struct {
	Type, Subtype, User, Channel, Text, TS string
	ChannelType                            string `json:"channel_type"`
	ThreadTS                               string `json:"thread_ts"`
	BotID                                  string `json:"bot_id"`
	Files                                  []slackFile
}

type credentials struct {
	OK     bool
	UserID string `json:"user_id"`
	BotID  string `json:"bot_id"`
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second), api: "https://slack.com/api"}
	rt, err := platforms.NewAdapterRuntime("slack", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send, SendButtons: a.buttons}
	return a, nil
}

func (a *adapter) auth(ctx context.Context) (credentials, error) {
	var output credentials
	err := a.post(ctx, "auth.test", a.cfg.BotToken, nil, &output)
	if err == nil && (!output.OK || output.UserID == "") {
		err = platforms.PublicConnectionError("Slack rejected the bot token.")
	}
	return output, err
}

func (a *adapter) open(ctx context.Context) (string, error) {
	var result struct {
		OK  bool
		URL string
	}
	if err := a.post(ctx, "apps.connections.open", a.cfg.AppToken, nil, &result); err != nil {
		return "", err
	}
	if !result.OK || !(strings.HasPrefix(result.URL, "wss://") || strings.HasPrefix(result.URL, "ws://")) {
		return "", platforms.PublicConnectionError("Slack rejected the app token or did not return a Socket Mode endpoint.")
	}
	return result.URL, nil
}

func (a *adapter) TestConnection(ctx context.Context) error {
	if _, err := a.auth(ctx); err != nil {
		return err
	}
	_, err := a.open(ctx)
	return err
}

func (a *adapter) Start(ctx context.Context) error {
	identity, err := a.auth(ctx)
	if err != nil {
		return err
	}
	a.self, a.bot = identity.UserID, identity.BotID
	return a.StartSocket(ctx, func(ctx context.Context) (*platforms.Socket, error) {
		endpoint, err := a.open(ctx)
		if err != nil {
			return nil, err
		}
		return platforms.DialPlatformSocket(ctx, endpoint, nil)
	}, a.read)
}

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	pong := func(s string) error {
		_ = socket.SetReadDeadline(time.Now().Add(2 * time.Minute))
		return socket.WriteControl(10, []byte(s), time.Now().Add(8*time.Second))
	}
	socket.SetPingHandler(pong)
	for {
		_ = socket.SetReadDeadline(time.Now().Add(2 * time.Minute))
		var e envelope
		if socket.ReadJSON(&e) != nil {
			return
		}
		if e.Type == "disconnect" {
			return
		}
		if e.ID != "" && socket.JSON(ctx, map[string]string{"envelope_id": e.ID}) != nil {
			return
		}
		switch e.Type {
		case "events_api":
			var payload struct {
				Event   message
				EventID string `json:"event_id"`
			}
			if json.Unmarshal(e.Payload, &payload) == nil {
				a.inbound(payload.EventID, payload.Event)
			}
		case "interactive":
			a.interactive(e.ID, e.Payload)
		case "slash_commands":
			a.slashCommand(e.ID, e.Payload)
		}
	}
}

func (a *adapter) slashCommand(id string, raw []byte) {
	var command struct {
		Command, Text string
		ChannelID     string `json:"channel_id"`
		UserID        string `json:"user_id"`
		TriggerID     string `json:"trigger_id"`
	}
	if json.Unmarshal(raw, &command) != nil || command.Command != "/slimebot" {
		return
	}
	if command.TriggerID != "" {
		id = command.TriggerID
	}
	text := strings.TrimPrefix(strings.TrimSpace(command.Text), "/")
	a.Dispatch(platforms.InboundMessage{ChatID: command.ChannelID, SenderID: command.UserID, MessageID: "slash:" + id,
		IsGroup: !strings.HasPrefix(command.ChannelID, "D"), IsMentioned: true, Text: "/" + text}, a, nil)
}

func (a *adapter) inbound(eventID string, e message) {
	if e.Type != "message" && e.Type != "app_mention" || e.User == a.self || e.BotID != "" ||
		e.Subtype != "" && e.Subtype != "file_share" && e.Subtype != "thread_broadcast" {
		return
	}
	mention := "<@" + a.self + ">"
	addressed := e.Type == "app_mention" || a.self != "" && strings.Contains(e.Text, mention)
	text := e.Text
	if a.self != "" {
		text = strings.ReplaceAll(text, mention, "")
	}
	id := e.TS
	if id == "" {
		id = eventID
	}
	thread := e.ThreadTS
	group := e.ChannelType != "im" && !strings.HasPrefix(e.Channel, "D")
	// If a channel mention starts a thread, all resulting replies stay in that thread.
	if thread == "" && group {
		thread = e.TS
	}
	m := platforms.InboundMessage{ChatID: e.Channel, SenderID: e.User, MessageID: id, ThreadID: thread, IsGroup: group,
		IsMentioned: addressed, Text: strings.TrimSpace(text), Metadata: map[string]string{"thread": thread}}
	var prepare func(context.Context, *platforms.InboundMessage) error
	if len(e.Files) > 0 {
		prepare = func(ctx context.Context, m *platforms.InboundMessage) error {
			var files []platforms.PlatformMedia
			for _, f := range e.Files {
				link := f.Download
				if link == "" {
					link = f.URL
				}
				if !platforms.HTTPSHost(link, "slack.com", "slack-files.com") {
					continue
				}
				files = append(files, platforms.PlatformMedia{ID: f.ID, Name: f.Name, MIME: f.Mimetype, Source: "file", URL: link, Headers: platforms.Bearer(a.cfg.BotToken)})
			}
			return a.DownloadMedia(ctx, a.client, m, files)
		}
	}
	a.Dispatch(m, a, prepare)
}

func (a *adapter) interactive(id string, raw []byte) {
	var event struct {
		Type          string
		User, Channel struct{ ID string }
		Container     struct {
			ChannelID string `json:"channel_id"`
			ThreadTS  string `json:"thread_ts"`
		}
		Message struct {
			ThreadTS string `json:"thread_ts"`
		}
		Actions []struct {
			Type, Value string
			ID          string `json:"action_id"`
			TS          string `json:"action_ts"`
		}
	}
	if json.Unmarshal(raw, &event) != nil || event.Type != "block_actions" {
		return
	}
	chat := event.Channel.ID
	if chat == "" {
		chat = event.Container.ChannelID
	}
	thread := event.Message.ThreadTS
	if thread == "" {
		thread = event.Container.ThreadTS
	}
	for _, action := range event.Actions {
		if action.Type == "button" && (action.ID == "slimebot_approve" || action.ID == "slimebot_reject") {
			if action.TS != "" {
				id = action.TS
			}
			if id != "" {
				id = "button:" + id
			}
			a.ApproveInThread(chat, thread, event.User.ID, id, action.Value)
			return
		}
	}
}

func (a *adapter) post(ctx context.Context, path, token string, input, output any) error {
	return platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/"+path, platforms.Bearer(token), input, output)
}

func (a *adapter) deliver(ctx context.Context, payload map[string]any, meta map[string]string) error {
	if thread := meta["thread"]; thread != "" {
		payload["thread_ts"] = thread
	}
	var result struct{ OK bool }
	if err := a.post(ctx, "chat.postMessage", a.cfg.BotToken, payload, &result); err != nil {
		return err
	}
	if !result.OK {
		return platforms.PublicConnectionError("Slack rejected the message.")
	}
	return nil
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), platforms.MarkdownToSlackMrkdwn(text)), func(chunk string) error {
		return a.deliver(ctx, map[string]any{"channel": chat, "text": chunk, "mrkdwn": true, "unfurl_links": false, "unfurl_media": false}, meta)
	})
}

func (a *adapter) buttons(ctx context.Context, chat, text, approve, reject string, meta map[string]string) error {
	button := func(label, style, id, value string) any {
		return map[string]any{"type": "button", "action_id": id, "style": style, "text": map[string]string{"type": "plain_text", "text": label}, "value": value}
	}
	return a.deliver(ctx, map[string]any{"channel": chat, "text": text, "blocks": []any{
		map[string]string{"type": "markdown", "text": text},
		map[string]any{"type": "actions", "elements": []any{button(platforms.ApprovalText(ctx, "同意", "Approve"), "primary", "slimebot_approve", approve), button(platforms.ApprovalText(ctx, "拒绝", "Reject"), "danger", "slimebot_reject", reject)}},
	}}, meta)
}
