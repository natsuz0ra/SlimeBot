package weixin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type config struct {
	AccountID string
	Token     string
	BaseURL   string
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    config
	client *http.Client
	tokens platforms.ContextCache[string]
	cursor string
}

type result struct {
	Ret     int
	Errcode int
}

func (r result) ok() bool { return r.Ret == 0 && r.Errcode == 0 }

type item struct {
	Type int
	Text struct{ Text string } `json:"text_item"`
}

type update struct {
	ID       json.Number `json:"message_id"`
	ClientID string      `json:"client_id"`
	From     string      `json:"from_user_id"`
	Type     int         `json:"message_type"`
	Token    string      `json:"context_token"`
	Items    []item      `json:"item_list"`
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{cfg: config{BaseURL: platforms.WeixinDefaultBaseURL}, client: platforms.AdapterHTTPClient(70 * time.Second)}
	r, err := platforms.NewAdapterRuntime("weixin", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	if a.cfg.BaseURL == "" {
		a.cfg.BaseURL = platforms.WeixinDefaultBaseURL
	}
	a.cfg.BaseURL, err = iLinkOrigin(a.cfg.BaseURL)
	if err != nil {
		return nil, platforms.PublicConnectionError("Invalid WeChat iLink API URL.")
	}
	a.AdapterRuntime = r
	a.AdapterSender.Send = a.send
	return a, nil
}

func (a *adapter) post(ctx context.Context, endpoint string, payload map[string]any, output any) error {
	var uin [4]byte
	_, _ = rand.Read(uin[:])
	n := uint32(uin[0])<<24 | uint32(uin[1])<<16 | uint32(uin[2])<<8 | uint32(uin[3])
	h := platforms.Bearer(a.cfg.Token)
	h.Set("AuthorizationType", "ilink_bot_token")
	h.Set("X-WECHAT-UIN", base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(n), 10))))
	h.Set("iLink-App-Id", "bot")
	h.Set("iLink-App-ClientVersion", "131584")
	payload["base_info"] = map[string]string{"channel_version": "2.2.0"}
	return platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.cfg.BaseURL+"/ilink/bot/"+endpoint, h, payload, output)
}

func (a *adapter) TestConnection(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var response result
	if err := a.post(ctx, "getconfig", map[string]any{"ilink_user_id": a.cfg.AccountID}, &response); err != nil {
		return err
	}
	if !response.ok() {
		return platforms.PublicConnectionError("WeChat iLink rejected the authentication probe.")
	}
	return nil
}

func (a *adapter) Start(ctx context.Context) error {
	return a.StartWorker(ctx, a.poll)
}

func (a *adapter) poll(ctx context.Context) {
	var backoff platforms.PlatformBackoff
	timeout := 40 * time.Second
	for ctx.Err() == nil {
		var updates struct {
			result
			Cursor   string   `json:"get_updates_buf"`
			Timeout  int      `json:"longpolling_timeout_ms"`
			Messages []update `json:"msgs"`
		}
		request, cancel := context.WithTimeout(ctx, timeout)
		err := a.post(request, "getupdates", map[string]any{"get_updates_buf": a.cursor}, &updates)
		cancel()
		if err != nil || !updates.ok() {
			if ctx.Err() != nil {
				return
			}
			a.Connected(platforms.PublicConnectionError("WeChat iLink polling failed. Retrying."))
			if !backoff.Wait(ctx) {
				return
			}
			continue
		}
		a.Connected(nil)
		backoff.Reset()
		if updates.Cursor != "" {
			a.cursor = updates.Cursor
		}
		if updates.Timeout > 0 {
			timeout = min(65*time.Second, time.Duration(updates.Timeout)*time.Millisecond+5*time.Second)
		}
		for _, message := range updates.Messages {
			a.inbound(message)
		}
		if len(updates.Messages) == 0 && !platforms.SleepPlatform(ctx, 150*time.Millisecond) {
			return
		}
	}
}

func (a *adapter) inbound(m update) {
	if m.Type != 1 || m.From == "" || m.From == a.cfg.AccountID {
		return
	}
	var parts []string
	for _, i := range m.Items {
		if i.Type == 1 && strings.TrimSpace(i.Text.Text) != "" {
			parts = append(parts, i.Text.Text)
		}
	}
	if len(parts) == 0 {
		return
	}
	id := m.ID.String()
	if id == "" || id == "0" {
		id = m.ClientID
	}
	message := platforms.InboundMessage{ChatID: m.From, SenderID: m.From, MessageID: id, Text: strings.Join(parts, "\n")}
	if a.Policy.Allows(message) && m.Token != "" {
		a.tokens.Put(m.From, m.Token)
	}
	a.Dispatch(message, a, nil)
}

func (a *adapter) send(ctx context.Context, chat, text string, _ map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, true)), func(chunk string) error {
		token := a.tokens.Get(chat)
		message := map[string]any{"from_user_id": "", "to_user_id": chat, "client_id": "slimebot-" + platforms.NewRequestID(), "message_type": 2, "message_state": 2,
			"item_list": []any{map[string]any{"type": 1, "text_item": map[string]string{"text": chunk}}}}
		if token != "" {
			message["context_token"] = token
		}
		var response result
		if err := a.post(ctx, "sendmessage", map[string]any{"msg": message}, &response); err != nil {
			return err
		}
		if token != "" && (response.Ret == -14 || response.Errcode == -14 || response.Ret == -2 || response.Errcode == -2) {
			a.tokens.Update(chat, func(value string) string {
				if value == token {
					return ""
				}
				return value
			})
			delete(message, "context_token")
			if fresh := a.tokens.Get(chat); fresh != "" {
				message["context_token"] = fresh
			}
			response = result{}
			if err := a.post(ctx, "sendmessage", map[string]any{"msg": message}, &response); err != nil {
				return err
			}
		}
		if !response.ok() {
			return platforms.PublicConnectionError("WeChat iLink rejected the message.")
		}
		return nil
	})
}
