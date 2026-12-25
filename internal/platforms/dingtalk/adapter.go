package dingtalk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

const messageTopic = "/v1.0/im/bot/messages/get"

type config struct {
	ClientID     string
	ClientSecret string
	WebhookURL   string
}

type callback struct {
	ID                        string `json:"msgId"`
	Conversation              string `json:"conversationId"`
	ConversationType          string
	SenderID                  string
	SenderStaffID             string
	SenderNick                string
	ChatbotUserID             string
	SessionWebhook            string
	SessionWebhookExpiredTime int64
	IsInAtList                bool
	MsgType                   string
	Text                      struct{ Content string }
}

type frame struct {
	Type    string
	Headers map[string]string
	Data    string
}

type endpoint struct{ Endpoint, Ticket string }

type replyRoute struct {
	url     string
	expires time.Time
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg     config
	client  *http.Client
	openURL string
	replies platforms.ContextCache[replyRoute]
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second), openURL: "https://api.dingtalk.com/v1.0/gateway/connections/open"}
	r, err := platforms.NewAdapterRuntime("dingtalk", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	if a.cfg.WebhookURL != "" && !validWebhook(a.cfg.WebhookURL) {
		return nil, platforms.PublicConnectionError("DingTalk webhook URL must use api.dingtalk.com or oapi.dingtalk.com over HTTPS.")
	}
	a.AdapterRuntime = r
	a.AdapterSender.Send = a.send
	return a, nil
}

func validWebhook(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && (u.Host == "api.dingtalk.com" || u.Host == "oapi.dingtalk.com") && strings.HasPrefix(u.Path, "/")
}

func (a *adapter) open(ctx context.Context) (string, error) {
	input := map[string]any{"clientId": a.cfg.ClientID, "clientSecret": a.cfg.ClientSecret,
		"subscriptions": []any{map[string]string{"type": "CALLBACK", "topic": messageTopic}}}
	var response endpoint
	if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.openURL, nil, input, &response); err != nil {
		return "", err
	}
	u, err := url.Parse(response.Endpoint)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "wss" && u.Scheme != "ws") || response.Ticket == "" {
		return "", platforms.PublicConnectionError("DingTalk did not return a valid Stream endpoint.")
	}
	q := u.Query()
	q.Set("ticket", response.Ticket)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (a *adapter) TestConnection(ctx context.Context) error { _, err := a.open(ctx); return err }

func (a *adapter) Start(ctx context.Context) error {
	return a.StartSocket(ctx, func(ctx context.Context) (*platforms.Socket, error) {
		endpoint, err := a.open(ctx)
		if err != nil {
			return nil, err
		}
		return platforms.DialPlatformSocket(ctx, endpoint, nil)
	}, a.read)
}

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	for {
		_ = socket.SetReadDeadline(time.Now().Add(2 * time.Minute))
		var f frame
		if socket.ReadJSON(&f) != nil {
			return
		}
		id, topic := f.Headers["messageId"], f.Headers["topic"]
		if f.Type == "SYSTEM" && (topic == "disconnect" || topic == "close") {
			return
		}
		if f.Type != "CALLBACK" && !(f.Type == "SYSTEM" && topic == "ping") {
			continue
		}
		data := f.Data
		if f.Type == "CALLBACK" {
			data = ""
		}
		if socket.JSON(ctx, map[string]any{"code": 200, "headers": map[string]string{"messageId": id, "contentType": "application/json"}, "message": "OK", "data": data}) != nil {
			return
		}
		if f.Type == "CALLBACK" && topic == messageTopic {
			var m callback
			if json.Unmarshal([]byte(f.Data), &m) == nil {
				a.inbound(id, m)
			}
		}
	}
}

func (a *adapter) inbound(id string, m callback) {
	if m.MsgType != "" && m.MsgType != "text" || m.ChatbotUserID != "" && m.SenderID == m.ChatbotUserID {
		return
	}
	sender := m.SenderStaffID
	if sender == "" {
		sender = m.SenderID
	}
	if m.ID == "" {
		m.ID = id
	}
	group := m.ConversationType == "2"
	message := platforms.InboundMessage{ChatID: m.Conversation, SenderID: sender, SenderName: m.SenderNick, MessageID: m.ID,
		IsGroup: group, IsMentioned: m.IsInAtList, Text: strings.TrimSpace(m.Text.Content)}
	if a.Policy.Allows(message) && validWebhook(m.SessionWebhook) {
		expires := time.Now().Add(time.Hour)
		if m.SessionWebhookExpiredTime > 0 {
			expires = time.UnixMilli(m.SessionWebhookExpiredTime)
		}
		if time.Now().Before(expires) {
			a.replies.Put(m.Conversation, replyRoute{m.SessionWebhook, expires})
			message.Metadata = map[string]string{"webhook": m.SessionWebhook, "expires": expires.Format(time.RFC3339Nano)}
		}
	}
	a.Dispatch(message, a, nil)
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), text), func(chunk string) error {
		route := a.replies.Get(chat)
		expires, _ := time.Parse(time.RFC3339Nano, meta["expires"])
		if validWebhook(meta["webhook"]) && time.Now().Before(expires) {
			route = replyRoute{meta["webhook"], expires}
		}
		target := a.cfg.WebhookURL
		if time.Now().Before(route.expires) {
			target = route.url
		}
		if target == "" {
			return platforms.PublicConnectionError("DingTalk has no active reply webhook for this conversation.")
		}
		title := dingTalkMarkdownTitle(chunk)
		payload := map[string]any{"msgtype": "markdown", "markdown": map[string]string{"title": title, "text": chunk}}
		if err := a.postMessage(ctx, target, payload); err != nil {
			if route.url == target && a.cfg.WebhookURL != "" && a.cfg.WebhookURL != target {
				if err := a.postMessage(ctx, a.cfg.WebhookURL, payload); err != nil {
					return err
				}
			} else {
				return err
			}
		}
		return nil
	})
}

func dingTalkMarkdownTitle(chunk string) string {
	for line := range strings.SplitSeq(chunk, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if plain := strings.TrimSpace(platforms.StripMarkdown(trimmed, false)); plain != "" {
				runes := []rune(plain)
				if len(runes) > 64 {
					return string(runes[:64])
				}
				return plain
			}
		}
		break
	}
	return "SlimeBot"
}

func (a *adapter) postMessage(ctx context.Context, endpoint string, payload any) error {
	var response struct{ ErrCode int }
	if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, nil, payload, &response); err != nil {
		return err
	}
	if response.ErrCode != 0 {
		return platforms.PublicConnectionError("DingTalk rejected the message.")
	}
	return nil
}
