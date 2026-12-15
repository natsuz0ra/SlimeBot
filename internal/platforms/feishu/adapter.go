package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type config struct {
	AppID, AppSecret, Domain, ConnectionMode, EncryptKey, VerificationToken string
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg     config
	client  *http.Client
	api     string
	token   platforms.ExpiringToken
	bot     identity
	service uint64
	ping    time.Duration
}

type identity struct {
	OpenID  string `json:"open_id"`
	UserID  string `json:"user_id"`
	UnionID string `json:"union_id"`
}

type eventPayload struct {
	Header struct {
		EventID string `json:"event_id"`
		Type    string `json:"event_type"`
		Token   string
		AppID   string `json:"app_id"`
	}
	Type, Challenge, Token string
	Event                  json.RawMessage
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second), cfg: config{Domain: "feishu", ConnectionMode: "websocket"}}
	rt, err := platforms.NewAdapterRuntime("feishu", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	switch a.cfg.Domain {
	case "feishu", "":
		a.api = "https://open.feishu.cn"
	case "lark":
		a.api = "https://open.larksuite.com"
	default:
		return nil, platforms.PublicConnectionError("Invalid Feishu API domain.")
	}
	switch a.cfg.ConnectionMode {
	case "websocket", "":
		a.cfg.ConnectionMode = "websocket"
	case "webhook":
		if a.cfg.EncryptKey == "" && a.cfg.VerificationToken == "" {
			return nil, platforms.PublicConnectionError("Feishu webhook mode requires a verification token or encrypt key.")
		}
	default:
		return nil, platforms.PublicConnectionError("Invalid Feishu connection mode.")
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send, SendButtons: a.buttons}
	return a, nil
}

func (a *adapter) access(ctx context.Context) (string, error) {
	return a.token.Get(ctx, func(ctx context.Context) (string, time.Duration, error) {
		var response struct {
			Code, Expire int
			Token        string `json:"tenant_access_token"`
		}
		payload := map[string]string{"app_id": a.cfg.AppID, "app_secret": a.cfg.AppSecret}
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/open-apis/auth/v3/tenant_access_token/internal", nil, payload, &response); err != nil {
			return "", 0, err
		}
		if response.Code != 0 {
			return "", 0, platforms.PublicConnectionError("Feishu rejected the app credentials.")
		}
		return response.Token, time.Duration(response.Expire) * time.Second, nil
	})
}

func (a *adapter) botInfo(ctx context.Context) (identity, error) {
	access, err := a.access(ctx)
	if err != nil {
		return identity{}, err
	}
	var response struct {
		Code int
		Bot  identity
	}
	err = platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/open-apis/bot/v3/info", platforms.Bearer(access), nil, &response)
	if err != nil {
		return identity{}, err
	}
	if response.Code != 0 || (response.Bot.OpenID == "" && response.Bot.UserID == "") {
		return identity{}, platforms.PublicConnectionError("Feishu bot information is unavailable. Enable the app bot capability.")
	}
	return response.Bot, nil
}

func (a *adapter) TestConnection(ctx context.Context) error { _, err := a.botInfo(ctx); return err }

func (a *adapter) Start(ctx context.Context) error {
	bot, err := a.botInfo(ctx)
	if err != nil {
		return err
	}
	a.bot = bot
	if a.cfg.ConnectionMode == "webhook" {
		return a.AdapterRuntime.Start(ctx)
	}
	return a.StartSocket(ctx, a.connect, a.read)
}

type messageEvent struct {
	Sender struct {
		ID   identity `json:"sender_id"`
		Type string   `json:"sender_type"`
	}
	Message struct {
		ID       string `json:"message_id"`
		ChatID   string `json:"chat_id"`
		ThreadID string `json:"thread_id"`
		ChatType string `json:"chat_type"`
		Type     string `json:"message_type"`
		Content  string
		Mentions []struct {
			Key, Name string
			ID        identity
		}
	}
}

func (a *adapter) handle(e eventPayload, frameType string, raw []byte) {
	switch e.Header.Type {
	case "im.message.receive_v1":
		var event messageEvent
		if json.Unmarshal(e.Event, &event) == nil {
			a.inbound(e.Header.EventID, event)
		}
	case "card.action.trigger":
		a.card(e.Header.EventID, e.Event)
	default:
		if frameType == "card" || e.Type == "card.action.trigger" {
			a.card(e.Header.EventID, raw)
		}
	}
}

func (a *adapter) card(id string, payload []byte) {
	var e struct {
		OpenID     string `json:"open_id"`
		OpenChatID string `json:"open_chat_id"`
		Operator   identity
		Context    struct {
			OpenChatID string `json:"open_chat_id"`
		}
		Action struct {
			Value struct{ Approval, Thread string }
		}
	}
	if json.Unmarshal(payload, &e) != nil {
		return
	}
	chat, sender := e.Context.OpenChatID, e.Operator.OpenID
	if chat == "" {
		chat = e.OpenChatID
	}
	if sender == "" {
		sender = e.OpenID
	}
	if id != "" {
		id = "button:" + id
	}
	a.ApproveInThread(chat, e.Action.Value.Thread, sender, id, e.Action.Value.Approval)
}

func (a *adapter) inbound(eventID string, e messageEvent) {
	if e.Sender.Type != "user" && e.Sender.Type != "" || a.isSelf(e.Sender.ID) {
		return
	}
	chat := e.Message
	var content struct {
		Text     string
		ImageKey string `json:"image_key"`
		FileKey  string `json:"file_key"`
		FileName string `json:"file_name"`
	}
	if json.Unmarshal([]byte(chat.Content), &content) != nil {
		return
	}
	sender := e.Sender.ID.OpenID
	if sender == "" {
		sender = e.Sender.ID.UserID
	}
	m := platforms.InboundMessage{ChatID: chat.ChatID, SenderID: sender, MessageID: chat.ID, ThreadID: chat.ThreadID,
		IsGroup: chat.ChatType != "p2p", Text: content.Text, Metadata: map[string]string{"messageID": chat.ID, "threadID": chat.ThreadID}}
	if m.MessageID == "" {
		m.MessageID = eventID
	}
	for _, mention := range chat.Mentions {
		if a.isSelf(mention.ID) {
			m.IsMentioned = true
			m.Text = strings.ReplaceAll(m.Text, mention.Key, "")
		} else if mention.Key != "" && mention.Name != "" {
			m.Text = strings.ReplaceAll(m.Text, mention.Key, "@"+mention.Name)
		}
	}
	m.Text = strings.TrimSpace(m.Text)
	var prepare func(context.Context, *platforms.InboundMessage) error
	var mediaID, mediaType string
	switch chat.Type {
	case "text":
	case "image":
		mediaID, mediaType = content.ImageKey, "image"
	case "file":
		mediaID, mediaType = content.FileKey, "file"
	default:
		return
	}
	if mediaID != "" && chat.ID != "" {
		prepare = func(ctx context.Context, m *platforms.InboundMessage) error {
			if a.Deps.Uploads == nil {
				return nil
			}
			token, err := a.access(ctx)
			if err != nil {
				return err
			}
			endpoint := a.api + "/open-apis/im/v1/messages/" + url.PathEscape(chat.ID) + "/resources/" + url.PathEscape(mediaID) + "?type=" + mediaType
			media := platforms.PlatformMedia{ID: mediaID, Name: content.FileName, Source: mediaType, URL: endpoint, Headers: platforms.Bearer(token)}
			return a.DownloadMedia(ctx, a.client, m, []platforms.PlatformMedia{media})
		}
	}
	a.Dispatch(m, a, prepare)
}

func (a *adapter) isSelf(id identity) bool {
	return id.OpenID != "" && id.OpenID == a.bot.OpenID || id.UserID != "" && id.UserID == a.bot.UserID || id.UnionID != "" && id.UnionID == a.bot.UnionID
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), text), func(chunk string) error {
		plain := platforms.StripMarkdown(chunk, true)
		if plain != chunk {
			card := map[string]any{
				"schema": "2.0",
				"body": map[string]any{"elements": []map[string]string{
					{"tag": "markdown", "content": chunk},
				}},
			}
			err := a.deliver(ctx, chat, "interactive", card, meta)
			var status platforms.PlatformHTTPError
			if err == nil {
				return nil
			}
			if !errors.Is(err, errMessageRejected) && (!errors.As(err, &status) ||
				(status != http.StatusBadRequest && status != http.StatusForbidden && status != http.StatusUnprocessableEntity)) {
				return err
			}
		}
		if plain == "" {
			return nil
		}
		return a.deliver(ctx, chat, "text", map[string]string{"text": plain}, meta)
	})
}

const errMessageRejected = platforms.PublicConnectionError("Feishu rejected the message.")

func (a *adapter) buttons(ctx context.Context, chat, text, approve, reject string, meta map[string]string) error {
	button := func(label, style, data string) any {
		return map[string]any{"tag": "button", "text": map[string]string{"tag": "plain_text", "content": label},
			"type": style, "value": map[string]string{"approval": data, "thread": meta["threadID"]}}
	}
	content := map[string]any{"elements": []any{
		map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": text}},
		map[string]any{"tag": "action", "actions": []any{button(platforms.ApprovalText(ctx, "同意", "Approve"), "primary", approve), button(platforms.ApprovalText(ctx, "拒绝", "Reject"), "danger", reject)}},
	}}
	return a.deliver(ctx, chat, "interactive", content, meta)
}

func (a *adapter) deliver(ctx context.Context, chat, kind string, content any, meta map[string]string) error {
	data, err := json.Marshal(content)
	if err != nil {
		return platforms.PublicConnectionError("Invalid Feishu message content.")
	}
	endpoint := a.api + "/open-apis/im/v1/messages?receive_id_type=chat_id"
	payload := map[string]any{"receive_id": chat, "msg_type": kind, "content": string(data)}
	if thread := meta["threadID"]; thread != "" {
		messageID := meta["messageID"]
		if messageID == "" {
			messageID = thread
			if strings.HasPrefix(thread, "omt_") {
				messageID, err = a.threadMessageID(ctx, chat, thread)
				if err != nil {
					return err
				}
			}
		}
		endpoint = a.api + "/open-apis/im/v1/messages/" + url.PathEscape(messageID) + "/reply"
		delete(payload, "receive_id")
		payload["reply_in_thread"] = true
	}
	return a.token.RetryWithFreshToken(ctx, a.access, func(access string, _ bool) (bool, error) {
		var response struct{ Code int }
		err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, platforms.Bearer(access), payload, &response)
		var status platforms.PlatformHTTPError
		if errors.As(err, &status) && int(status) == http.StatusUnauthorized || response.Code == 99991663 || response.Code == 99991668 {
			return true, platforms.PublicConnectionError("Feishu rejected the access token.")
		}
		if err != nil {
			return false, err
		}
		if response.Code != 0 {
			return false, errMessageRejected
		}
		return false, nil
	})
}

func (a *adapter) threadMessageID(ctx context.Context, chat, thread string) (string, error) {
	query := url.Values{"container_id_type": {"thread"}, "container_id": {thread}, "page_size": {"1"}}
	var id string
	err := a.token.RetryWithFreshToken(ctx, a.access, func(access string, _ bool) (bool, error) {
		var response struct {
			Code int
			Data struct {
				Items []struct {
					ID     string `json:"message_id"`
					ChatID string `json:"chat_id"`
				}
			}
		}
		endpoint := a.api + "/open-apis/im/v1/messages?" + query.Encode()
		err := platforms.PlatformJSON(ctx, a.client, http.MethodGet, endpoint, platforms.Bearer(access), nil, &response)
		var status platforms.PlatformHTTPError
		if errors.As(err, &status) && int(status) == http.StatusUnauthorized || response.Code == 99991663 || response.Code == 99991668 {
			return true, platforms.PublicConnectionError("Feishu rejected the access token.")
		}
		if err != nil {
			return false, err
		}
		if response.Code != 0 || len(response.Data.Items) == 0 || response.Data.Items[0].ID == "" {
			return false, platforms.PublicConnectionError("Feishu could not resolve a reply message for this thread.")
		}
		item := response.Data.Items[0]
		if item.ChatID != "" && item.ChatID != chat {
			return false, platforms.PublicConnectionError("The Feishu thread does not belong to the destination chat.")
		}
		id = item.ID
		return false, nil
	})
	return id, err
}
