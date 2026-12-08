package ntfy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestNDJSONAuthenticationOriginTagAndReplyTopic(t *testing.T) {
	type publish struct{ path, body, markdown string }
	sends := make(chan publish, 4)
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock-token" {
			t.Error("missing ntfy token")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /incoming/json":
			switch r.URL.RawQuery {
			case "poll=1&since=1s":
				fmt.Fprintln(w, `{"event":"open","topic":"incoming"}`)
			case "since=now":
				for _, event := range []string{
					`{"event":"keepalive","topic":"incoming","message":"skip"}`,
					`{"event":"message","topic":"incoming","id":"own","message":"echo","tags":["slimebot-origin"]}`,
					`{"event":"message","topic":"incoming","id":"1","message":"hello"}`,
					`{"event":"message","topic":"incoming","id":"1","message":"hello"}`,
				} {
					fmt.Fprintln(w, event)
				}
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				close(stopped)
			default:
				t.Errorf("unexpected ntfy query: %s", r.URL.RawQuery)
				http.NotFound(w, r)
			}
		case "POST /outgoing", "POST /scheduled-topic":
			if r.Header.Get("X-SlimeBot-Origin") != "1" || r.Header.Get("X-Tags") != originTag {
				t.Error("missing origin markers")
			}
			data, _ := io.ReadAll(r.Body)
			sends <- publish{r.URL.Path, string(data), r.Header.Get("X-Markdown")}
		default:
			t.Errorf("unexpected ntfy request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"serverUrl":%q,"topic":"incoming","replyTopic":"outgoing","token":"mock-token"}`, server.URL), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	if got := platformtest.Await(t, sends); got != (publish{"/outgoing", "reply: hello", "yes"}) {
		t.Fatalf("unexpected ntfy publish: %+v", got)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(sends) != 0 {
		t.Fatal("duplicate or own ntfy message dispatched")
	}
	meta := map[string]string{platforms.ProactiveMetadataKey: "true"}
	if err := a.SendTextWithContext(t.Context(), "scheduled-topic", "**report**", meta); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, sends); got != (publish{"/scheduled-topic", "**report**", "yes"}) {
		t.Fatalf("unexpected proactive notification: %+v", got)
	}
	plain, err := NewRuntimeAdapter(fmt.Sprintf(`{"serverUrl":%q,"topic":"outgoing","token":"mock-token","markdown":false}`, server.URL), platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.(*adapter).SendTextWithContext(t.Context(), "scheduled-topic", "**report**", meta); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, sends); got != (publish{"/scheduled-topic", "report", ""}) {
		t.Fatalf("unexpected plain text notification: %+v", got)
	}
	if err := a.SendTextWithContext(t.Context(), "../wrong", "report", meta); err == nil {
		t.Fatal("accepted an invalid proactive topic")
	}
}
