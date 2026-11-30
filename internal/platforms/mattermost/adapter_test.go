package mattermost

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestWebSocketAuthenticationMentionAndThread(t *testing.T) {
	sends := make(chan map[string]string, 6)
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /team/api/v4/users/me":
			if r.Header.Get("Authorization") != "Bearer mock" {
				t.Error("missing Mattermost token")
			}
			fmt.Fprint(w, `{"id":"self","username":"helper"}`)
		case "GET /team/api/v4/websocket":
			defer close(stopped)
			conn := platformtest.Upgrade(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			var auth struct {
				Seq    int
				Action string
				Data   map[string]string
			}
			if !platformtest.ReadSocketJSON(t, conn, &auth) {
				return
			}
			if auth.Action != "authentication_challenge" || auth.Data["token"] != "mock" || auth.Seq != 1 {
				t.Errorf("unexpected Mattermost handshake: %+v", auth)
			}
			if !platformtest.WriteSocketJSON(t, conn, `{"event":"hello"}`) ||
				!platformtest.WriteSocketJSON(t, conn, `{"seq_reply":1,"status":"OK"}`) {
				return
			}
			for _, post := range []string{
				`{"id":"echo","user_id":"self","channel_id":"chan","message":"@helper own"}`,
				`{"id":"ignored","user_id":"peer","channel_id":"chan","message":"@helper-other unmentioned"}`,
				`{"id":"p1","user_id":"peer","channel_id":"chan","message":"@helper hello","root_id":"root"}`,
				`{"id":"p1","user_id":"peer","channel_id":"chan","message":"@helper hello","root_id":"root"}`,
				`{"id":"p2","user_id":"peer","channel_id":"chan","message":"@helper top"}`,
			} {
				if !platformtest.WriteSocketJSON(t, conn, fmt.Sprintf(`{"event":"posted","data":{"post":%q,"channel_type":"O"}}`, post)) {
					return
				}
			}
			platformtest.ExpectClosed(t, conn)
		case "POST /team/api/v4/posts":
			if r.Header.Get("Authorization") != "Bearer mock" {
				t.Error("missing Mattermost token")
			}
			var msg map[string]string
			if platformtest.JSON(t, r, &msg) {
				sends <- msg
			}
		default:
			t.Errorf("unexpected Mattermost route: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"serverUrl":%q,"token":"mock","replyMode":"thread"}`, server.URL+"/team/"), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	roots := map[string]string{}
	for range 2 {
		got := platformtest.Await(t, sends)
		if got["channel_id"] != "chan" {
			t.Fatalf("wrong reply destination: %v", got)
		}
		roots[got["message"]] = got["root_id"]
	}
	if roots["reply: hello"] != "root" || roots["reply: top"] != "p2" {
		t.Fatalf("wrong thread roots: %v", roots)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(sends) != 0 {
		t.Fatal("extra Mattermost replies")
	}
}
