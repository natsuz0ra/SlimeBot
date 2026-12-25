package line

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestSignedWebhookReplyPushAndApproval(t *testing.T) {
	type outbound struct {
		path           string
		To, ReplyToken string
		Messages       []struct {
			Type, Text string
			Template   struct {
				Type    string
				Actions []struct{ Type, Data string }
			}
		}
	}
	calls := make(chan outbound, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock-line" {
			t.Errorf("authorization: %q", r.Header.Get("Authorization"))
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v2/bot/info":
			fmt.Fprint(w, `{"userId":"bot"}`)
		case "POST /v2/bot/message/reply", "POST /v2/bot/message/push":
			got := outbound{path: r.URL.Path}
			if platformtest.JSON(t, r, &got) {
				if got.ReplyToken == "invalidated" {
					w.WriteHeader(http.StatusBadRequest)
				}
				calls <- got
			}
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	broker := platforms.NewApprovalBroker()
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, broker)}
	rt, err := NewRuntimeAdapter(`{"channelAccessToken":"mock-line","channelSecret":"mock-secret"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.client = platformtest.Client(t, server, "api.line.me")
	platformtest.Probe(t, a)
	platformtest.Start(t, a)

	webhook := func(body string, valid bool) int {
		t.Helper()
		mac := hmac.New(sha256.New, []byte("mock-secret"))
		fmt.Fprint(mac, body)
		if !valid {
			fmt.Fprint(mac, "tampered")
		}
		sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		return platformtest.Webhook(a, "POST", "/", body, map[string]string{"X-Line-Signature": sig}).Code
	}
	message := func(id, token string, timestamp int64) string {
		return fmt.Sprintf(`{"events":[{"type":"message","webhookEventId":"%s","timestamp":%d,"replyToken":"%s",
			"source":{"type":"user","userId":"peer"},"message":{"type":"text","id":"%s","text":"hello"}}]}`, id, timestamp, token, id)
	}
	first := message("1", "one-use", time.Now().UnixMilli())
	if code := webhook(first, false); code != http.StatusUnauthorized {
		t.Fatalf("tampered signature returned %d", code)
	}
	if code := webhook(first, true); code != http.StatusOK {
		t.Fatalf("valid event returned %d", code)
	}
	if got := platformtest.Await(t, calls); got.path != "/v2/bot/message/reply" || got.ReplyToken != "one-use" ||
		len(got.Messages) != 1 || got.Messages[0].Text != "reply: hello" {
		t.Fatalf("initial reply: %+v", got)
	}
	if err := a.SendTextWithContext(t.Context(), "peer", "second", nil); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, calls); got.path != "/v2/bot/message/push" || got.To != "peer" || got.ReplyToken != "" {
		t.Fatalf("consumed token fallback: %+v", got)
	}
	if code := webhook(message("2", "invalidated", time.Now().UnixMilli()), true); code != http.StatusOK {
		t.Fatalf("event returned %d", code)
	}
	rejected, fallback := platformtest.Await(t, calls), platformtest.Await(t, calls)
	if rejected.ReplyToken != "invalidated" || fallback.path != "/v2/bot/message/push" || fallback.To != "peer" {
		t.Fatalf("rejected token fallback: %+v, %+v", rejected, fallback)
	}
	if code := webhook(message("3", "stale", time.Now().Add(-time.Minute).UnixMilli()), true); code != http.StatusOK {
		t.Fatalf("event returned %d", code)
	}
	if got := platformtest.Await(t, calls); got.path != "/v2/bot/message/push" || got.To != "peer" {
		t.Fatalf("stale token fallback: %+v", got)
	}

	a.replies.Put("peer", replyToken{"pending", time.Now()})
	if err := a.SendTextWithContext(t.Context(), "peer", "scheduled", map[string]string{platforms.ProactiveMetadataKey: "true"}); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, calls); got.path != "/v2/bot/message/push" || a.replies.Get("peer").id != "pending" {
		t.Fatalf("push consumed reply: %+v", got)
	}
	if err := a.SendTextWithContext(t.Context(), "peer", "reply", map[string]string{"replyToken": "pending"}); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, calls); got.ReplyToken != "pending" {
		t.Fatalf("pending reply lost: %+v", got)
	}

	approve, reject, err := broker.RegisterForPlatform("line", "tool", "peer", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SendApprovalWithContext(t.Context(), "peer", "approval", approve, reject, nil); err != nil {
		t.Fatal(err)
	}
	platformtest.Await(t, calls) // Prompt text precedes the template.
	got := platformtest.Await(t, calls)
	if len(got.Messages) != 1 || got.Messages[0].Type != "template" {
		t.Fatalf("approval template: %+v", got)
	}
	actions := got.Messages[0].Template.Actions
	if got.Messages[0].Template.Type != "buttons" || len(actions) != 2 || actions[0].Type != "postback" || actions[0].Data != approve || actions[1].Data != reject {
		t.Fatalf("approval actions: %+v", actions)
	}
	postback := fmt.Sprintf(`{"events":[{"type":"postback","webhookEventId":"button","source":{"type":"user","userId":"peer"},"postback":{"data":%q}}]}`, reject)
	if code := webhook(postback, true); code != http.StatusOK {
		t.Fatalf("postback returned %d", code)
	}
	platformtest.WaitApproval(t, broker, "line", "tool", false)
}
