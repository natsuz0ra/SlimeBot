package teams

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

var conversationID = regexp.MustCompile(`^[A-Za-z0-9:@_.-]+$`)
var tenantID = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)

type config struct{ AppID, AppPassword, TenantID string }
type party struct{ ID, Name, Role string }
type activity struct {
	Type, ID, Text, ServiceURL, ChannelID string
	From, Recipient                       party
	Conversation                          struct {
		ID, ConversationType string
		IsGroup              bool
	}
	Entities []struct {
		Type, Text string
		Mentioned  party
	}
}

type route struct{ service, messageID string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg     config
	client  *http.Client
	login   string
	keys    signingKeys
	token   platforms.ExpiringToken
	replies platforms.ContextCache[route]
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second), login: "https://login.microsoftonline.com",
		keys: signingKeys{endpoint: "https://login.botframework.com/v1/.well-known/keys"}, cfg: config{TenantID: "botframework.com"}}
	rt, err := platforms.NewAdapterRuntime("teams", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	if a.cfg.TenantID == "" {
		a.cfg.TenantID = "botframework.com"
	}
	if !tenantID.MatchString(a.cfg.TenantID) || a.cfg.TenantID == "." || a.cfg.TenantID == ".." {
		return nil, platforms.PublicConnectionError("Invalid Microsoft Teams tenant ID.")
	}
	a.AdapterRuntime = rt
	a.AdapterSender.Send = a.send
	return a, nil
}

func (a *adapter) access(ctx context.Context) (string, error) {
	return a.token.Get(ctx, func(ctx context.Context) (string, time.Duration, error) {
		form := url.Values{"grant_type": {"client_credentials"}, "client_id": {a.cfg.AppID}, "client_secret": {a.cfg.AppPassword},
			"scope": {"https://api.botframework.com/.default"}}
		endpoint := a.login + "/" + url.PathEscape(a.cfg.TenantID) + "/oauth2/v2.0/token"
		data, _, err := platforms.PlatformRequest(ctx, a.client, http.MethodPost, endpoint, http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, strings.NewReader(form.Encode()), platforms.MaxPlatformPayload)
		if err != nil {
			return "", 0, err
		}
		var output struct {
			Token   string `json:"access_token"`
			Expires int    `json:"expires_in"`
		}
		if json.Unmarshal(data, &output) != nil {
			return "", 0, platforms.PublicConnectionError("Invalid Microsoft Teams OAuth response.")
		}
		return output.Token, time.Duration(output.Expires) * time.Second, nil
	})
}

func (a *adapter) TestConnection(ctx context.Context) error { _, err := a.access(ctx); return err }

func validService(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "smba.trafficmanager.net", "smba.infra.gov.teams.microsoft.us", "smba.infra.gcc.teams.microsoft.com",
		"smba.infra.dod.teams.microsoft.us", "smba.infra.teams.microsoft.com":
		return true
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
	var e activity
	if json.Unmarshal(body, &e) != nil {
		http.Error(w, "Invalid Teams activity", http.StatusBadRequest)
		return
	}
	if e.Type != "message" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if !validService(e.ServiceURL) || !validConversation(e.Conversation.ID) {
		http.Error(w, "Invalid Teams activity routing", http.StatusBadRequest)
		return
	}
	if !a.verify(r.Context(), r.Header.Get("Authorization"), e) {
		http.Error(w, "Invalid Bot Framework credentials", http.StatusUnauthorized)
		return
	}
	if e.From.Role != "bot" && e.From.ID != e.Recipient.ID {
		a.inbound(e)
	}
	w.WriteHeader(http.StatusOK)
}

func validConversation(id string) bool {
	return id != "." && id != ".." && conversationID.MatchString(id)
}

func (a *adapter) inbound(e activity) {
	group := e.Conversation.IsGroup || e.Conversation.ConversationType == "channel" || e.Conversation.ConversationType == "groupChat"
	m := platforms.InboundMessage{ChatID: e.Conversation.ID, SenderID: e.From.ID, SenderName: e.From.Name, MessageID: e.ID, Text: e.Text, IsGroup: group}
	for _, entity := range e.Entities {
		if entity.Type == "mention" && e.Recipient.ID != "" && entity.Mentioned.ID == e.Recipient.ID {
			m.IsMentioned = true
			m.Text = strings.TrimSpace(strings.ReplaceAll(m.Text, entity.Text, ""))
		}
	}
	if a.Policy.Allows(m) && m.SenderID != "" {
		a.replies.Put(m.ChatID, route{e.ServiceURL, e.ID})
		m.Metadata = map[string]string{"serviceURL": e.ServiceURL, "replyTo": e.ID}
	}
	a.Dispatch(m, a, nil)
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	r := a.replies.Get(chat)
	if meta["serviceURL"] != "" {
		r = route{meta["serviceURL"], meta["replyTo"]}
	}
	if !validService(r.service) || !validConversation(chat) {
		return platforms.PublicConnectionError("No valid Microsoft Teams reply route is available.")
	}
	endpoint := strings.TrimRight(r.service, "/") + "/v3/conversations/" + url.PathEscape(chat) + "/activities"
	payload := map[string]any{"type": "message", "conversation": map[string]string{"id": chat}}
	if r.messageID != "" {
		payload["replyToId"] = r.messageID
	}
	for _, chunk := range platforms.SplitPlatformText(a.Platform(), text) {
		access, err := a.access(ctx)
		if err != nil {
			return err
		}
		payload["text"] = chunk
		err = platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, platforms.Bearer(access), payload, nil)
		var status platforms.PlatformHTTPError
		if errors.As(err, &status) && int(status) == http.StatusUnauthorized {
			a.token.Invalidate(access)
			access, err = a.access(ctx)
			if err == nil {
				err = platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, platforms.Bearer(access), payload, nil)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}
