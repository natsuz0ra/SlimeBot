package slack

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestSocketModeEnvelopeAndBlockKitApproval(t *testing.T) {
	broker := platforms.NewApprovalBroker()
	approve, reject, err := broker.RegisterForPlatform("slack", "tool", "channel", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	type outbound struct {
		Channel, Text string
		Mrkdwn        bool
		Thread        string `json:"thread_ts"`
		Blocks        []struct {
			Type     string
			Elements []struct {
				Type, Value string
				ActionID    string `json:"action_id"`
			}
		}
	}
	sends := make(chan outbound, 8)
	acks, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := func(token string) {
			if r.Header.Get("Authorization") != "Bearer "+token {
				t.Errorf("wrong Slack authorization for %s", r.URL.Path)
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /auth.test":
			auth("mock-bot")
			fmt.Fprint(w, `{"ok":true,"user_id":"self","bot_id":"B012"}`)
		case "POST /apps.connections.open":
			auth("mock-app")
			fmt.Fprintf(w, `{"ok":true,"url":%q}`, "ws://"+r.Host+"/ws")
		case "GET /ws":
			defer close(stopped)
			conn := platformtest.Upgrade(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			for i, body := range []string{
				`{"type":"hello"}`,
				`{"type":"events_api","envelope_id":"env-1","payload":{"event_id":"e1","event":{"type":"message","user":"self","channel":"DA","channel_type":"im","text":"ignore self","ts":"123.01"}}}`,
				`{"type":"events_api","envelope_id":"env-2","payload":{"event_id":"e2","event":{"type":"app_mention","user":"peer","channel":"channel","channel_type":"channel","text":"<@self> hello","ts":"123.02"}}}`,
				fmt.Sprintf(`{"type":"interactive","envelope_id":"env-3","payload":{"type":"block_actions","user":{"id":"peer"},"container":{"channel_id":"channel"},"actions":[{"type":"button","action_id":"slimebot_reject","action_ts":"123.03","value":%q}]}}`, reject),
				`{"type":"slash_commands","envelope_id":"env-4","payload":{"command":"/slimebot","text":"help","channel_id":"D01","user_id":"peer","trigger_id":"cmd-1"}}`,
			} {
				if !platformtest.WriteSocketJSON(t, conn, body) {
					return
				}
				if i == 0 {
					continue
				}
				var ack map[string]string
				if !platformtest.ReadSocketJSON(t, conn, &ack) {
					return
				}
				if len(ack) != 1 || ack["envelope_id"] != fmt.Sprintf("env-%d", i) {
					t.Errorf("Socket Mode ACK %d: %v", i, ack)
				}
			}
			close(acks)
			platformtest.ExpectClosed(t, conn)
		case "POST /chat.postMessage":
			auth("mock-bot")
			var msg outbound
			if platformtest.JSON(t, r, &msg) {
				sends <- msg
			}
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Errorf("unexpected Slack request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, broker)}
	rt, err := NewRuntimeAdapter(`{"botToken":"mock-bot","appToken":"mock-app"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api = server.URL
	a.client = platformtest.Client(t, server)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	platformtest.Await(t, acks)
	for range 2 {
		got := platformtest.Await(t, sends)
		switch got.Channel {
		case "channel":
			if got.Text != "reply: hello" || got.Thread != "123.02" {
				t.Fatalf("thread reply: %+v", got)
			}
		case "D01":
			if !strings.Contains(got.Text, "Available commands") || got.Thread != "" {
				t.Fatalf("slash command reply: %+v", got)
			}
		default:
			t.Fatalf("unexpected Slack reply: %+v", got)
		}
	}
	platformtest.WaitApproval(t, broker, "slack", "tool", false)
	if err := a.SendTextWithContext(t.Context(), "channel", "**bold** [docs](https://example.com) & <raw>", nil); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, sends); !got.Mrkdwn || got.Text != "*bold* <https://example.com|docs> &amp; &lt;raw&gt;" {
		t.Fatalf("Slack mrkdwn payload: %+v", got)
	}
	if err := a.SendApprovalWithContext(t.Context(), "channel", "approval", approve, reject, map[string]string{"thread": "123.02"}); err != nil {
		t.Fatal(err)
	}
	got := platformtest.Await(t, sends)
	if got.Text != "approval" || got.Thread != "123.02" || len(got.Blocks) != 2 || got.Blocks[1].Type != "actions" {
		t.Fatalf("Block Kit approval: %+v", got)
	}
	elements := got.Blocks[1].Elements
	if len(elements) != 2 || elements[0].Type != "button" || elements[0].ActionID != "slimebot_approve" || elements[0].Value != approve ||
		elements[1].ActionID != "slimebot_reject" || elements[1].Value != reject {
		t.Fatalf("Block Kit actions: %+v", elements)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(sends) != 0 {
		t.Errorf("unexpected extra messages: %d", len(sends))
	}
}
