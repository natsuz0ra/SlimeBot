package qqbot

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestGatewayDispatchAndRESTTokenRefresh(t *testing.T) {
	type outbound struct {
		path, auth string
		Content    string
		MsgID      string `json:"msg_id"`
		MsgSeq     int    `json:"msg_seq"`
		MsgType    *int   `json:"msg_type"`
	}
	requests := make(chan outbound, 12)
	hearted, stopped := make(chan struct{}), make(chan struct{})
	var tokenRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch r.Method + " " + r.URL.Path {
		case "POST /app/getAppAccessToken":
			var creds map[string]string
			if platformtest.JSON(t, r, &creds) && (creds["appId"] != "app" || creds["clientSecret"] != "mock-secret") {
				t.Errorf("token request: %v", creds)
			}
			fmt.Fprintf(w, `{"access_token":"token-%d","expires_in":"3600"}`, tokenRequests.Add(1))
		case "GET /gateway":
			if auth != "QQBot token-1" {
				t.Errorf("gateway authorization: %q", auth)
			}
			fmt.Fprintf(w, `{"url":%q}`, "ws://"+r.Host+"/ws")
		case "GET /ws":
			defer close(stopped)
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
					Shard   [2]int
				} `json:"d"`
			}
			if !platformtest.ReadSocketJSON(t, conn, &identify) {
				return
			}
			if identify.Op != 2 || identify.Data.Token != "QQBot token-1" ||
				identify.Data.Intents != (1<<25)|(1<<30)|(1<<12)|(1<<26) || identify.Data.Shard != [2]int{0, 1} {
				t.Errorf("Identify: %+v", identify)
			}
			for _, payload := range []string{
				`{"op":0,"s":1,"t":"READY","d":{"session_id":"session","user":{"id":"self"}}}`,
				`{"op":0,"s":2,"t":"C2C_MESSAGE_CREATE","d":{"id":"self","content":"ignore self","author":{"id":"self","user_openid":"self-open"}}}`,
				`{"op":0,"s":3,"t":"C2C_MESSAGE_CREATE","d":{"id":"direct-id","content":"direct","author":{"user_openid":"peer"}}}`,
				`{"op":0,"s":4,"t":"GROUP_AT_MESSAGE_CREATE","d":{"id":"group-id","content":"<@123> group","group_openid":"group","author":{"member_openid":"peer"}}}`,
				`{"op":0,"s":5,"t":"AT_MESSAGE_CREATE","d":{"id":"channel-id","content":"<@!123> guild","channel_id":"channel","guild_id":"guild","author":{"id":"peer"}}}`,
				`{"op":0,"s":6,"t":"DIRECT_MESSAGE_CREATE","d":{"id":"dm-id","content":"guild DM","guild_id":"guild","author":{"id":"peer"}}}`,
				`{"op":1,"d":null}`,
			} {
				if !platformtest.WriteSocketJSON(t, conn, payload) {
					return
				}
			}
			var ping struct {
				Op  int
				Seq int `json:"d"`
			}
			if !platformtest.ReadSocketJSON(t, conn, &ping) {
				return
			}
			if ping.Op != 1 || ping.Seq != 6 {
				t.Errorf("gateway heartbeat: %+v", ping)
			}
			if platformtest.WriteSocketJSON(t, conn, `{"op":11,"d":null}`) {
				close(hearted)
				platformtest.ExpectClosed(t, conn)
			}
		default:
			if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/messages") {
				t.Errorf("unexpected QQ request: %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
				return
			}
			got := outbound{path: r.URL.Path, auth: auth}
			if !platformtest.JSON(t, r, &got) {
				return
			}
			requests <- got
			if got.path == "/v2/users/peer/messages" && auth == "QQBot token-1" {
				http.Error(w, "mock expired token", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"id":"sent"}`)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewRuntimeAdapter(`{"appId":"app","clientSecret":"mock-secret"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api, a.oauth = server.URL, server.URL+"/app/getAppAccessToken"
	a.client = platformtest.Client(t, server)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	platformtest.Await(t, hearted)

	type expectedReply struct{ id, text string }
	want := map[string]expectedReply{
		"/v2/users/peer/messages":    {"direct-id", "reply: direct"},
		"/v2/groups/group/messages":  {"group-id", "reply: group"},
		"/channels/channel/messages": {"channel-id", "reply: guild"},
		"/dms/guild/messages":        {"dm-id", "reply: guild DM"},
	}
	seen := map[string][]outbound{}
	for range 5 {
		got := platformtest.Await(t, requests)
		match, ok := want[got.path]
		if !ok || got.MsgID != match.id || got.Content != match.text || got.MsgSeq != 1 ||
			got.MsgType == nil || *got.MsgType != 0 {
			t.Errorf("unexpected initial REST reply: %+v", got)
		}
		seen[got.path] = append(seen[got.path], got)
	}
	const direct = "/v2/users/peer/messages"
	if got := seen[direct]; len(got) != 2 || got[0].auth != "QQBot token-1" || got[1].auth != "QQBot token-2" {
		t.Fatalf("authentication retry: %+v", got)
	}
	for _, path := range []string{"/v2/groups/group/messages", "/channels/channel/messages", "/dms/guild/messages"} {
		if len(seen[path]) != 1 {
			t.Errorf("reply count for %s = %d", path, len(seen[path]))
		}
	}
	if err := a.SendTextWithContext(t.Context(), "c2c:peer", "second", map[string]string{"messageID": "direct-id"}); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, requests); got.path != direct || got.auth != "QQBot token-2" || got.MsgID != "direct-id" || got.MsgSeq != 2 || got.Content != "second" {
		t.Fatalf("second reply: %+v", got)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if tokenRequests.Load() != 2 || len(requests) != 0 {
		t.Fatalf("token requests = %d, extra messages = %d", tokenRequests.Load(), len(requests))
	}
}
