package whatsapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestCloudWebhookAndGraphReplies(t *testing.T) {
	type outbound struct {
		To, Type    string
		Product     string `json:"messaging_product"`
		Text        struct{ Body string }
		Interactive struct {
			Type   string
			Body   struct{ Text string }
			Action struct {
				Buttons []struct {
					Type  string
					Reply struct{ ID, Title string }
				}
			}
		}
	}
	sends := make(chan outbound, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock-meta" {
			t.Errorf("invalid Graph authorization: %q", r.Header.Get("Authorization"))
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v20.0/123":
			fmt.Fprint(w, `{"id":"123"}`)
		case "POST /v20.0/123/messages":
			var msg outbound
			if platformtest.JSON(t, r, &msg) {
				sends <- msg
			}
			fmt.Fprint(w, `{"messages":[{"id":"sent"}]}`)
		default:
			t.Errorf("unexpected Graph path: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	broker := platforms.NewApprovalBroker()
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, broker)}
	rt, err := NewCloudRuntimeAdapter(`{"phoneNumberId":"123","accessToken":"mock-meta","appSecret":"mock-secret","verifyToken":"verify"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*cloud)
	a.client = platformtest.Client(t, server, "graph.facebook.com")
	platformtest.Probe(t, a)
	platformtest.Start(t, a)

	challenge := platformtest.Webhook(a, "GET", "/?hub.mode=subscribe&hub.challenge=12345&hub.verify_token=verify", "", nil)
	if challenge.Code != http.StatusOK || challenge.Body.String() != "12345" {
		t.Fatalf("challenge returned %d %q", challenge.Code, challenge.Body)
	}
	if got := platformtest.Webhook(a, "GET", "/?hub.mode=subscribe&hub.challenge=12345&hub.verify_token=wrong", "", nil); got.Code != http.StatusForbidden {
		t.Fatalf("bad challenge token returned %d", got.Code)
	}

	post := func(messages, number, secret string) int {
		t.Helper()
		body := fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":%q},"messages":%s}}]}]}`, number, messages)
		mac := hmac.New(sha256.New, []byte(secret))
		fmt.Fprint(mac, body)
		h := map[string]string{"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil))}
		return platformtest.Webhook(a, "POST", "/", body, h).Code
	}
	message := `[{"id":"msg","from":"555","type":"text","text":{"body":"hello"}}]`
	if code := post(message, "123", "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("bad HMAC returned %d", code)
	}
	wrongNumber := `[{"id":"other-msg","from":"999","type":"text","text":{"body":"wrong number"}}]`
	if code := post(wrongNumber, "456", "mock-secret"); code != http.StatusOK {
		t.Fatalf("event for other number returned %d", code)
	}
	if code := post(message, "123", "mock-secret"); code != http.StatusOK {
		t.Fatalf("signed event returned %d", code)
	}
	if got := platformtest.Await(t, sends); got.Type != "text" || got.To != "555" || got.Text.Body != "reply: hello" || got.Product != "whatsapp" {
		t.Fatalf("text reply: %+v", got)
	}
	if err := a.SendTextWithContext(t.Context(), "555", "**bold** [docs](https://example.com)", nil); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, sends); got.Type != "text" || got.Text.Body != "*bold* docs (https://example.com)" {
		t.Fatalf("wrong Cloud API formatting: %+v", got)
	}
	approve, reject, err := broker.RegisterForPlatform("whatsapp_cloud", "tool", "555", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SendApprovalWithContext(t.Context(), "555", "approval", approve, reject, nil); err != nil {
		t.Fatal(err)
	}
	got := platformtest.Await(t, sends)
	buttons := got.Interactive.Action.Buttons
	if got.Type != "interactive" || got.Interactive.Type != "button" || got.Interactive.Body.Text != "approval" || len(buttons) != 2 ||
		buttons[0].Type != "reply" || buttons[0].Reply.ID != approve || buttons[1].Reply.ID != reject {
		t.Fatalf("interactive reply: %+v", got)
	}
	button := fmt.Sprintf(`[{"id":"button","from":"555","type":"interactive","interactive":{"type":"button_reply","button_reply":{"id":%q}}}]`, approve)
	if code := post(button, "123", "mock-secret"); code != http.StatusOK {
		t.Fatalf("signed callback returned %d", code)
	}
	platformtest.WaitApproval(t, broker, "whatsapp_cloud", "tool", true)
	unsecured, err := NewCloudRuntimeAdapter(`{"phoneNumberId":"123","accessToken":"mock-meta"}`, platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Webhook(unsecured.(*cloud), "POST", "/", "{}", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("missing app secret returned %d", got.Code)
	}
	platformtest.Stop(t, a)
	if len(sends) != 0 {
		t.Errorf("unexpected extra messages: %d", len(sends))
	}
}

func TestBridgePollAndSend(t *testing.T) {
	type outbound struct{ ChatID, Message string }
	sends := make(chan outbound, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bridge-token" {
			t.Errorf("bridge authorization: %q", r.Header.Get("Authorization"))
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /health":
			http.NotFound(w, r)
		case "GET /status":
			fmt.Fprint(w, `{"connected":true}`)
		case "GET /messages":
			fmt.Fprint(w, `{"messages":[
				{"chatId":"peer","messageId":"self","fromMe":true,"body":"ignore self"},
				{"chatId":"peer","messageId":"status","event":"delivery_status","body":"ignore status"},
				{"chatId":"peer","messageId":"incoming","body":"poll"}
			]}`)
		case "POST /send":
			var msg outbound
			if platformtest.JSON(t, r, &msg) {
				sends <- msg
			}
		default:
			t.Errorf("unexpected bridge path: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewBridgeRuntimeAdapter(fmt.Sprintf(`{"bridgeUrl":%q,"bridgeToken":"bridge-token"}`, server.URL), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*bridge)
	a.client = platformtest.Client(t, server)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	if got := platformtest.Await(t, sends); got != (outbound{"peer", "reply: poll"}) {
		t.Fatalf("poll reply: %+v", got)
	}

	body := `{"chatId":"peer","messageId":"webhook","text":"push"}`
	if got := platformtest.Webhook(a, "POST", "/", body, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned bridge event returned %d", got.Code)
	}
	if got := platformtest.Webhook(a, "POST", "/", body, map[string]string{"Authorization": "Bearer bridge-token"}); got.Code != http.StatusOK {
		t.Fatalf("authorized bridge event returned %d", got.Code)
	}
	if got := platformtest.Await(t, sends); got != (outbound{"peer", "reply: push"}) {
		t.Fatalf("webhook reply: %+v", got)
	}
	if err := a.SendTextWithContext(t.Context(), "peer", "**bold** ~~old~~", nil); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, sends); got != (outbound{"peer", "*bold* ~old~"}) {
		t.Fatalf("wrong bridge formatting: %+v", got)
	}
	platformtest.Stop(t, a)
	if len(sends) != 0 {
		t.Errorf("unexpected extra messages: %d", len(sends))
	}
	unsecured, err := NewBridgeRuntimeAdapter(fmt.Sprintf(`{"bridgeUrl":%q}`, server.URL), platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Webhook(unsecured.(*bridge), "POST", "/", body, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("missing bridge token returned %d", got.Code)
	}
}
