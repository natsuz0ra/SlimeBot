package line

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type config struct {
	ChannelAccessToken string
	ChannelSecret      string
}

type replyToken struct {
	id       string
	received time.Time
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg          config
	client       *http.Client
	api, dataAPI string
	replies      platforms.ContextCache[replyToken]
}

type event struct {
	Type           string
	WebhookEventID string
	ReplyToken     string
	Timestamp      int64
	Source         struct{ Type, UserID, GroupID, RoomID string }
	Message        struct {
		Type, ID, Text, FileName string
		Mention                  struct {
			Mentionees []struct {
				Index, Length int
				IsSelf        bool
			}
		}
	}
	Postback struct{ Data string }
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second), api: "https://api.line.me/v2/bot", dataAPI: "https://api-data.line.me/v2/bot"}
	r, err := platforms.NewAdapterRuntime("line", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = r
	a.AdapterSender = platforms.AdapterSender{Send: a.send, SendButtons: a.buttons}
	return a, nil
}

func (a *adapter) TestConnection(ctx context.Context) error {
	return platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/info", platforms.Bearer(a.cfg.ChannelAccessToken), nil, nil)
}

func (a *adapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if !platforms.WebhookMethod(w, r, http.MethodPost) {
		return
	}
	body, ok := platforms.ReadWebhook(w, r)
	if !ok {
		return
	}
	mac := hmac.New(sha256.New, []byte(a.cfg.ChannelSecret))
	_, _ = mac.Write(body)
	signature, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Line-Signature"))
	if a.cfg.ChannelSecret == "" || err != nil || !hmac.Equal(mac.Sum(nil), signature) {
		http.Error(w, "Invalid signature", http.StatusUnauthorized)
		return
	}
	var payload struct{ Events []event }
	if json.Unmarshal(body, &payload) != nil {
		http.Error(w, "Invalid LINE event", http.StatusBadRequest)
		return
	}
	for _, e := range payload.Events {
		a.inbound(e)
	}
	w.WriteHeader(http.StatusOK)
}

func (a *adapter) inbound(e event) {
	chat := e.Source.UserID
	switch e.Source.Type {
	case "group":
		chat = e.Source.GroupID
	case "room":
		chat = e.Source.RoomID
	case "user":
	default:
		return
	}
	if e.Type == "postback" {
		a.Approve(chat, e.Source.UserID, "button:"+e.WebhookEventID, e.Postback.Data)
		return
	}
	if e.Type != "message" {
		return
	}
	m := platforms.InboundMessage{ChatID: chat, SenderID: e.Source.UserID, MessageID: e.Message.ID, IsGroup: e.Source.Type != "user", Text: e.Message.Text}
	if m.MessageID == "" {
		m.MessageID = e.WebhookEventID
	}
	for _, target := range e.Message.Mention.Mentionees {
		if target.IsSelf {
			m.IsMentioned = true
			break
		}
	}
	if m.IsMentioned {
		// LINE mention positions refer to UTF-16 offsets. Bot mentions typically lead the request.
		for _, mention := range e.Message.Mention.Mentionees {
			if mention.IsSelf && mention.Index == 0 && mention.Length > 0 {
				left := mention.Length
				for offset, r := range m.Text {
					if left <= 0 {
						m.Text = strings.TrimSpace(m.Text[offset:])
						break
					}
					left--
					if r > 0xffff {
						left--
					}
				}
				if left == 0 && strings.HasPrefix(m.Text, "@") && !strings.Contains(m.Text, " ") {
					m.Text = ""
				}
				break
			}
		}
	}
	var prepare func(context.Context, *platforms.InboundMessage) error
	switch e.Message.Type {
	case "text":
	case "image", "video", "audio", "file":
		if e.Message.ID == "" {
			return
		}
		media := platforms.PlatformMedia{ID: e.Message.ID, Name: e.Message.FileName, Source: e.Message.Type,
			URL: a.dataAPI + "/message/" + url.PathEscape(e.Message.ID) + "/content", Headers: platforms.Bearer(a.cfg.ChannelAccessToken)}
		prepare = func(ctx context.Context, m *platforms.InboundMessage) error {
			return a.DownloadMedia(ctx, a.client, m, []platforms.PlatformMedia{media})
		}
	default:
		return
	}
	if e.ReplyToken != "" && a.Policy.Allows(m) && chat != "" {
		received := time.Now()
		if e.Timestamp > 0 && time.UnixMilli(e.Timestamp).Before(received) {
			received = time.UnixMilli(e.Timestamp)
		}
		a.replies.Put(chat, replyToken{e.ReplyToken, received})
		m.Metadata = map[string]string{"replyToken": e.ReplyToken}
	}
	a.Dispatch(m, a, prepare)
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, true)), func(chunk string) error {
		return a.deliver(ctx, chat, map[string]any{"type": "text", "text": chunk}, meta)
	})
}

func (a *adapter) buttons(ctx context.Context, chat, text, approve, reject string, meta map[string]string) error {
	for _, chunk := range platforms.SplitPlatformText(a.Platform(), text) {
		if err := a.deliver(ctx, chat, map[string]any{"type": "text", "text": chunk}, meta); err != nil {
			return err
		}
	}
	payload := map[string]any{"type": "template", "altText": platforms.ApprovalText(ctx, "工具执行审批", "Tool execution approval"),
		"template": map[string]any{"type": "buttons", "text": platforms.ApprovalText(ctx, "允许执行此工具吗？", "Allow tool execution?"), "actions": []any{
			map[string]string{"type": "postback", "label": platforms.ApprovalText(ctx, "同意", "Approve"), "data": approve},
			map[string]string{"type": "postback", "label": platforms.ApprovalText(ctx, "拒绝", "Reject"), "data": reject},
		}}}
	return a.deliver(ctx, chat, payload, meta)
}

func (a *adapter) deliver(ctx context.Context, chat string, message any, meta map[string]string) error {
	if chat == "" {
		return platforms.PublicConnectionError("LINE chat ID is required.")
	}
	h := platforms.Bearer(a.cfg.ChannelAccessToken)
	push := func() error {
		return platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/message/push", h, map[string]any{"to": chat, "messages": []any{message}}, nil)
	}
	// Scheduled pushes must not consume a pending inbound reply token.
	if meta[platforms.ProactiveMetadataKey] == "true" {
		return push()
	}
	expected := meta["replyToken"]
	token := a.replies.Update(chat, func(t replyToken) replyToken {
		if expected == "" || t.id == expected {
			return replyToken{}
		}
		return t
	})
	if token.id != "" && (expected == "" || token.id == expected) && time.Since(token.received) < 55*time.Second {
		err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/message/reply", h, map[string]any{"replyToken": token.id, "messages": []any{message}}, nil)
		var status platforms.PlatformHTTPError
		if !errors.As(err, &status) || int(status) != http.StatusBadRequest {
			return err
		}
	}
	return push()
}
