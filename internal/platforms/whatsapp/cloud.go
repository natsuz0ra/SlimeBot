package whatsapp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type cloudConfig struct {
	PhoneNumberID string
	AccessToken   string
	AppSecret     string
	VerifyToken   string
	APIVersion    string
}

type cloud struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    cloudConfig
	client *http.Client
	api    string
}

type cloudMessage struct {
	ID, From, Type string
	Text           struct{ Body string }
	Interactive    struct {
		Type        string
		ButtonReply struct{ ID string } `json:"button_reply"`
	}
	Image, Video, Audio, Document cloudMedia
}

type cloudMedia struct {
	ID, Caption, Filename string
	MIME                  string `json:"mime_type"`
}

type cloudValue struct {
	Metadata struct {
		PhoneNumberID string `json:"phone_number_id"`
	}
	Contacts []struct {
		ID      string `json:"wa_id"`
		Profile struct{ Name string }
	}
	Messages []cloudMessage
}

var graphVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+$`)

func NewCloudRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &cloud{client: platforms.AdapterHTTPClient(15 * time.Second), api: "https://graph.facebook.com", cfg: cloudConfig{APIVersion: "v20.0"}}
	rt, err := platforms.NewAdapterRuntime("whatsapp_cloud", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	if a.cfg.APIVersion == "" {
		a.cfg.APIVersion = "v20.0"
	}
	if !graphVersion.MatchString(a.cfg.APIVersion) || a.cfg.PhoneNumberID == "" || strings.Trim(a.cfg.PhoneNumberID, "0123456789") != "" {
		return nil, platforms.PublicConnectionError("Invalid WhatsApp Graph API version or phone number ID.")
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send, SendButtons: a.buttons}
	return a, nil
}

func (a *cloud) TestConnection(ctx context.Context) error {
	return platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/"+a.cfg.APIVersion+"/"+url.PathEscape(a.cfg.PhoneNumberID), platforms.Bearer(a.cfg.AccessToken), nil, nil)
}

func (a *cloud) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if !platforms.WebhookMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		if q.Get("hub.mode") != "subscribe" || a.cfg.VerifyToken == "" ||
			subtle.ConstantTimeCompare([]byte(q.Get("hub.verify_token")), []byte(a.cfg.VerifyToken)) != 1 {
			http.Error(w, "Invalid verification token", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(q.Get("hub.challenge")))
		return
	}
	body, ok := platforms.ReadWebhook(w, r)
	if !ok {
		return
	}
	mac := hmac.New(sha256.New, []byte(a.cfg.AppSecret))
	_, _ = mac.Write(body)
	sig, present := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
	signature, err := hex.DecodeString(sig)
	if a.cfg.AppSecret == "" || !present || err != nil || !hmac.Equal(mac.Sum(nil), signature) {
		http.Error(w, "Invalid signature", http.StatusUnauthorized)
		return
	}
	var event struct {
		Object string
		Entry  []struct {
			Changes []struct {
				Field string
				Value cloudValue
			}
		}
	}
	if json.Unmarshal(body, &event) != nil {
		http.Error(w, "Invalid WhatsApp event", http.StatusBadRequest)
		return
	}
	if event.Object == "whatsapp_business_account" {
		for _, entry := range event.Entry {
			for _, change := range entry.Changes {
				if change.Field == "messages" && change.Value.Metadata.PhoneNumberID == a.cfg.PhoneNumberID {
					a.inbound(change.Value)
				}
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (a *cloud) inbound(value cloudValue) {
	names := make(map[string]string, len(value.Contacts))
	for _, contact := range value.Contacts {
		names[contact.ID] = contact.Profile.Name
	}
	for _, msg := range value.Messages {
		m := platforms.InboundMessage{ChatID: msg.From, SenderID: msg.From, SenderName: names[msg.From], MessageID: msg.ID}
		var media cloudMedia
		switch msg.Type {
		case "text":
			m.Text = msg.Text.Body
		case "interactive":
			if msg.Interactive.Type == "button_reply" {
				a.Approve(msg.From, msg.From, msg.ID, msg.Interactive.ButtonReply.ID)
			}
			continue
		case "image":
			media = msg.Image
		case "video":
			media = msg.Video
		case "audio":
			media = msg.Audio
		case "document":
			media = msg.Document
		default:
			continue
		}
		var prepare func(context.Context, *platforms.InboundMessage) error
		if media.ID != "" {
			m.Text = media.Caption
			prepare = func(ctx context.Context, m *platforms.InboundMessage) error {
				return a.download(ctx, m, msg.Type, media)
			}
		}
		a.Dispatch(m, a, prepare)
	}
}

func (a *cloud) download(ctx context.Context, m *platforms.InboundMessage, source string, media cloudMedia) error {
	if a.Deps.Uploads == nil {
		return nil
	}
	h := platforms.Bearer(a.cfg.AccessToken)
	var result struct{ URL string }
	endpoint := a.api + "/" + a.cfg.APIVersion + "/" + url.PathEscape(media.ID) + "?phone_number_id=" + url.QueryEscape(a.cfg.PhoneNumberID)
	if err := platforms.PlatformJSON(ctx, a.client, http.MethodGet, endpoint, h, nil, &result); err != nil {
		return err
	}
	if !platforms.HTTPSHost(result.URL, "facebook.com", "fbcdn.net", "whatsapp.com", "fbsbx.com") {
		return platforms.PublicConnectionError("WhatsApp returned an invalid media URL.")
	}
	return a.DownloadMedia(ctx, a.client, m, []platforms.PlatformMedia{{ID: media.ID, Name: media.Filename, MIME: media.MIME, Source: source, URL: result.URL, Headers: h}})
}

func (a *cloud) deliver(ctx context.Context, to, kind string, payload any) error {
	data := map[string]any{"messaging_product": "whatsapp", "recipient_type": "individual", "to": to, "type": kind, kind: payload}
	endpoint := a.api + "/" + a.cfg.APIVersion + "/" + url.PathEscape(a.cfg.PhoneNumberID) + "/messages"
	return platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, platforms.Bearer(a.cfg.AccessToken), data, nil)
}

func (a *cloud) send(ctx context.Context, chat, text string, _ map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), platforms.MarkdownToWhatsApp(text)), func(chunk string) error {
		return a.deliver(ctx, chat, "text", map[string]string{"body": chunk})
	})
}

func (a *cloud) buttons(ctx context.Context, chat, text, approve, reject string, meta map[string]string) error {
	if len([]rune(text)) > 1024 {
		if err := a.send(ctx, chat, text, meta); err != nil {
			return err
		}
		text = platforms.ApprovalText(ctx, "允许执行此工具吗？", "Allow tool execution?")
	}
	button := func(id, title string) any {
		return map[string]any{"type": "reply", "reply": map[string]string{"id": id, "title": title}}
	}
	return a.deliver(ctx, chat, "interactive", map[string]any{"type": "button", "body": map[string]string{"text": text},
		"action": map[string]any{"buttons": []any{button(approve, platforms.ApprovalText(ctx, "同意", "Approve")), button(reject, platforms.ApprovalText(ctx, "拒绝", "Reject"))}}})
}
