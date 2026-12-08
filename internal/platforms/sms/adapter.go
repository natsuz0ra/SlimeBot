package sms

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

const accountAPI = "https://api.twilio.com/2010-04-01/Accounts/"

type config struct{ AccountSID, AuthToken, FromNumber, WebhookURL string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    config
	client *http.Client
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second)}
	rt, err := platforms.NewAdapterRuntime("sms", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	return a, nil
}

func (a *adapter) headers() http.Header {
	h := make(http.Header)
	h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(a.cfg.AccountSID+":"+a.cfg.AuthToken)))
	return h
}

func (a *adapter) TestConnection(ctx context.Context) error {
	if a.cfg.WebhookURL != "" {
		if _, err := platforms.ParsePlatformURL(a.cfg.WebhookURL, "http", "https"); err != nil {
			return err
		}
	}
	return platforms.PlatformJSON(ctx, a.client, http.MethodGet, accountAPI+url.PathEscape(a.cfg.AccountSID)+".json", a.headers(), nil, nil)
}

func (a *adapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if !platforms.WebhookMethod(w, r, http.MethodPost) {
		return
	}
	body, ok := platforms.ReadWebhook(w, r)
	if !ok {
		return
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		http.Error(w, "Invalid Twilio form", http.StatusBadRequest)
		return
	}
	signature, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Twilio-Signature"))
	if a.cfg.AuthToken == "" || err != nil || !hmac.Equal(signature, a.sign(a.requestURL(r), form)) {
		http.Error(w, "Invalid signature", http.StatusForbidden)
		return
	}
	from, id, message := form.Get("From"), form.Get("MessageSid"), form.Get("Body")
	if from != "" && !strings.EqualFold(from, a.cfg.FromNumber) && id != "" && strings.TrimSpace(message) != "" {
		a.Dispatch(platforms.InboundMessage{ChatID: from, SenderID: from, MessageID: id, Text: message}, a, nil)
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte("<Response></Response>"))
}

func (a *adapter) requestURL(r *http.Request) string {
	if a.cfg.WebhookURL != "" {
		return a.cfg.WebhookURL
	}
	u := *r.URL
	u.Host, u.Scheme = r.Host, "http"
	if r.TLS != nil {
		u.Scheme = "https"
	}
	return u.String()
}

func (a *adapter) sign(endpoint string, form url.Values) []byte {
	mac := hmac.New(sha1.New, []byte(a.cfg.AuthToken))
	_, _ = mac.Write([]byte(endpoint))
	keys := make([]string, 0, len(form))
	for key := range form {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		values := slices.Clone(form[key])
		slices.Sort(values)
		for _, value := range slices.Compact(values) {
			_, _ = mac.Write([]byte(key + value))
		}
	}
	return mac.Sum(nil)
}

func (a *adapter) send(ctx context.Context, chat, text string, _ map[string]string) error {
	h := a.headers()
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	endpoint := accountAPI + url.PathEscape(a.cfg.AccountSID) + "/Messages.json"
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, false)), func(chunk string) error {
		body := url.Values{"From": {a.cfg.FromNumber}, "To": {chat}, "Body": {chunk}}
		if _, _, err := platforms.PlatformRequest(ctx, a.client, http.MethodPost, endpoint, h, strings.NewReader(body.Encode()), platforms.MaxPlatformPayload); err != nil {
			return err
		}
		return nil
	})
}
