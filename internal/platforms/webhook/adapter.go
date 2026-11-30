package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

const originHeader = "X-SlimeBot-Origin"

type config struct{ Secret, SignatureHeader, CallbackURL, CallbackAuthHeader string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    config
	client *http.Client
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second)}
	rt, err := platforms.NewAdapterRuntime("webhook", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	return a, nil
}

func (a *adapter) TestConnection(context.Context) error {
	if strings.TrimSpace(a.cfg.Secret) == "" {
		return platforms.PublicConnectionError("Webhook secret is required.")
	}
	if a.cfg.CallbackURL != "" {
		_, err := platforms.ParsePlatformURL(a.cfg.CallbackURL, "http", "https")
		return err
	}
	return nil
}

func (a *adapter) authenticated(r *http.Request, body []byte) bool {
	if a.cfg.Secret == "" {
		return false
	}
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if ok && strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare([]byte(token), []byte(a.cfg.Secret)) == 1 {
		return true
	}
	mac := hmac.New(sha256.New, []byte(a.cfg.Secret))
	_, _ = mac.Write(body)
	expected := mac.Sum(nil)
	for _, header := range []string{a.cfg.SignatureHeader, "X-SlimeBot-Signature", "X-Hub-Signature-256"} {
		raw, ok := strings.CutPrefix(r.Header.Get(header), "sha256=")
		if ok {
			if signature, err := hex.DecodeString(raw); err == nil && hmac.Equal(signature, expected) {
				return true
			}
		}
	}
	return false
}

func (a *adapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if !platforms.WebhookMethod(w, r, http.MethodPost) {
		return
	}
	body, ok := platforms.ReadWebhook(w, r)
	if !ok {
		return
	}
	if !a.authenticated(r, body) {
		http.Error(w, "Invalid authorization", http.StatusUnauthorized)
		return
	}
	var payload struct {
		Text, Message, Content      json.RawMessage
		ChatID, SenderID, MessageID string
	}
	if json.Unmarshal(body, &payload) != nil || strings.TrimSpace(string(body)) == "null" {
		http.Error(w, "Invalid webhook event", http.StatusBadRequest)
		return
	}
	if r.Header.Get(originHeader) != "1" {
		chat, sender := payload.ChatID, payload.SenderID
		if chat == "" {
			chat = "webhook"
		}
		if sender == "" {
			sender = "webhook"
		}
		for _, raw := range []json.RawMessage{payload.Text, payload.Message, payload.Content} {
			var value string
			if json.Unmarshal(raw, &value) == nil && strings.TrimSpace(value) != "" {
				a.Dispatch(platforms.InboundMessage{ChatID: chat, SenderID: sender, MessageID: payload.MessageID, Text: value}, a, nil)
				break
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (a *adapter) send(ctx context.Context, chat, text string, _ map[string]string) error {
	if a.cfg.CallbackURL == "" {
		return nil
	}
	h := http.Header{originHeader: {"1"}}
	if a.cfg.CallbackAuthHeader != "" {
		h.Set("Authorization", a.cfg.CallbackAuthHeader)
	}
	for _, chunk := range platforms.SplitPlatformText(a.Platform(), text) {
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.cfg.CallbackURL, h, map[string]string{"chatId": chat, "text": chunk}, nil); err != nil {
			return err
		}
	}
	return nil
}
