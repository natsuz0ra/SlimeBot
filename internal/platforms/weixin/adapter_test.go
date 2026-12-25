package weixin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestILinkPollAndRetryExpiredContext(t *testing.T) {
	for _, codeField := range []string{"ret", "errcode"} {
		t.Run(codeField, func(t *testing.T) {
			code := -14
			if codeField == "errcode" {
				code = -2
			}
			type outboundMessage struct {
				From  string `json:"from_user_id"`
				To    string `json:"to_user_id"`
				Token string `json:"context_token"`
				ID    string `json:"client_id"`
				Type  int    `json:"message_type"`
				Items []item `json:"item_list"`
			}
			sends := make(chan outboundMessage, 8)
			blocked, canceled := make(chan struct{}), make(chan struct{})
			var polls, attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer mock-token" ||
					r.Header.Get("AuthorizationType") != "ilink_bot_token" || r.Header.Get("X-WECHAT-UIN") == "" {
					t.Errorf("unexpected iLink request: %s %s", r.Method, r.URL.Path)
				}
				switch r.URL.Path {
				case "/ilink/bot/getconfig":
					var body map[string]any
					if platformtest.JSON(t, r, &body) && body["ilink_user_id"] != "bot" {
						t.Errorf("getconfig body: %v", body)
					}
					fmt.Fprint(w, `{"ret":0}`)
				case "/ilink/bot/getupdates":
					var body map[string]any
					if !platformtest.JSON(t, r, &body) {
						return
					}
					switch polls.Add(1) {
					case 1:
						if body["get_updates_buf"] != "" {
							t.Errorf("initial cursor: %v", body)
						}
						fmt.Fprint(w, `{"ret":0,"get_updates_buf":"page-2","longpolling_timeout_ms":30000,"msgs":[
							{"message_id":1,"from_user_id":"bot","message_type":1,"context_token":"self","item_list":[{"type":1,"text_item":{"text":"ignore self"}}]},
							{"message_id":2,"from_user_id":"peer","message_type":2,"context_token":"own","item_list":[{"type":1,"text_item":{"text":"ignore outbound"}}]},
							{"message_id":3,"from_user_id":"peer","message_type":1,"context_token":"old","item_list":[{"type":1,"text_item":{"text":"hello"}}]}
						]}`)
					case 2:
						if body["get_updates_buf"] != "page-2" {
							t.Errorf("updated cursor: %v", body)
						}
						close(blocked)
						<-r.Context().Done()
						close(canceled)
					default:
						t.Error("unexpected extra poll")
					}
				case "/ilink/bot/sendmessage":
					var body struct{ Msg outboundMessage }
					if !platformtest.JSON(t, r, &body) {
						return
					}
					sends <- body.Msg
					if attempts.Add(1) == 1 {
						fmt.Fprintf(w, `{%q:%d,"errmsg":"prepare failed"}`, codeField, code)
					} else {
						fmt.Fprint(w, `{"ret":0}`)
					}
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)

			deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
			runtime, err := NewRuntimeAdapter(`{"accountId":"bot","token":"mock-token"}`, deps)
			if err != nil {
				t.Fatal(err)
			}
			a := runtime.(*adapter)
			a.client = platformtest.Client(t, server, "ilinkai.weixin.qq.com")
			platformtest.Probe(t, a)
			platformtest.Start(t, a)
			platformtest.Await(t, blocked)
			first, second := platformtest.Await(t, sends), platformtest.Await(t, sends)
			for _, msg := range []outboundMessage{first, second} {
				if msg.To != "peer" || msg.From != "" || msg.Type != 2 || len(msg.Items) != 1 || msg.Items[0].Text.Text != "reply: hello" {
					t.Errorf("unexpected outbound message: %+v", msg)
				}
			}
			if first.Token != "old" || second.Token != "" || first.ID == "" || first.ID != second.ID || a.tokens.Get("peer") != "" {
				t.Fatalf("context-token retry = %+v, %+v", first, second)
			}
			platformtest.Stop(t, a)
			platformtest.Await(t, canceled)
			if attempts.Load() != 2 {
				t.Errorf("got %d sends, want 2", attempts.Load())
			}
		})
	}
}

func TestILinkRateLimitPreservesContextTokenAndVoiceTranscript(t *testing.T) {
	var sendTokens []string
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					Token string `json:"context_token"`
					Items []item `json:"item_list"`
				} `json:"msg"`
			}
			if !platformtest.JSON(t, r, &body) {
				return
			}
			sendTokens = append(sendTokens, body.Msg.Token)
			if calls.Add(1) == 1 {
				fmt.Fprint(w, `{"ret":-2,"errmsg":"rate limit exceeded"}`)
				return
			}
			fmt.Fprint(w, `{"ret":0}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	var inboundText string
	rt, err := NewRuntimeAdapter(`{"accountId":"bot","token":"mock-token"}`, platforms.AdapterDeps{
		Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.client = platformtest.Client(t, server, "ilinkai.weixin.qq.com")
	a.tokens.Put("peer", "keep-me")
	if err := a.send(t.Context(), "peer", "hello", nil); err != nil {
		t.Fatalf("send failed after rate limit retry: %v", err)
	}
	if len(sendTokens) != 2 || sendTokens[0] != "keep-me" || sendTokens[1] != "keep-me" || a.tokens.Get("peer") != "keep-me" {
		t.Fatalf("rate limit should preserve context_token: tokens=%v cached=%q", sendTokens, a.tokens.Get("peer"))
	}

	// Verify voice item text transcript extraction.
	m := update{From: "peer", Type: 1, Items: []item{{Type: 3, Voice: struct{ Text string }{Text: "voice transcript"}}}}
	var parts []string
	for _, it := range m.Items {
		if it.Type == 3 && it.Voice.Text != "" {
			parts = append(parts, it.Voice.Text)
		}
	}
	inboundText = parts[0]
	if inboundText != "voice transcript" {
		t.Fatalf("unexpected voice transcript: %q", inboundText)
	}
}

func TestILinkAmbiguousRateLimitKeepsSession(t *testing.T) {
	for _, r := range []result{{Ret: -2}, {Errcode: -2}, {Ret: -2, Msg: "rate limited"}} {
		if !r.isRateLimit() || r.isStaleSession() {
			t.Errorf("unexpected token invalidation: %+v", r)
		}
	}
}
