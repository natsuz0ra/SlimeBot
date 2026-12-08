package googlechat

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/url"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

const tokenURL = "https://oauth2.googleapis.com/token"

type config struct {
	ServiceAccountJSON string
	VerificationToken  string
}

type serviceAccount struct {
	Email string `json:"client_email"`
	Key   string `json:"private_key"`
	KeyID string `json:"private_key_id"`
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg          config
	client       *http.Client
	api, oauth   string
	email, keyID string
	key          *rsa.PrivateKey
	token        platforms.ExpiringToken
}

type space struct{ Name, Type, SpaceType string }
type user struct{ Name, DisplayName, Type string }
type chatMessage struct {
	Name, Text, ArgumentText string
	Space                    space
	Sender                   user
	Thread                   struct{ Name string }
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second), api: "https://chat.googleapis.com/v1", oauth: tokenURL}
	rt, err := platforms.NewAdapterRuntime("google_chat", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender.Send = a.send

	var account serviceAccount
	invalid := platforms.PublicConnectionError("Invalid Google Chat service account JSON or RSA private key.")
	if json.Unmarshal([]byte(a.cfg.ServiceAccountJSON), &account) != nil || account.Email == "" {
		return nil, invalid
	}
	block, _ := pem.Decode([]byte(account.Key))
	if block == nil {
		return nil, invalid
	}
	switch block.Type {
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, invalid
		}
		a.key, _ = key.(*rsa.PrivateKey)
	case "RSA PRIVATE KEY":
		a.key, _ = x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	if a.key == nil || a.key.Validate() != nil {
		return nil, invalid
	}
	a.email, a.keyID = account.Email, account.KeyID
	return a, nil
}

func (a *adapter) assertion(now time.Time) (string, error) {
	header := map[string]string{"typ": "JWT", "alg": "RS256"}
	if a.keyID != "" {
		header["kid"] = a.keyID
	}
	head, _ := json.Marshal(header)
	claims, _ := json.Marshal(map[string]any{"iss": a.email, "scope": "https://www.googleapis.com/auth/chat.bot", "aud": tokenURL,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	b64 := base64.RawURLEncoding
	input := b64.EncodeToString(head) + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", platforms.PublicConnectionError("Unable to sign the Google Chat service account assertion.")
	}
	return input + "." + b64.EncodeToString(signature), nil
}

func (a *adapter) access(ctx context.Context) (string, error) {
	return a.token.Get(ctx, func(ctx context.Context) (string, time.Duration, error) {
		assertion, err := a.assertion(time.Now())
		if err != nil {
			return "", 0, err
		}
		form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
		data, _, err := platforms.PlatformRequest(ctx, a.client, http.MethodPost, a.oauth, http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, strings.NewReader(form.Encode()), platforms.MaxPlatformPayload)
		if err != nil {
			return "", 0, err
		}
		var response struct {
			Token   string `json:"access_token"`
			Expires int    `json:"expires_in"`
		}
		if json.Unmarshal(data, &response) != nil {
			return "", 0, platforms.PublicConnectionError("Invalid Google Chat OAuth response.")
		}
		return response.Token, time.Duration(response.Expires) * time.Second, nil
	})
}

func (a *adapter) TestConnection(ctx context.Context) error { _, err := a.access(ctx); return err }

func (a *adapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if !platforms.WebhookMethod(w, r, http.MethodPost) {
		return
	}
	body, ok := platforms.ReadWebhook(w, r)
	if !ok {
		return
	}
	var e struct {
		Type, Token string
		Space       space
		User        user
		Message     chatMessage
	}
	if json.Unmarshal(body, &e) != nil {
		http.Error(w, "Invalid Google Chat event", http.StatusBadRequest)
		return
	}
	if a.cfg.VerificationToken == "" || subtle.ConstantTimeCompare([]byte(e.Token), []byte(a.cfg.VerificationToken)) != 1 {
		http.Error(w, "Invalid verification token", http.StatusUnauthorized)
		return
	}
	if e.Type == "MESSAGE" {
		chat := e.Space
		if chat.Name == "" {
			chat = e.Message.Space
		}
		from := e.User
		if from.Name == "" {
			from = e.Message.Sender
		}
		text := e.Message.ArgumentText
		if text == "" {
			text = e.Message.Text
		}
		group := chat.Type != "DM" && chat.Type != "DIRECT_MESSAGE" && chat.SpaceType != "DIRECT_MESSAGE"
		if validSpace(chat.Name) && from.Type != "BOT" {
			a.Dispatch(platforms.InboundMessage{ChatID: chat.Name, SenderID: from.Name, SenderName: from.DisplayName,
				MessageID: e.Message.Name, ThreadID: e.Message.Thread.Name, IsGroup: group, IsMentioned: true, Text: text,
				Metadata: map[string]string{"thread": e.Message.Thread.Name}}, a, nil)
		}
	}
	platforms.JSONResponse(w, map[string]any{})
}

func validSpace(space string) bool {
	id, ok := strings.CutPrefix(space, "spaces/")
	return ok && id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/?#%")
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	if !validSpace(chat) {
		return platforms.PublicConnectionError("Invalid Google Chat space.")
	}
	endpoint := a.api + "/spaces/" + url.PathEscape(strings.TrimPrefix(chat, "spaces/")) + "/messages"
	payload := map[string]any{}
	if thread := meta["thread"]; thread != "" {
		payload["thread"] = map[string]string{"name": thread}
		replyOption := "REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD"
		if meta[platforms.ProactiveMetadataKey] == "true" {
			replyOption = "REPLY_MESSAGE_OR_FAIL"
		}
		endpoint += "?messageReplyOption=" + replyOption
	}
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), platforms.MarkdownToGoogleChat(text)), func(chunk string) error {
		token, err := a.access(ctx)
		if err != nil {
			return err
		}
		payload["text"] = chunk
		err = platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, platforms.Bearer(token), payload, nil)
		if err != nil {
			return err
		}
		return nil
	})
}
