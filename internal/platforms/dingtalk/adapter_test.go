package dingtalk

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestStreamOpenPingCallbackAndSessionReply(t *testing.T) {
	type outbound struct {
		host, path, token string
		MsgType           string
		Markdown          struct{ Title, Text string }
	}
	replies := make(chan outbound, 8)
	acked, stopped := make(chan struct{}), make(chan struct{})
	var opens atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1.0/gateway/connections/open":
			opens.Add(1)
			var body struct {
				ClientID, ClientSecret string
				Subscriptions          []struct{ Type, Topic string }
			}
			if platformtest.JSON(t, r, &body) {
				if body.ClientID != "mock-client" || body.ClientSecret != "mock-secret" || len(body.Subscriptions) != 1 ||
					body.Subscriptions[0].Type != "CALLBACK" || body.Subscriptions[0].Topic != "/v1.0/im/bot/messages/get" {
					t.Errorf("invalid Stream subscriptions: %+v", body)
				}
			}
			fmt.Fprintf(w, `{"endpoint":%q,"ticket":"A+B/ ?"}`, "ws://"+r.Host+"/stream?existing=1")
		case "GET /stream":
			defer close(stopped)
			if q := r.URL.Query(); q.Get("ticket") != "A+B/ ?" || q.Get("existing") != "1" {
				t.Errorf("WebSocket query = %v", q)
			}
			conn := platformtest.Upgrade(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			expiry := time.Now().Add(time.Minute).UnixMilli()
			event := func(sender, id, text string) string {
				return fmt.Sprintf(`{"msgId":%q,"conversationId":"room","conversationType":"2","isInAtList":true,"senderId":%q,
					"chatbotUserId":"bot","msgtype":"text","text":{"content":%q},
					"sessionWebhook":"https://api.dingtalk.com/session/reply?token=temporary","sessionWebhookExpiredTime":%d}`, id, sender, text, expiry)
			}
			for _, f := range []frame{
				{"SYSTEM", map[string]string{"messageId": "ping", "topic": "ping"}, `{"opaque":"echo"}`},
				{"CALLBACK", map[string]string{"messageId": "bot-ack", "topic": messageTopic}, event("bot", "self", "ignore self")},
				{"CALLBACK", map[string]string{"messageId": "user-ack", "topic": messageTopic}, event("peer", "incoming", " hello ")},
			} {
				if err := conn.WriteJSON(f); err != nil {
					t.Errorf("write Stream frame: %v", err)
					return
				}
				var ack struct {
					Code          int
					Message, Data string
					Headers       map[string]string
				}
				if !platformtest.ReadSocketJSON(t, conn, &ack) {
					return
				}
				want := ""
				if f.Type == "SYSTEM" {
					want = f.Data
				}
				if ack.Code != 200 || ack.Message != "OK" || ack.Data != want || ack.Headers["messageId"] != f.Headers["messageId"] ||
					ack.Headers["contentType"] != "application/json" {
					t.Errorf("Stream ACK = %+v", ack)
				}
			}
			close(acked)
			platformtest.ExpectClosed(t, conn)
		case "POST /session/reply", "POST /robot/send":
			got := outbound{host: r.Host, path: r.URL.Path, token: r.URL.Query().Get("token")}
			if platformtest.JSON(t, r, &got) {
				replies <- got
			}
			fmt.Fprint(w, `{"errcode":0}`)
		default:
			t.Errorf("unexpected DingTalk request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewRuntimeAdapter(`{"clientId":"mock-client","clientSecret":"mock-secret","webhookUrl":"https://oapi.dingtalk.com/robot/send?token=static"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.openURL = server.URL + "/v1.0/gateway/connections/open"
	a.client = platformtest.Client(t, server, "api.dingtalk.com", "oapi.dingtalk.com")
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	platformtest.Await(t, acked)
	if got := platformtest.Await(t, replies); got.host != "api.dingtalk.com" || got.path != "/session/reply" || got.token != "temporary" ||
		got.MsgType != "markdown" || got.Markdown.Title != "SlimeBot" || got.Markdown.Text != "reply: hello" {
		t.Fatalf("session webhook reply: %+v", got)
	}
	meta := map[string]string{"webhook": "https://other.invalid/session", "expires": time.Now().Add(time.Hour).Format(time.RFC3339Nano)}
	if err := a.SendTextWithContext(t.Context(), "unknown-chat", "fallback", meta); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, replies); got.host != "oapi.dingtalk.com" || got.path != "/robot/send" || got.token != "static" || got.Markdown.Text != "fallback" {
		t.Fatalf("fallback to configured webhook: %+v", got)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if opens.Load() != 2 || len(replies) != 0 {
		t.Fatalf("Stream opens = %d, extra replies = %d", opens.Load(), len(replies))
	}
}

func TestWebhookHostValidationAndRedactedError(t *testing.T) {
	for _, tc := range []struct {
		url     string
		allowed bool
	}{
		{"https://api.dingtalk.com/session/reply", true},
		{"https://oapi.dingtalk.com/robot/send", true},
		{"http://api.dingtalk.com/robot/send", false},
		{"https://api.dingtalk.com.example.invalid/robot/send", false},
		{"https://127.0.0.1/robot/send", false},
		{"https://user@api.dingtalk.com/robot/send", false},
		{"https://api.dingtalk.com:8443/robot/send", false},
	} {
		if validWebhook(tc.url) != tc.allowed {
			t.Errorf("validWebhook(%q) did not match %t", tc.url, tc.allowed)
		}
	}
	_, err := NewRuntimeAdapter(`{"webhookUrl":"https://other.invalid/send?token=mock-sensitive"}`, platforms.AdapterDeps{})
	var public platforms.PublicConnectionError
	if !errors.As(err, &public) || strings.Contains(err.Error(), "mock-sensitive") {
		t.Fatalf("webhook URL returned unredacted or missing error: %v", err)
	}
}
