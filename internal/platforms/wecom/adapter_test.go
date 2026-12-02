package wecom

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestBotSubscriptionHeartbeatAndReply(t *testing.T) {
	var connections atomic.Int32
	probeClosed, exchanged, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	stopping := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := connections.Add(1)
		if attempt > 2 {
			t.Error("unexpected WeCom reconnection")
			http.Error(w, "unexpected connection", http.StatusBadRequest)
			return
		}
		conn := platformtest.Upgrade(t, w, r)
		if conn == nil {
			return
		}
		defer conn.Close()
		var subscription packet
		if !platformtest.ReadSocketJSON(t, conn, &subscription) {
			return
		}
		var body map[string]string
		if err := json.Unmarshal(subscription.Body, &body); err != nil || subscription.Cmd != "aibot_subscribe" ||
			subscription.Headers.ReqID == "" || body["bot_id"] != "bot" || body["secret"] != "mock-secret" || body["device_id"] == "" {
			t.Errorf("subscription = %+v (%s), error = %v", subscription, subscription.Body, err)
		}
		if !platformtest.WriteSocketJSON(t, conn, fmt.Sprintf(`{"headers":{"req_id":%q},"errcode":0}`, subscription.Headers.ReqID)) {
			return
		}
		if attempt == 1 {
			platformtest.ExpectClosed(t, conn)
			close(probeClosed)
			return
		}
		defer close(stopped)
		for _, event := range []string{
			`{"cmd":"aibot_msg_callback","headers":{"req_id":"self"},"body":{"msgid":"self","msgtype":"text","chatid":"room","chattype":"group","from":{"userid":"bot"},"text":{"content":"ignore self"}}}`,
			`{"cmd":"aibot_msg_callback","headers":{"req_id":"request"},"body":{"msgid":"message","msgtype":"text","chatid":"room","chattype":"group","from":{"userid":"peer"},"text":{"content":" hello "}}}`,
		} {
			if !platformtest.WriteSocketJSON(t, conn, event) {
				return
			}
		}
		heartbeat, replied, signaled := false, false, false
		for {
			var p packet
			if err := conn.ReadJSON(&p); err != nil {
				select {
				case <-stopping:
					// Closing the adapter with an unread ACK can reset TCP instead of sending EOF.
					const wsaConnectionReset = syscall.Errno(10054)
					reset := errors.Is(err, syscall.ECONNRESET) || runtime.GOOS == "windows" && errors.Is(err, wsaConnectionReset)
					if !reset && !websocket.IsCloseError(err, websocket.CloseAbnormalClosure, websocket.CloseNormalClosure) {
						t.Errorf("read during Stop: %v", err)
					}
				default:
					t.Errorf("read before Stop: %v", err)
				}
				return
			}
			switch p.Cmd {
			case "ping":
				if p.Headers.ReqID == "" || string(p.Body) != "{}" {
					t.Errorf("invalid heartbeat: %+v %s", p, p.Body)
				}
				heartbeat = true
			case "aibot_respond_msg":
				var response struct {
					MsgType  string
					Markdown struct{ Content string }
				}
				if err := json.Unmarshal(p.Body, &response); err != nil || replied || p.Headers.ReqID != "request" ||
					response.MsgType != "markdown" || response.Markdown.Content != "reply: hello" {
					t.Errorf("invalid reply: %+v %s, error = %v", p, p.Body, err)
				}
				replied = true
			default:
				t.Errorf("unexpected WeCom command %q", p.Cmd)
			}
			if !platformtest.WriteSocketJSON(t, conn, fmt.Sprintf(`{"headers":{"req_id":%q},"errcode":0}`, p.Headers.ReqID)) {
				return
			}
			if heartbeat && replied && !signaled {
				signaled = true
				close(exchanged)
			}
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"botId":"bot","secret":"mock-secret","websocketUrl":%q}`, "ws"+strings.TrimPrefix(server.URL, "http")), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*botAdapter)
	a.heartbeatInterval = 25 * time.Millisecond
	platformtest.Probe(t, a)
	platformtest.Await(t, probeClosed)
	platformtest.Start(t, a)
	platformtest.Await(t, exchanged)
	close(stopping)
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
}

func TestAppEncryptedCallbackAndUTF8Replies(t *testing.T) {
	key := base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	type outbound struct {
		ToUser, MsgType string
		AgentID         int
		Text            struct{ Content string }
	}
	messages := make(chan outbound, 8)
	var tokenRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /cgi-bin/gettoken":
			tokenRequests.Add(1)
			if r.URL.Query().Get("corpid") != "corp" || r.URL.Query().Get("corpsecret") != "mock-secret" {
				t.Error("gettoken credentials did not match")
			}
			fmt.Fprint(w, `{"errcode":0,"access_token":"mock-token","expires_in":7200}`)
		case "POST /cgi-bin/message/send":
			if r.URL.Query().Get("access_token") != "mock-token" {
				t.Error("missing app access token")
			}
			var msg outbound
			if platformtest.JSON(t, r, &msg) {
				messages <- msg
			}
			fmt.Fprint(w, `{"errcode":0}`)
		default:
			t.Errorf("unexpected WeCom request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewCallbackRuntimeAdapter(fmt.Sprintf(`{"corpId":"corp","corpSecret":"mock-secret","agentId":"100001","token":"verify","encodingAesKey":%q}`, key), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*callbackAdapter)
	a.client = platformtest.Client(t, server, "qyapi.weixin.qq.com")
	platformtest.Probe(t, a)
	platformtest.Start(t, a)

	timestamp, nonce := strconv.FormatInt(time.Now().Unix(), 10), "mock-nonce"
	crypt, err := NewWXBizMsgCrypt("verify", key, "corp")
	if err != nil {
		t.Fatal(err)
	}
	encrypt := func(plain string) (string, url.Values) {
		t.Helper()
		encrypted, signature, err := crypt.Encrypt([]byte(plain), timestamp, nonce)
		if err != nil {
			t.Fatal(err)
		}
		return encrypted, url.Values{"timestamp": {timestamp}, "nonce": {nonce}, "msg_signature": {signature}}
	}
	encrypted, qs := encrypt("hello challenge")
	if plain, err := crypt.Decrypt(qs.Get("msg_signature"), timestamp, nonce, encrypted); err != nil || string(plain) != "hello challenge" {
		t.Fatalf("decrypt = %q, error = %v", plain, err)
	}
	other, err := NewWXBizMsgCrypt("verify", key, "other-corp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Decrypt(qs.Get("msg_signature"), timestamp, nonce, encrypted); err == nil {
		t.Fatal("decoded ciphertext for a different corporation")
	}
	qs.Set("echostr", encrypted)
	if response := platformtest.Webhook(a, "GET", "/?"+qs.Encode(), "", nil); response.Code != http.StatusOK || response.Body.String() != "hello challenge" {
		t.Fatalf("GET echostr returned %d %q", response.Code, response.Body)
	}
	qs.Set("nonce", "tampered")
	if response := platformtest.Webhook(a, "GET", "/?"+qs.Encode(), "", nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("tampered echostr returned %d", response.Code)
	}
	post := func(agent string) *httptest.ResponseRecorder {
		t.Helper()
		body := `<xml><ToUserName>corp</ToUserName><FromUserName>peer</FromUserName><MsgType>text</MsgType><Content><![CDATA[hello]]></Content><MsgId>42</MsgId><AgentID>` + agent + `</AgentID></xml>`
		ciphertext, params := encrypt(body)
		return platformtest.Webhook(a, "POST", "/?"+params.Encode(), "<xml><Encrypt>"+ciphertext+"</Encrypt></xml>", nil)
	}
	if response := post("999999"); response.Code != http.StatusOK || response.Body.String() != "success" {
		t.Fatalf("POST for different agent returned %d %q", response.Code, response.Body)
	}
	if response := post("100001"); response.Code != http.StatusOK || response.Body.String() != "success" {
		t.Fatalf("POST returned %d %q", response.Code, response.Body)
	}
	msg := platformtest.Await(t, messages)
	if msg.ToUser != "peer" || msg.AgentID != 100001 || msg.MsgType != "text" || msg.Text.Content != "reply: hello" {
		t.Fatalf("app callback reply: %+v", msg)
	}
	content := strings.Repeat("界", 684) + "🎉"
	if err := a.SendTextWithContext(t.Context(), "peer", content, nil); err != nil {
		t.Fatal(err)
	}
	first, last := platformtest.Await(t, messages), platformtest.Await(t, messages)
	if len(first.Text.Content) != 2046 || len(last.Text.Content) > 2048 || !utf8.ValidString(first.Text.Content) ||
		!utf8.ValidString(last.Text.Content) || first.Text.Content+last.Text.Content != content {
		t.Fatalf("invalid UTF-8 split: lengths %d, %d", len(first.Text.Content), len(last.Text.Content))
	}
	platformtest.Stop(t, a)
	if tokenRequests.Load() != 1 || len(messages) != 0 {
		t.Fatalf("token requests = %d, extra messages = %d", tokenRequests.Load(), len(messages))
	}
}
