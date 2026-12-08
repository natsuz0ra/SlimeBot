package bluebubbles

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type config struct{ ServerURL, Password string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    config
	client *http.Client
}

type chat struct{ GUID, ChatGUID string }

type event struct {
	Type, ChatGUID string
	Data           struct {
		GUID, Text, ChatGUID, Sender string
		IsFromMe, IsGroup            bool
		Handle                       struct{ Address string }
		Chats                        []chat
	}
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second)}
	rt, err := platforms.NewAdapterRuntime("bluebubbles", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	return a, nil
}

func (a *adapter) endpoint(path string) string {
	return strings.TrimRight(a.cfg.ServerURL, "/") + "/api/v1/" + path + "?" + url.Values{"password": {a.cfg.Password}}.Encode()
}

func (a *adapter) TestConnection(ctx context.Context) error {
	return platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.endpoint("server/info"), nil, nil, nil)
}

func (a *adapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if !platforms.WebhookMethod(w, r, http.MethodPost) {
		return
	}
	password := r.URL.Query().Get("password")
	if password == "" {
		password = r.Header.Get("password")
	}
	if password == "" {
		password = r.Header.Get("X-Password")
	}
	if a.cfg.Password == "" || subtle.ConstantTimeCompare([]byte(password), []byte(a.cfg.Password)) != 1 {
		http.Error(w, "Invalid password", http.StatusUnauthorized)
		return
	}
	body, ok := platforms.ReadWebhook(w, r)
	if !ok {
		return
	}
	var e event
	if json.Unmarshal(body, &e) != nil {
		http.Error(w, "Invalid BlueBubbles event", http.StatusBadRequest)
		return
	}
	if m, ok := e.message(); ok {
		a.Dispatch(m, a, nil)
	}
	w.WriteHeader(http.StatusOK)
}

func (e event) message() (platforms.InboundMessage, bool) {
	d := e.Data
	if e.Type != "new-message" || d.IsFromMe || strings.TrimSpace(d.Text) == "" {
		return platforms.InboundMessage{}, false
	}
	chatID := d.ChatGUID
	if chatID == "" {
		chatID = e.ChatGUID
	}
	if chatID == "" && len(d.Chats) > 0 {
		chatID = d.Chats[0].GUID
		if chatID == "" {
			chatID = d.Chats[0].ChatGUID
		}
	}
	sender := d.Handle.Address
	if sender == "" {
		sender = d.Sender
	}
	return platforms.InboundMessage{ChatID: chatID, SenderID: sender, MessageID: d.GUID, Text: d.Text,
		IsGroup: d.IsGroup || strings.Contains(chatID, ";+;")}, chatID != "" && sender != ""
}

func (a *adapter) send(ctx context.Context, chatID, text string, _ map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, true)), func(chunk string) error {
		input := map[string]string{"chatGuid": chatID, "tempGuid": platforms.NewRequestID(), "message": chunk}
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.endpoint("message/text"), nil, input, nil); err != nil {
			return err
		}
		return nil
	})
}
