package matrix

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestPasswordLoginSyncCursorAndSend(t *testing.T) {
	sends := make(chan map[string]string, 4)
	waiting, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api := strings.TrimPrefix(r.URL.Path, "/_matrix/client/v3")
		if api != "/login" && r.Header.Get("Authorization") != "Bearer access" {
			t.Error("missing Matrix access token")
		}
		switch {
		case r.Method == http.MethodPost && api == "/login":
			var login struct {
				Type, Password string
				Identifier     map[string]string
			}
			if platformtest.JSON(t, r, &login) && (login.Type != "m.login.password" || login.Password != "password" ||
				login.Identifier["type"] != "m.id.user" || login.Identifier["user"] != "@bot:example.test") {
				t.Errorf("invalid login: %+v", login)
			}
			fmt.Fprint(w, `{"access_token":"access"}`)
		case r.Method == http.MethodGet && api == "/account/whoami":
			fmt.Fprint(w, `{"user_id":"@bot:example.test"}`)
		case r.Method == http.MethodGet && api == "/sync":
			switch since := r.URL.Query().Get("since"); since {
			case "":
				fmt.Fprint(w, `{"next_batch":"first","account_data":{"events":[
					{"type":"m.push_rules","content":{"global":{"override":[]}}},
					{"type":"m.direct","content":{"@peer:example.test":["!direct:example.test"]}}]},
					"rooms":{"join":{"!direct:example.test":{"timeline":{"events":[
					{"type":"m.room.message","sender":"@peer:example.test","event_id":"$old","content":{"msgtype":"m.text","body":"old"}}]}}}}}`)
			case "first":
				if r.URL.Query().Get("timeout") != "30000" {
					t.Error("incremental sync must use long polling")
				}
				fmt.Fprint(w, `{"next_batch":"second","rooms":{"join":{
					"!direct:example.test":{"timeline":{"events":[
					{"type":"m.room.message","sender":"@bot:example.test","event_id":"$echo","content":{"msgtype":"m.text","body":"own"}},
					{"type":"m.room.message","sender":"@peer:example.test","event_id":"$new","content":{"msgtype":"m.text","body":"hi"}}]}},
					"!group:example.test":{"timeline":{"events":[
					{"type":"m.room.message","sender":"@peer:example.test","event_id":"$ignored","content":{"msgtype":"m.text","body":"unmentioned"}},
					{"type":"m.room.message","sender":"@peer:example.test","event_id":"$mention","content":{"msgtype":"m.text","body":"@bot:example.test: group hi","m.mentions":{"user_ids":["@bot:example.test"]}}}]}}}}}`)
			case "second":
				close(waiting)
				<-r.Context().Done()
				close(stopped)
			default:
				t.Errorf("unexpected Matrix cursor: %q", since)
				http.NotFound(w, r)
			}
		case r.Method == http.MethodPut && strings.HasPrefix(api, "/rooms/"):
			var msg map[string]string
			if platformtest.JSON(t, r, &msg) {
				room, txn, ok := strings.Cut(strings.TrimPrefix(api, "/rooms/"), "/send/m.room.message/")
				if !ok || txn == "" {
					t.Errorf("wrong Matrix send URL: %s", api)
				}
				msg["room"] = room
				sends <- msg
			}
			fmt.Fprint(w, `{"event_id":"$reply"}`)
		default:
			t.Errorf("unexpected Matrix request: %s %s", r.Method, api)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"homeserver":%q,"userId":"@bot:example.test","password":"password"}`, server.URL), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	platformtest.Await(t, waiting)
	replies := map[string]string{}
	for range 2 {
		got := platformtest.Await(t, sends)
		if got["msgtype"] != "m.text" || got["format"] != "org.matrix.custom.html" || got["formatted_body"] != got["body"] {
			t.Fatalf("wrong Matrix message: %v", got)
		}
		replies[got["room"]] = got["body"]
	}
	if replies["!direct:example.test"] != "reply: hi" || replies["!group:example.test"] != "reply: group hi" {
		t.Fatalf("wrong Matrix replies: %v", replies)
	}
	if err := a.SendTextWithContext(t.Context(), "!direct:example.test", "**bold** [docs](https://example.com)", nil); err != nil {
		t.Fatal(err)
	}
	payload := platformtest.Await(t, sends)
	if payload["body"] != "bold docs (https://example.com)" ||
		payload["formatted_body"] != `<strong>bold</strong> <a href="https://example.com">docs</a>` {
		t.Fatalf("wrong rich Matrix message: %v", payload)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(sends) != 0 {
		t.Fatal("historical, unmentioned or own Matrix message dispatched")
	}
}
