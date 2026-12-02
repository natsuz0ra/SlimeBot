package discord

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

func TestGatewayMessagesAndComponentApproval(t *testing.T) {
	broker := platforms.NewApprovalBroker()
	approve, reject, err := broker.RegisterForPlatform("discord", "tool", "channel", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	type outbound struct {
		Content         string
		AllowedMentions *struct{ Parse []string } `json:"allowed_mentions"`
		Components      []struct {
			Type       int
			Components []struct {
				Type, Style int
				CustomID    string `json:"custom_id"`
			}
		}
	}
	sends := make(chan outbound, 8)
	acknowledged := make(chan int, 1)
	hearted, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/interactions/") && r.URL.Path != "/ws" && r.Header.Get("Authorization") != "Bot mock-bot" {
			t.Errorf("wrong authorization for %s", r.URL.Path)
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /users/@me":
			fmt.Fprint(w, `{"id":"self","bot":true}`)
		case "GET /gateway/bot":
			fmt.Fprintf(w, `{"url":%q}`, "ws://"+r.Host+"/ws")
		case "GET /ws":
			defer close(stopped)
			if r.URL.Query().Get("v") != "10" || r.URL.Query().Get("encoding") != "json" {
				t.Errorf("Gateway query: %v", r.URL.RawQuery)
			}
			conn := platformtest.Upgrade(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			if !platformtest.WriteSocketJSON(t, conn, `{"op":10,"d":{"heartbeat_interval":60000}}`) {
				return
			}
			var identify struct {
				Op   int
				Data struct {
					Token   string
					Intents int
				} `json:"d"`
			}
			if !platformtest.ReadSocketJSON(t, conn, &identify) {
				return
			}
			if identify.Op != 2 || identify.Data.Token != "mock-bot" || identify.Data.Intents != (1<<9)|(1<<12)|(1<<15) {
				t.Errorf("Identify: %+v", identify)
			}
			for _, message := range []string{
				`{"op":0,"s":1,"t":"READY","d":{"session_id":"session"}}`,
				`{"op":0,"s":2,"t":"MESSAGE_CREATE","d":{"id":"self-id","content":"ignore self","channel_id":"channel","author":{"id":"self"}}}`,
				`{"op":0,"s":3,"t":"MESSAGE_CREATE","d":{"id":"other-bot","content":"ignore bot","channel_id":"channel","author":{"id":"other","bot":true}}}`,
				`{"op":0,"s":4,"t":"MESSAGE_CREATE","d":{"id":"incoming","content":"<@self> hello","channel_id":"channel","guild_id":"guild","author":{"id":"peer"},"mentions":[{"id":"self"}]}}`,
				fmt.Sprintf(`{"op":0,"s":5,"t":"INTERACTION_CREATE","d":{"id":"interaction","token":"interaction-token","type":3,"channel_id":"channel","member":{"user":{"id":"peer"}},"data":{"component_type":2,"custom_id":%q}}}`, approve),
				`{"op":1,"d":null}`,
			} {
				if !platformtest.WriteSocketJSON(t, conn, message) {
					return
				}
			}
			var heartbeat struct {
				Op  int
				Seq int `json:"d"`
			}
			if !platformtest.ReadSocketJSON(t, conn, &heartbeat) {
				return
			}
			if heartbeat.Op != 1 || heartbeat.Seq != 5 {
				t.Errorf("heartbeat: %+v", heartbeat)
			}
			if platformtest.WriteSocketJSON(t, conn, `{"op":11,"d":null}`) {
				close(hearted)
				platformtest.ExpectClosed(t, conn)
			}
		case "POST /channels/channel/messages":
			var msg outbound
			if platformtest.JSON(t, r, &msg) {
				sends <- msg
			}
			fmt.Fprint(w, "{}")
		case "POST /interactions/interaction/interaction-token/callback":
			var body struct{ Type int }
			if platformtest.JSON(t, r, &body) {
				acknowledged <- body.Type
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Discord request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, broker)}
	rt, err := NewRuntimeAdapter(`{"botToken":"mock-bot"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api = server.URL
	a.client = platformtest.Client(t, server)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	if msg := platformtest.Await(t, sends); msg.Content != "reply: hello" || len(msg.Components) != 0 ||
		msg.AllowedMentions == nil || msg.AllowedMentions.Parse == nil || len(msg.AllowedMentions.Parse) != 0 {
		t.Fatalf("Discord reply: %+v", msg)
	}
	if ack := platformtest.Await(t, acknowledged); ack != 6 {
		t.Fatalf("interaction ACK type: %d", ack)
	}
	platformtest.WaitApproval(t, broker, "discord", "tool", true)
	platformtest.Await(t, hearted)

	if err := a.SendApprovalWithContext(t.Context(), "channel", "approval", approve, reject, nil); err != nil {
		t.Fatal(err)
	}
	buttons := platformtest.Await(t, sends)
	if buttons.Content != "approval" || len(buttons.Components) != 1 || buttons.Components[0].Type != 1 {
		t.Fatalf("Discord approval row: %+v", buttons)
	}
	items := buttons.Components[0].Components
	if len(items) != 2 || items[0].Type != 2 || items[0].Style != 3 || items[0].CustomID != approve ||
		items[1].Type != 2 || items[1].Style != 4 || items[1].CustomID != reject {
		t.Fatalf("Discord approval buttons: %+v", items)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(sends) != 0 {
		t.Errorf("unexpected extra messages: %d", len(sends))
	}
}

func TestNativeCommandRegistrationAndReply(t *testing.T) {
	steps := make(chan string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var input struct {
			Name    string
			Type    int
			Content string
			Options []commandOption
		}
		if !platformtest.JSON(t, req, &input) {
			return
		}
		switch req.Method + " " + req.URL.Path {
		case "POST /applications/app/commands":
			if input.Name != "slimebot" || len(input.Options) < 2 || input.Options[0].Name != "help" {
				t.Errorf("application command = %+v", input)
			}
			steps <- "registered"
		case "POST /interactions/event/token/callback":
			if input.Type != 5 {
				t.Errorf("ack type = %d", input.Type)
			}
			steps <- "acknowledged"
		case "PATCH /webhooks/app/token/messages/@original":
			if !strings.Contains(input.Content, "Available commands (2/2)") {
				t.Errorf("command reply = %q", input.Content)
			}
			steps <- "replied"
		default:
			t.Errorf("unexpected Discord request: %s %s", req.Method, req.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(nil, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(`{"botToken":"mock-bot"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api, a.client = server.URL, platformtest.Client(t, server)
	if err := a.StartWorker(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	defer platformtest.Stop(t, a)
	a.registerCommands(t.Context(), "app")
	a.interaction([]byte(`{"id":"event","token":"token","type":2,"application_id":"app","channel_id":"topic","user":{"id":"user"},"data":{"name":"slimebot","options":[{"name":"help","options":[{"name":"argument","value":"2"}]}]}}`))
	for _, want := range []string{"registered", "acknowledged", "replied"} {
		if got := platformtest.Await(t, steps); got != want {
			t.Fatalf("step = %s, want %s", got, want)
		}
	}
}
