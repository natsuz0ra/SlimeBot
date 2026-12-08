package qqbot

import (
	"errors"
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
		MsgSeq     *int   `json:"msg_seq"`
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
		v2 := strings.HasPrefix(got.path, "/v2/")
		if !ok || got.MsgID != match.id || got.Content != match.text ||
			v2 && (got.MsgSeq == nil || *got.MsgSeq != 1 || got.MsgType == nil || *got.MsgType != 0) ||
			!v2 && (got.MsgSeq != nil || got.MsgType != nil) {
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
	if got := platformtest.Await(t, requests); got.path != direct || got.auth != "QQBot token-2" || got.MsgID != "direct-id" || got.MsgSeq == nil || *got.MsgSeq != 2 || got.Content != "second" {
		t.Fatalf("second reply: %+v", got)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if tokenRequests.Load() != 2 || len(requests) != 0 {
		t.Fatalf("token requests = %d, extra messages = %d", tokenRequests.Load(), len(requests))
	}
}

func TestSendMarkdownPolicy(t *testing.T) {
	type outbound struct {
		Content  string
		Markdown map[string]string
		MsgType  int    `json:"msg_type"`
		MsgID    string `json:"msg_id"`
		MsgSeq   uint32 `json:"msg_seq"`
	}
	const text = "**bold** [hidden](https://docs.example.com) https://example.org"
	for _, tc := range []struct {
		name, config string
		reject       bool
		want         []int
	}{
		{"plain by default", "", false, []int{0}},
		{"native markdown", `,"markdownSupport":true`, false, []int{2}},
		{"markdown rejection plus URL rejection", `,"markdownSupport":true`, true, []int{2, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := make(chan outbound, len(tc.want)+1)
			var sequence atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					fmt.Fprint(w, `{"access_token":"test-token","expires_in":3600}`)
					return
				}
				var body outbound
				if platformtest.JSON(t, r, &body) {
					calls <- body
				}
				switch attempt := sequence.Add(1); {
				case tc.reject && attempt == 1:
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprint(w, `{"code":1234,"message":"Markdown permission required"}`)
				case tc.reject && attempt == 2:
					fmt.Fprint(w, `{"code":40054005,"message":"Link restricted"}`)
				default:
					fmt.Fprint(w, `{"id":"sent"}`)
				}
			}))
			defer server.Close()
			rt, err := NewRuntimeAdapter(`{"appId":"app","clientSecret":"mock-secret"`+tc.config+"}", platforms.AdapterDeps{})
			if err != nil {
				t.Fatal(err)
			}
			a := rt.(*adapter)
			a.api, a.oauth, a.client = server.URL, server.URL+"/token", platformtest.Client(t, server)
			a.replies.Put("group:room\x00inbound", &reply{id: "inbound"})
			if err := a.SendTextWithContext(t.Context(), "group:room", text, map[string]string{"messageID": "inbound"}); err != nil {
				t.Fatal(err)
			}
			for i, kind := range tc.want {
				got := platformtest.Await(t, calls)
				if got.MsgID != "inbound" || got.MsgSeq != uint32(i+1) || got.MsgType != kind {
					t.Fatalf("attempt %d = %+v", i+1, got)
				}
				if kind == 2 {
					if got.Content != "" || got.Markdown["content"] != text {
						t.Errorf("wrong Markdown payload: %+v", got)
					}
					continue
				}
				plain := "bold hidden https://example.org"
				if i == 2 {
					plain = "bold hidden example[.]org"
				}
				if got.Content != plain || got.Markdown != nil {
					t.Errorf("wrong text payload: %+v", got)
				}
			}
			if len(calls) != 0 {
				t.Fatal("unexpected additional send")
			}
		})
	}
}

func TestSendRetriesLinkRejectionOnceWithDefangedURL(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		rejectBoth bool
	}{
		{name: "HTTP error code", status: 400, body: `{"code":40054005,"message":"Link restricted"}`},
		{name: "success status with API error", status: 200, body: `{"code":304003,"message":"Link restricted"}`},
		{name: "URL restriction in message", status: 400, body: `{"code":123,"message":"不允许发送URL"}`, rejectBoth: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type payload struct {
				Content string
				MsgID   string `json:"msg_id"`
				MsgSeq  uint32 `json:"msg_seq"`
			}
			const token = "private-test-access"
			requests := make(chan payload, 5)
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					fmt.Fprintf(w, `{"access_token":%q,"expires_in":3600}`, token)
					return
				}
				if r.URL.Path != "/v2/groups/room/messages" {
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
				var p payload
				if !platformtest.JSON(t, r, &p) {
					return
				}
				requests <- p
				if attempts.Add(1) == 1 || tc.rejectBoth {
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.body)
					return
				}
				fmt.Fprint(w, `{"id":"sent"}`)
			}))
			defer server.Close()
			runtime, err := NewRuntimeAdapter(`{"appId":"app","clientSecret":"mock-secret"}`, platforms.AdapterDeps{})
			if err != nil {
				t.Fatal(err)
			}
			a := runtime.(*adapter)
			a.api, a.oauth, a.client = server.URL, server.URL+"/token", platformtest.Client(t, server)
			a.replies.Put("group:room\x00inbound", &reply{id: "inbound"})
			const original = "See https://docs.example.com/v1.2?q=a.b, or HTTP://site.test."
			const defanged = "See docs[.]example[.]com/v1.2?q=a.b, or site[.]test."
			err = a.SendTextWithContext(t.Context(), "group:room", original, map[string]string{"messageID": "inbound"})
			if tc.rejectBoth {
				var status platforms.PlatformHTTPError
				var rejection *platforms.PlatformResponseError
				if !errors.As(err, &status) || int(status) != 400 || !errors.As(err, &rejection) || rejection.Code != 123 || rejection.BodySnippet != "不允许发送URL" {
					t.Fatalf("rejection = %#v, status = %d", rejection, status)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if attempts.Load() != 2 {
				t.Fatalf("attempts = %d", attempts.Load())
			}
			for i, expected := range []string{original, defanged} {
				if got := <-requests; got != (payload{Content: expected, MsgID: "inbound", MsgSeq: uint32(i + 1)}) {
					t.Errorf("attempt %d payload = %+v", i+1, got)
				}
			}
		})
	}
}
