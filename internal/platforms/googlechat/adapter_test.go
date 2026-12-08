package googlechat

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestServiceAccountJWTAndSpaceReply(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	const email = "mock@example.invalid"
	account, err := json.Marshal(map[string]string{"client_email": email, "private_key_id": "mock-key",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}))})
	if err != nil {
		t.Fatal(err)
	}
	type outbound struct {
		Text   string
		Thread struct{ Name string }
		Option string `json:"-"`
	}
	replies := make(chan outbound, 8)
	var exchanges atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /token":
			exchanges.Add(1)
			if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
				t.Errorf("OAuth form: %v, %v", r.Form, err)
				http.Error(w, "invalid form", http.StatusBadRequest)
				return
			}
			if !verifyAssertion(t, key, r.Form.Get("assertion"), email) {
				http.Error(w, "invalid assertion", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"access_token":"mock-oauth","expires_in":3600}`)
		case "POST /v1/spaces/room/messages":
			if r.Header.Get("Authorization") != "Bearer mock-oauth" {
				t.Errorf("reply headers or query: %v %v", r.Header, r.URL.Query())
			}
			var got outbound
			if platformtest.JSON(t, r, &got) {
				got.Option = r.URL.Query().Get("messageReplyOption")
				replies <- got
			}
			fmt.Fprint(w, "{}")
		default:
			t.Errorf("unexpected Google request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"serviceAccountJson":%q,"verificationToken":"verify"}`, account), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.client = platformtest.Client(t, server, "oauth2.googleapis.com", "chat.googleapis.com")
	platformtest.Probe(t, a)
	platformtest.Start(t, a)

	body := `{"type":"MESSAGE","token":"verify","space":{"name":"spaces/room","spaceType":"SPACE"},"user":{"name":"users/peer","type":"HUMAN"},
		"message":{"name":"spaces/room/messages/msg","text":"@bot hello","argumentText":"hello","thread":{"name":"spaces/room/threads/t"}}}`
	if response := platformtest.Webhook(a, "POST", "/", strings.Replace(body, "verify", "wrong", 1), nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("invalid verification token returned %d", response.Code)
	}
	botEvent := strings.NewReplacer("HUMAN", "BOT", "messages/msg", "messages/self", `"argumentText":"hello"`, `"argumentText":"ignore self"`).Replace(body)
	if response := platformtest.Webhook(a, "POST", "/", botEvent, nil); response.Code != http.StatusOK {
		t.Fatalf("bot event returned %d", response.Code)
	}
	if response := platformtest.Webhook(a, "POST", "/", body, nil); response.Code != http.StatusOK {
		t.Fatalf("valid event returned %d", response.Code)
	}
	if got := platformtest.Await(t, replies); got.Text != "reply: hello" || got.Thread.Name != "spaces/room/threads/t" || got.Option != "REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD" {
		t.Fatalf("space reply: %+v", got)
	}
	meta := map[string]string{"thread": "spaces/room/threads/t", platforms.ProactiveMetadataKey: "true"}
	if err := a.SendTextWithContext(t.Context(), "spaces/room", "**report** [docs](https://example.com)", meta); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, replies); got.Text != "*report* <https://example.com|docs>" || got.Thread.Name != meta["thread"] || got.Option != "REPLY_MESSAGE_OR_FAIL" {
		t.Fatalf("proactive thread reply: %+v", got)
	}
	platformtest.Stop(t, a)
	if exchanges.Load() != 1 || len(replies) != 0 {
		t.Fatalf("OAuth exchanges = %d, extra replies = %d", exchanges.Load(), len(replies))
	}
	unsecured, err := NewRuntimeAdapter(fmt.Sprintf(`{"serviceAccountJson":%q}`, account), platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	if response := platformtest.Webhook(unsecured.(*adapter), "POST", "/", body, nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("unconfigured verification token returned %d", response.Code)
	}
}

func verifyAssertion(t *testing.T, key *rsa.PrivateKey, token, email string) bool {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Error("expected three JWT parts")
		return false
	}
	b64 := base64.RawURLEncoding
	header, errH := b64.DecodeString(parts[0])
	claims, errC := b64.DecodeString(parts[1])
	sig, errS := b64.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if errH != nil || errC != nil || errS != nil || rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig) != nil {
		t.Error("assertion signature is invalid")
		return false
	}
	var head struct{ Alg, Kid, Typ string }
	var body struct {
		Iss, Scope, Aud string
		Iat, Exp        int64
	}
	if json.Unmarshal(header, &head) != nil || json.Unmarshal(claims, &body) != nil ||
		head.Alg != "RS256" || head.Kid != "mock-key" || head.Typ != "JWT" ||
		body.Iss != email || body.Scope != "https://www.googleapis.com/auth/chat.bot" ||
		body.Aud != "https://oauth2.googleapis.com/token" || body.Exp-body.Iat != 3600 ||
		time.Since(time.Unix(body.Iat, 0)).Abs() > time.Minute {
		t.Errorf("assertion header = %s, claims = %s", header, claims)
		return false
	}
	return true
}
