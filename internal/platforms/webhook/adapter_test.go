package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestAuthenticationFallbackAndCallback(t *testing.T) {
	sends := make(chan map[string]string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer forward-only" || r.Header.Get(originHeader) != "1" {
			t.Error("unexpected webhook callback headers or method")
		}
		var msg map[string]string
		if platformtest.JSON(t, r, &msg) {
			sends <- msg
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"secret":"shared","signatureHeader":"X-Custom-Signature","callbackUrl":%q,"callbackAuthHeader":"Bearer forward-only"}`, server.URL), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	const body = `{"message":{"nested":true},"content":"hello","messageId":"1"}`
	sign := func(value string) string {
		mac := hmac.New(sha256.New, []byte("shared"))
		_, _ = mac.Write([]byte(value))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	post := func(value string, headers map[string]string) int {
		return platformtest.Webhook(a, http.MethodPost, "/", value, headers).Code
	}
	if code := post(body, map[string]string{"X-Custom-Signature": sign(body + " ")}); code != http.StatusUnauthorized {
		t.Fatalf("tampered body: %d", code)
	}
	for _, header := range []string{"X-Custom-Signature", "X-SlimeBot-Signature", "X-Hub-Signature-256"} {
		if code := post(body, map[string]string{header: sign(body)}); code != http.StatusOK {
			t.Fatalf("%s rejected: %d", header, code)
		}
	}
	if got := platformtest.Await(t, sends); got["chatId"] != "webhook" || got["text"] != "reply: hello" {
		t.Fatalf("default callback: %v", got)
	}
	if code := post(`{"chatId":"chat","senderId":"peer","text":"bearer"}`, map[string]string{"Authorization": "Bearer shared"}); code != http.StatusOK {
		t.Fatalf("Bearer authorization rejected: %d", code)
	}
	if got := platformtest.Await(t, sends); got["chatId"] != "chat" || got["text"] != "reply: bearer" {
		t.Fatalf("Bearer callback: %v", got)
	}
	if code := post(`{"text":"echo"}`, map[string]string{"Authorization": "Bearer shared", originHeader: "1"}); code != http.StatusOK {
		t.Fatalf("own callback: %d", code)
	}
	platformtest.Stop(t, a)
	if len(sends) != 0 {
		t.Fatal("duplicate or own callback dispatched")
	}
	a.cfg.CallbackURL = "file:///tmp/example"
	if err := a.TestConnection(t.Context()); err == nil {
		t.Fatal("unsupported callback URL accepted")
	}
}
