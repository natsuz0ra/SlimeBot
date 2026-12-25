package qqbot

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestGatewayDispatchAndRESTTokenRefresh(t *testing.T) {
	type outbound struct {
		path, auth string
		Content    string
		Markdown   map[string]string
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
		if !ok || got.MsgID != match.id ||
			v2 && (got.Content != "" || got.Markdown["content"] != match.text || got.MsgSeq == nil || *got.MsgSeq != 1 || got.MsgType == nil || *got.MsgType != 2) ||
			!v2 && (got.Content != match.text || got.Markdown != nil || got.MsgSeq != nil || got.MsgType != nil) {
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
	if got := platformtest.Await(t, requests); got.path != direct || got.auth != "QQBot token-2" || got.MsgID != "direct-id" || got.MsgSeq == nil || *got.MsgSeq != 2 || got.MsgType == nil || *got.MsgType != 2 || got.Content != "" || got.Markdown["content"] != "second" {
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
		{"native markdown by default", "", false, []int{2}},
		{"plain when disabled", `,"markdownSupport":false`, false, []int{0}},
		{"markdown rejection plus URL rejection", "", true, []int{2, 0, 0}},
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
			a.replies.Put("group:room\x00inbound", &reply{id: "inbound", receivedAt: time.Now()})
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
			runtime, err := NewRuntimeAdapter(`{"appId":"app","clientSecret":"mock-secret","markdownSupport":false}`, platforms.AdapterDeps{})
			if err != nil {
				t.Fatal(err)
			}
			a := runtime.(*adapter)
			a.api, a.oauth, a.client = server.URL, server.URL+"/token", platformtest.Client(t, server)
			a.replies.Put("group:room\x00inbound", &reply{id: "inbound", receivedAt: time.Now()})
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

func TestSendLongTextUsesCatalogLimit(t *testing.T) {
	first, second := strings.Repeat("甲", 2500), strings.Repeat("乙", 1800)
	paragraph := strings.Repeat("丙", 1000) + "\n" + second
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		{"single message", first, []string{first}},
		{"paragraph boundary", first + "\n\n" + paragraph, []string{first, paragraph}},
		{"line boundary", first + "\n" + second, []string{first, second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests, err := sendMockQQText(t, false, tc.text, acceptQQText)
			if err != nil {
				t.Fatal(err)
			}
			assertQQTextRequests(t, requests, 0, tc.want...)
		})
	}
}

func TestSendRetriesLengthRejection(t *testing.T) {
	left, right := strings.Repeat("甲", 1000)+"\n", strings.Repeat("乙", 1250)
	text := left + right
	for _, tc := range []struct {
		name, message string
		status        int
	}{
		{"HTTP error", "Message content length exceeded", http.StatusBadRequest},
		{"API error", "消息内容超过字数限制", http.StatusOK},
		{"payload too large status", "", http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests, err := sendMockQQText(t, false, text, func(attempt int) (int, string) {
				if attempt == 1 {
					return tc.status, fmt.Sprintf(`{"code":123,"message":%q}`, tc.message)
				}
				return acceptQQText(attempt)
			})
			if err != nil {
				t.Fatal(err)
			}
			assertQQTextRequests(t, requests, 0, text, left, right)
		})
	}
}

func TestSendRetriesLengthRejectionWithBalancedMarkdownFences(t *testing.T) {
	const opening, closing = "````go\n", "\n````"
	left, right := "    "+strings.Repeat("甲", 1000)+"\n", "    "+strings.Repeat("乙", 1250)
	text := opening + left + right + closing
	requests, err := sendMockQQText(t, true, text, func(attempt int) (int, string) {
		if attempt == 1 {
			return http.StatusBadRequest, `{"code":123,"message":"Markdown content too long"}`
		}
		return acceptQQText(attempt)
	})
	if err != nil {
		t.Fatal(err)
	}
	assertQQTextRequests(t, requests, 2, text, opening+left+closing, opening+right+closing)
}

func TestSendStopsSplittingAtMinimumLength(t *testing.T) {
	requests, err := sendMockQQText(t, false, strings.Repeat("字", 1200), func(_ int) (int, string) {
		return http.StatusBadRequest, `{"code":123,"message":"内容过长"}`
	})
	var rejection *platforms.PlatformResponseError
	if !errors.As(err, &rejection) || rejection.Status != http.StatusBadRequest || rejection.Code != 123 || err != rejection {
		t.Fatalf("send error = %v, rejection = %#v", err, rejection)
	}
	assertQQTextRequests(t, requests, 0, strings.Repeat("字", 1200), strings.Repeat("字", 600),
		strings.Repeat("字", 300), strings.Repeat("字", 150))
}

func TestSendLengthFallbackReportsPartialDelivery(t *testing.T) {
	left, right := strings.Repeat("甲", 1000)+"\n", strings.Repeat("乙", 1000)
	requests, err := sendMockQQText(t, false, left+right, func(attempt int) (int, string) {
		switch attempt {
		case 1:
			return http.StatusBadRequest, `{"code":123,"message":"内容过长"}`
		case 3:
			return http.StatusBadGateway, `{"code":456,"message":"Service unavailable"}`
		default:
			return acceptQQText(attempt)
		}
	})
	var rejection *platforms.PlatformResponseError
	if !errors.As(err, &rejection) || rejection.Code != 456 || errors.Unwrap(err) != rejection {
		t.Fatalf("expected wrapped partial delivery error, got %v (%#v)", err, rejection)
	}
	assertQQTextRequests(t, requests, 0, left+right, left, right)
}

func TestSendLengthFallbackAndLinkDefanging(t *testing.T) {
	left := strings.Repeat("甲", 1000) + " https://example.org\n"
	defangedLeft := strings.Repeat("甲", 1000) + " example[.]org\n"
	right := strings.Repeat("乙", 1000)
	const lengthRejection = `{"code":123,"message":"Content too long"}`
	const linkRejection = `{"code":40054005,"message":"URL too long"}`
	for _, tc := range []struct {
		name   string
		errors []string
		want   []string
	}{
		{"length rejection then link", []string{lengthRejection, linkRejection}, []string{left + right, left, defangedLeft, right}},
		{"link rejection then length", []string{linkRejection, lengthRejection}, []string{left + right, defangedLeft + right, defangedLeft, right}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests, err := sendMockQQText(t, false, left+right, func(attempt int) (int, string) {
				if attempt <= len(tc.errors) {
					return http.StatusBadRequest, tc.errors[attempt-1]
				}
				return acceptQQText(attempt)
			})
			if err != nil {
				t.Fatal(err)
			}
			assertQQTextRequests(t, requests, 0, tc.want...)
		})
	}
}

func TestIsLengthRejection(t *testing.T) {
	for _, tc := range []struct {
		status  platforms.PlatformHTTPError
		code    int
		message string
		want    bool
	}{
		{http.StatusBadRequest, 0, "Message exceeds the maximum size", true},
		{0, 123, "消息内容超长", true},
		{0, 123, "消息长度超出范围", true},
		{http.StatusBadRequest, 40054005, "Content too long", false},
		{http.StatusBadRequest, 0, "Link length exceeded", false},
		{http.StatusUnauthorized, 0, "Too long", false},
		{0, 401, "Too long", false},
		{0, 11244, "Too long", false},
		{http.StatusBadRequest, 0, "Access token length exceeded", false},
		{0, 123, "Passive reply limit exceeded", false},
	} {
		t.Run(tc.message, func(t *testing.T) {
			err := &platforms.PlatformResponseError{Status: tc.status, Code: tc.code, BodySnippet: tc.message}
			if got := isLengthRejection(err); got != tc.want {
				t.Errorf("isLengthRejection(%+v) = %t, want %t", tc, got, tc.want)
			}
		})
	}
}

type qqTextRequest struct {
	Content  string
	Markdown *struct{ Content string }
	MsgType  int    `json:"msg_type"`
	MsgID    string `json:"msg_id"`
	MsgSeq   uint32 `json:"msg_seq"`
}

func acceptQQText(_ int) (int, string) { return http.StatusOK, `{"id":"sent"}` }

func sendMockQQText(t *testing.T, markdown bool, text string, respond func(attempt int) (int, string)) ([]qqTextRequest, error) {
	t.Helper()
	var mu sync.Mutex
	var requests []qqTextRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"test-token","expires_in":3600}`)
		case "/v2/groups/room/messages":
			var request qqTextRequest
			if !platformtest.JSON(t, r, &request) {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			mu.Lock()
			requests = append(requests, request)
			attempt := len(requests)
			mu.Unlock()
			if attempt > 10 {
				t.Error("too many send attempts")
				http.Error(w, "unexpected send", http.StatusInternalServerError)
				return
			}
			status, body := respond(attempt)
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		default:
			t.Errorf("unexpected QQ request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"appId":"app","clientSecret":"mock-secret","markdownSupport":%t}`, markdown), platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api, a.oauth, a.client = server.URL, server.URL+"/token", platformtest.Client(t, server)
	a.replies.Put("group:room\x00inbound", &reply{id: "inbound", receivedAt: time.Now()})
	err = a.SendTextWithContext(t.Context(), "group:room", text, map[string]string{"messageID": "inbound"})
	mu.Lock()
	defer mu.Unlock()
	return requests, err
}

func assertQQTextRequests(t *testing.T, requests []qqTextRequest, msgType int, want ...string) {
	t.Helper()
	if len(requests) != len(want) {
		t.Fatalf("got %d send attempts, want %d", len(requests), len(want))
	}
	for i, request := range requests {
		if request.MsgID != "inbound" || request.MsgSeq != uint32(i+1) || request.MsgType != msgType {
			t.Fatalf("attempt %d: msg_id = %q, msg_seq = %d, msg_type = %d", i+1, request.MsgID, request.MsgSeq, request.MsgType)
		}
		content := request.Content
		if msgType == 2 {
			if request.Markdown == nil || content != "" {
				t.Fatalf("attempt %d did not send native Markdown", i+1)
			}
			content = request.Markdown.Content
		} else if request.Markdown != nil {
			t.Fatalf("attempt %d did not send plain text", i+1)
		}
		if content != want[i] {
			t.Errorf("attempt %d content differs from expected (got %d runes, want %d)", i+1, utf8.RuneCountInString(content), utf8.RuneCountInString(want[i]))
		}
	}
}

func TestQQBotStructuredPassiveRefusalAndPermanentNoFallback(t *testing.T) {
	for _, tc := range []struct {
		code int
		want error
	}{
		{40034005, errReplyExpired},
		{304103, errReplyExpired},
		{40034024, errReplyExpired},
		{40034128, errReplyQuota},
	} {
		err := passiveRefusal(&platforms.PlatformResponseError{Status: http.StatusBadRequest, Code: tc.code, BodySnippet: "opaque error"})
		if !errors.Is(err, tc.want) {
			t.Errorf("passiveRefusal(code=%d) = %v, want %v", tc.code, err, tc.want)
		}
	}

	// Permanent permission refusal must not trigger a wasted plain-text fallback retry.
	requests, err := sendMockQQText(t, true, "# Heading\n\nBody", func(_ int) (int, string) {
		return http.StatusBadRequest, `{"code":40034102,"message":"proactive permission denied"}`
	})
	if err == nil {
		t.Fatal("expected permanent business error to fail")
	}
	if len(requests) != 1 {
		t.Fatalf("permanent refusal retried as plain text: %d requests", len(requests))
	}

	// Proactive v2 messages must preserve Markdown headings and stay free of passive msg_id/msg_seq.
	var proactive []qqTextRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"test-token","expires_in":3600}`)
		case "/v2/users/u1/messages":
			var req qqTextRequest
			if platformtest.JSON(t, r, &req) {
				proactive = append(proactive, req)
			}
			fmt.Fprint(w, `{"id":"sent"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	rt, err := NewRuntimeAdapter(`{"appId":"app","clientSecret":"mock-secret","markdownSupport":true}`, platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api, a.oauth, a.client = server.URL, server.URL+"/token", platformtest.Client(t, server)
	meta := map[string]string{platforms.ProactiveMetadataKey: "true"}
	if err := a.SendTextWithContext(t.Context(), "c2c:u1", "# 每日简报\n\n内容", meta); err != nil {
		t.Fatalf("first proactive send failed: %v", err)
	}
	if len(proactive) != 1 || proactive[0].MsgType != 2 || proactive[0].Markdown == nil || proactive[0].Markdown.Content != "# 每日简报\n\n内容" || proactive[0].MsgID != "" || proactive[0].MsgSeq != 0 {
		t.Fatalf("unexpected proactive requests: %+v", proactive)
	}
}
