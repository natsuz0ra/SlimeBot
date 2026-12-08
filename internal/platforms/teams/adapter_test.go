package teams

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestBotFrameworkActivityAndReply(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding
	const service = "https://smba.trafficmanager.net/amer/"
	type outbound struct {
		Type, Text, TextFormat, ReplyToID string
		Conversation                      struct{ ID string }
	}
	replies := make(chan outbound, 8)
	var exchanges, keyRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/.well-known/keys":
			keyRequests.Add(1)
			fmt.Fprintf(w, `{"keys":[{"kty":"RSA","kid":"key","n":%q,"e":%q,"endorsements":["msteams"]}]}`,
				b64.EncodeToString(key.N.Bytes()), b64.EncodeToString(big.NewInt(int64(key.E)).Bytes()))
		case "POST /mock-tenant/oauth2/v2.0/token":
			exchanges.Add(1)
			if err := r.ParseForm(); err != nil || r.Form.Get("client_id") != "app" || r.Form.Get("client_secret") != "password" ||
				r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("scope") != "https://api.botframework.com/.default" {
				t.Errorf("unexpected OAuth request: %v, %v", r.Form, err)
			}
			fmt.Fprint(w, `{"access_token":"mock-bot","expires_in":3600}`)
		case "POST /amer/v3/conversations/19:room@thread.tacv2/activities":
			if r.Header.Get("Authorization") != "Bearer mock-bot" {
				t.Errorf("outbound authorization = %q", r.Header.Get("Authorization"))
			}
			var msg outbound
			if platformtest.JSON(t, r, &msg) {
				replies <- msg
			}
			fmt.Fprint(w, `{"id":"sent"}`)
		default:
			t.Errorf("unexpected Teams request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewRuntimeAdapter(`{"appId":"app","appPassword":"password","tenantId":"mock-tenant"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.client = platformtest.Client(t, server, "login.microsoftonline.com", "login.botframework.com", "smba.trafficmanager.net")
	platformtest.Probe(t, a)
	platformtest.Start(t, a)

	body := fmt.Sprintf(`{"type":"message","id":"incoming","text":"<at>Mock</at> hello","serviceUrl":%q,"channelId":"msteams",
		"from":{"id":"peer","name":"Peer","role":"user"},"recipient":{"id":"bot","role":"bot"},
		"conversation":{"id":"19:room@thread.tacv2","conversationType":"channel"},
		"entities":[{"type":"mention","text":"<at>Mock</at>","mentioned":{"id":"bot"}}]}`, service)
	signed := func(route, audience string) map[string]string {
		t.Helper()
		claims, err := json.Marshal(map[string]any{"iss": "https://api.botframework.com", "aud": audience,
			"serviceurl": route, "exp": time.Now().Add(time.Hour).Unix(), "nbf": time.Now().Add(-time.Minute).Unix()})
		if err != nil {
			t.Fatal(err)
		}
		input := b64.EncodeToString([]byte(`{"alg":"RS256","kid":"key"}`)) + "." + b64.EncodeToString(claims)
		digest := sha256.Sum256([]byte(input))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{"Authorization": "Bearer " + input + "." + b64.EncodeToString(sig)}
	}
	valid := signed(service, "app")
	for _, tc := range []struct {
		name, body string
		headers    map[string]string
		status     int
	}{
		{"untrusted service host", strings.Replace(body, service, "https://other.invalid/", 1), valid, http.StatusBadRequest},
		{"missing JWT", body, nil, http.StatusUnauthorized},
		{"wrong audience", body, signed(service, "other"), http.StatusUnauthorized},
		{"wrong signed service", body, signed("https://smba.trafficmanager.net/elsewhere/", "app"), http.StatusUnauthorized},
		{"wrong channel endorsement", strings.Replace(body, "msteams", "other", 1), valid, http.StatusUnauthorized},
		{"self message", strings.NewReplacer(`"id":"peer"`, `"id":"bot"`, "incoming", "self", " hello", " ignore self").Replace(body), valid, http.StatusOK},
		{"valid message", body, valid, http.StatusOK},
	} {
		if got := platformtest.Webhook(a, "POST", "/", tc.body, tc.headers); got.Code != tc.status {
			t.Errorf("%s returned %d, want %d", tc.name, got.Code, tc.status)
		}
	}
	if got := platformtest.Await(t, replies); got.Type != "message" || got.TextFormat != "markdown" || got.Text != "reply: hello" ||
		got.ReplyToID != "incoming" || got.Conversation.ID != "19:room@thread.tacv2" {
		t.Fatalf("Teams reply: %+v", got)
	}
	if err := a.SendTextWithContext(t.Context(), "19:room@thread.tacv2", "unsafe", map[string]string{"serviceURL": "https://other.invalid"}); err == nil {
		t.Error("outbound accepted an untrusted service URL")
	}
	platformtest.Stop(t, a)
	if exchanges.Load() != 1 || keyRequests.Load() != 1 || len(replies) != 0 {
		t.Fatalf("OAuth exchanges = %d, key requests = %d, extra replies = %d", exchanges.Load(), keyRequests.Load(), len(replies))
	}
}
