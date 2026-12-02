package bluebubbles

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestWebhookPasswordAndGuidReply(t *testing.T) {
	sends := make(chan map[string]string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("password") != "local+secret" {
			t.Error("BlueBubbles API password was not encoded")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/server/info":
		case "POST /api/v1/message/text":
			var msg map[string]string
			if platformtest.JSON(t, r, &msg) {
				sends <- msg
			}
		default:
			t.Errorf("unexpected BlueBubbles request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"serverUrl":%q,"password":"local+secret"}`, server.URL),
		platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())})
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	const event = `{"type":"new-message","data":{"guid":"m-1","text":"hello","handle":{"address":"+15550100"},"chats":[{"guid":"iMessage;-;+15550100"}]}}`
	if rec := platformtest.Webhook(a, http.MethodPost, "/", event, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned request: %d", rec.Code)
	}
	const echo = `{"type":"new-message","data":{"guid":"echo","text":"self","isFromMe":true,"chatGuid":"iMessage;-;+15550100","handle":{"address":"+15550100"}}}`
	if got := platformtest.Webhook(a, http.MethodPost, "/?password=local%2Bsecret", echo, nil); got.Code != http.StatusOK {
		t.Fatalf("own message: %d", got.Code)
	}
	for range 2 {
		if rec := platformtest.Webhook(a, http.MethodPost, "/", event, map[string]string{"X-Password": "local+secret"}); rec.Code != http.StatusOK {
			t.Fatalf("signed request: %d", rec.Code)
		}
	}
	got := platformtest.Await(t, sends)
	if got["chatGuid"] != "iMessage;-;+15550100" || got["tempGuid"] == "" || got["message"] != "reply: hello" {
		t.Fatalf("unexpected BlueBubbles reply: %v", got)
	}
	platformtest.Stop(t, a)
	if len(sends) != 0 {
		t.Fatal("duplicate or own message reached the dispatcher")
	}
}
