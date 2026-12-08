package feishu

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestProactiveFeishuThreadResolvesReplyMessage(t *testing.T) {
	calls := make(chan outboundCall, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/open-apis/im/v1/messages" {
			q := r.URL.Query()
			if q.Get("container_id_type") != "thread" || q.Get("container_id") != "omt_test" || r.Header.Get("Authorization") == "" {
				t.Errorf("unexpected thread lookup: %s", r.URL)
			}
			fmt.Fprint(w, `{"code":0,"data":{"items":[{"message_id":"om_parent","chat_id":"room"}]}}`)
			return
		}
		serveFeishuAPI(t, w, r, calls)
	}))
	t.Cleanup(server.Close)
	rt, err := NewRuntimeAdapter(`{"appId":"app","appSecret":"mock-secret"}`, platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api, a.client = server.URL, platformtest.Client(t, server)
	meta := map[string]string{"threadID": "omt_test"}
	if err := a.SendTextWithContext(t.Context(), "room", "report", meta); err != nil {
		t.Fatal(err)
	}
	if got := platformtest.Await(t, calls); got.path != "/open-apis/im/v1/messages/om_parent/reply" || !got.ReplyInThread || got.Content != `{"text":"report"}` {
		t.Fatalf("unexpected thread reply: %+v", got)
	}
	if err := a.SendTextWithContext(t.Context(), "other-room", "report", meta); err == nil || len(calls) != 0 {
		t.Fatalf("reply to unrelated chat: %v", err)
	}
}

func TestMarkdownCardAndTextFallback(t *testing.T) {
	for _, reject := range []bool{false, true} {
		name := "card success"
		if reject {
			name = "card rejection"
		}
		t.Run(name, func(t *testing.T) {
			calls := make(chan outboundCall, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal") {
					fmt.Fprint(w, `{"code":0,"tenant_access_token":"test-token","expire":3600}`)
					return
				}
				var call outboundCall
				if platformtest.JSON(t, r, &call) {
					call.path = r.URL.Path
					calls <- call
				}
				if reject && call.MsgType == "interactive" {
					fmt.Fprint(w, `{"code":230099}`)
					return
				}
				fmt.Fprint(w, `{"code":0}`)
			}))
			t.Cleanup(server.Close)
			rt, err := NewRuntimeAdapter(`{"appId":"app","appSecret":"mock-secret"}`, platforms.AdapterDeps{})
			if err != nil {
				t.Fatal(err)
			}
			a := rt.(*adapter)
			a.api, a.client = server.URL, platformtest.Client(t, server)
			const input = "**bold** [docs](https://example.com)"
			meta := map[string]string{"threadID": "om_parent"}
			if err := a.SendTextWithContext(t.Context(), "room", input, meta); err != nil {
				t.Fatal(err)
			}
			first := platformtest.Await(t, calls)
			var card struct {
				Schema string
				Body   struct{ Elements []map[string]string }
			}
			if err := json.Unmarshal([]byte(first.Content), &card); err != nil {
				t.Fatal(err)
			}
			if first.MsgType != "interactive" || !first.ReplyInThread || card.Schema != "2.0" || len(card.Body.Elements) != 1 ||
				card.Body.Elements[0]["tag"] != "markdown" || card.Body.Elements[0]["content"] != input {
				t.Fatalf("wrong card payload: %+v", first)
			}
			if reject {
				fallback := platformtest.Await(t, calls)
				if fallback.MsgType != "text" || !fallback.ReplyInThread || fallback.path != first.path ||
					fallback.Content != `{"text":"bold docs (https://example.com)"}` {
					t.Fatalf("wrong fallback: %+v", fallback)
				}
			}
			if len(calls) != 0 {
				t.Fatal("unexpected extra send")
			}
		})
	}
}

func TestPBBP2EventsAndCardCallbacks(t *testing.T) {
	broker := platforms.NewApprovalBroker()
	approve, reject, err := broker.RegisterForPlatform("feishu", "tool", "room", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	calls := make(chan outboundCall, 8)
	acked, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /callback/ws/endpoint":
			var req map[string]string
			if platformtest.JSON(t, r, &req) && (req["AppID"] != "app" || req["AppSecret"] != "mock-secret" || r.Header.Get("Locale") != "en") {
				t.Errorf("WebSocket endpoint request: %+v, locale %q", req, r.Header.Get("Locale"))
			}
			fmt.Fprintf(w, `{"code":0,"data":{"URL":%q,"ClientConfig":{"PingInterval":90}}}`, "ws://"+r.Host+"/subscribe?service_id=99")
		case "GET /subscribe":
			defer close(stopped)
			conn := platformtest.Upgrade(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			kind, raw, err := conn.ReadMessage()
			ping := []byte{0x08, 0, 0x10, 0, 0x18, 99, 0x20, 0, 0x2a, 12, 0x0a, 4, 't', 'y', 'p', 'e', 0x12, 4, 'p', 'i', 'n', 'g'}
			if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(raw, ping) {
				t.Errorf("pbbp2 ping = %x, kind = %d, error = %v", raw, kind, err)
				return
			}
			send := func(f frame) bool {
				if err := conn.WriteMessage(websocket.BinaryMessage, f.encode()); err != nil {
					t.Errorf("write pbbp2 frame: %v", err)
					return false
				}
				return true
			}
			receive := func() (frame, bool) {
				kind, raw, err := conn.ReadMessage()
				if err != nil || kind != websocket.BinaryMessage {
					t.Errorf("expected binary reply: kind %d, error %v", kind, err)
					return frame{}, false
				}
				got, err := decodeFrame(raw)
				if err != nil {
					t.Errorf("decode pbbp2 frame: %v", err)
				}
				return got, err == nil
			}
			if !send(frame{seq: 1, log: 8, service: 99, headers: []frameHeader{{"type", "ping"}}}) {
				return
			}
			pong, ok := receive()
			if !ok || pong.method != 0 || pong.header("type") != "pong" || pong.seq != 1 || pong.log != 8 || pong.service != 99 {
				t.Errorf("pbbp2 pong: %+v", pong)
				return
			}

			wantACK := func(seq uint64, kind string) bool {
				resp, ok := receive()
				if !ok {
					return false
				}
				if resp.seq != seq || resp.service != 99 || resp.method != 1 || resp.header("type") != kind ||
					resp.header("biz_rt") == "" || string(resp.payload) != `{"code":200}` {
					t.Errorf("pbbp2 acknowledgement: %+v %s", resp, resp.payload)
					return false
				}
				return true
			}
			self := frame{seq: 2, service: 99, method: 1, headers: []frameHeader{{"type", "event"}},
				payload: []byte(`{"header":{"event_type":"im.message.receive_v1"},"event":{
					"sender":{"sender_id":{"user_id":"self-user"},"sender_type":"user"},
					"message":{"message_id":"self","chat_id":"room","chat_type":"p2p","message_type":"text","content":"{\"text\":\"ignore self\"}"}}}`)}
			if !send(self) || !wantACK(2, "event") {
				return
			}
			event := []byte(`{"header":{"event_type":"im.message.receive_v1","event_id":"event"},"event":{
				"sender":{"sender_id":{"open_id":"peer"},"sender_type":"user"},
				"message":{"message_id":"incoming","chat_id":"room","thread_id":"thread","chat_type":"group","message_type":"text",
				"mentions":[{"key":"@_user_1","id":{"open_id":"self-open"}}],"content":"{\"text\":\"@_user_1 hello\"}"}}}`)
			base := frame{seq: 3, service: 99, method: 1, headers: []frameHeader{{"type", "event"}, {"message_id", "fragments"}, {"sum", "2"}}}
			for _, part := range []struct {
				index string
				data  []byte
			}{{"1", event[len(event)/2:]}, {"0", event[:len(event)/2]}} {
				f := base
				f.headers = append(f.headers, frameHeader{"seq", part.index})
				f.payload = part.data
				if !send(f) {
					return
				}
			}
			if !wantACK(3, "event") {
				return
			}
			card := frame{seq: 4, service: 99, method: 1, headers: []frameHeader{{"type", "card"}},
				payload: []byte(fmt.Sprintf(`{"header":{"event_type":"card.action.trigger","event_id":"button"},"event":{
				"operator":{"open_id":"peer"},"context":{"open_chat_id":"room"},"action":{"value":{"approval":%q}}}}`, approve))}
			if send(card) && wantACK(4, "card") {
				close(acked)
				platformtest.ExpectClosed(t, conn)
			}
		default:
			serveFeishuAPI(t, w, r, calls)
		}
	}))
	t.Cleanup(server.Close)

	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, broker)}
	rt, err := NewRuntimeAdapter(`{"appId":"app","appSecret":"mock-secret"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api = server.URL
	a.client = platformtest.Client(t, server)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	platformtest.Await(t, acked)
	if got := platformtest.Await(t, calls); got.path != "/open-apis/im/v1/messages/incoming/reply" || !got.ReplyInThread || got.MsgType != "text" || got.Content != `{"text":"reply: hello"}` {
		t.Fatalf("thread reply: %+v", got)
	}
	platformtest.WaitApproval(t, broker, "feishu", "tool", true)
	if err := a.SendApprovalWithContext(t.Context(), "room", "approval", approve, reject, nil); err != nil {
		t.Fatal(err)
	}
	got := platformtest.Await(t, calls)
	if got.path != "/open-apis/im/v1/messages" || got.query != "chat_id" || got.ReceiveID != "room" || got.MsgType != "interactive" {
		t.Fatalf("outgoing card: %+v", got)
	}
	var card struct {
		Elements []struct {
			Tag     string
			Actions []struct {
				Tag, Type string
				Value     struct{ Approval string }
			}
		}
	}
	if err := json.Unmarshal([]byte(got.Content), &card); err != nil || len(card.Elements) != 2 || card.Elements[1].Tag != "action" {
		t.Fatalf("card body = %q, error = %v", got.Content, err)
	}
	actions := card.Elements[1].Actions
	if len(actions) != 2 || actions[0].Tag != "button" || actions[0].Type != "primary" || actions[0].Value.Approval != approve ||
		actions[1].Type != "danger" || actions[1].Value.Approval != reject {
		t.Fatalf("approval actions: %+v", actions)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(calls) != 0 {
		t.Errorf("unexpected replies: %d", len(calls))
	}
}

func TestWebhookChallengeAndEncryptedEvent(t *testing.T) {
	const key = "mock-encrypt-key"
	calls := make(chan outboundCall, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveFeishuAPI(t, w, r, calls) }))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewRuntimeAdapter(`{"appId":"app","appSecret":"mock-secret","connectionMode":"webhook","encryptKey":"mock-encrypt-key","verificationToken":"verify"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.api = server.URL
	a.client = platformtest.Client(t, server)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)

	challenge := `{"type":"url_verification","token":"verify","challenge":"challenge-text"}`
	if rec := platformtest.Webhook(a, "POST", "/", challenge, nil); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"challenge":"challenge-text"}` {
		t.Fatalf("plain challenge returned %d %q", rec.Code, rec.Body)
	}
	if rec := platformtest.Webhook(a, "POST", "/", strings.Replace(challenge, "verify", "wrong", 1), nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid challenge token returned %d", rec.Code)
	}
	wrap := func(plain string) string {
		sum := sha256.Sum256([]byte(key))
		block, _ := aes.NewCipher(sum[:])
		iv := []byte("0123456789abcdef")
		data := []byte(plain)
		padding := aes.BlockSize - len(data)%aes.BlockSize
		data = append(data, bytes.Repeat([]byte{byte(padding)}, padding)...)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
		return fmt.Sprintf(`{"encrypt":%q}`, base64.StdEncoding.EncodeToString(append(iv, data...)))
	}
	signed := func(body string, now time.Time) map[string]string {
		timestamp := strconv.FormatInt(now.Unix(), 10)
		const nonce = "mock-nonce"
		hash := sha256.Sum256([]byte(timestamp + nonce + key + body))
		return map[string]string{"X-Lark-Request-Timestamp": timestamp, "X-Lark-Request-Nonce": nonce, "X-Lark-Signature": hex.EncodeToString(hash[:])}
	}
	encrypted := wrap(challenge)
	if rec := platformtest.Webhook(a, "POST", "/", encrypted, signed(encrypted, time.Now())); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != `{"challenge":"challenge-text"}` {
		t.Fatalf("encrypted challenge returned %d %q", rec.Code, rec.Body)
	}
	event := wrap(`{"header":{"app_id":"app","token":"verify","event_type":"im.message.receive_v1","event_id":"event"},"event":{
		"sender":{"sender_id":{"open_id":"peer"},"sender_type":"user"},
		"message":{"message_id":"msg","chat_id":"peer-room","chat_type":"p2p","message_type":"text","content":"{\"text\":\"private\"}"}}}`)
	if rec := platformtest.Webhook(a, "POST", "/", event, signed(event+" ", time.Now())); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered signature returned %d", rec.Code)
	}
	if rec := platformtest.Webhook(a, "POST", "/", event, signed(event, time.Now().Add(-10*time.Minute))); rec.Code != http.StatusUnauthorized {
		t.Fatalf("stale signature returned %d", rec.Code)
	}
	if rec := platformtest.Webhook(a, "POST", "/", event, signed(event, time.Now())); rec.Code != http.StatusOK {
		t.Fatalf("encrypted event returned %d %q", rec.Code, rec.Body)
	}
	if got := platformtest.Await(t, calls); got.path != "/open-apis/im/v1/messages" || got.ReceiveID != "peer-room" ||
		got.MsgType != "text" || got.Content != `{"text":"reply: private"}` {
		t.Fatalf("encrypted event reply: %+v", got)
	}
}

type outboundCall struct {
	path, query   string
	MsgType       string `json:"msg_type"`
	Content       string
	ReceiveID     string `json:"receive_id"`
	ReplyInThread bool   `json:"reply_in_thread"`
}

func serveFeishuAPI(t *testing.T, w http.ResponseWriter, r *http.Request, calls chan<- outboundCall) {
	t.Helper()
	if r.URL.Path != "/open-apis/auth/v3/tenant_access_token/internal" && r.Header.Get("Authorization") != "Bearer tenant-token" {
		t.Errorf("wrong Feishu authorization for %s", r.URL.Path)
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /open-apis/auth/v3/tenant_access_token/internal":
		var req map[string]string
		if platformtest.JSON(t, r, &req) && (req["app_id"] != "app" || req["app_secret"] != "mock-secret") {
			t.Errorf("tenant token request: %v", req)
		}
		fmt.Fprint(w, `{"code":0,"tenant_access_token":"tenant-token","expire":3600}`)
	case "GET /open-apis/bot/v3/info":
		fmt.Fprint(w, `{"code":0,"bot":{"open_id":"self-open","user_id":"self-user"}}`)
	case "POST /open-apis/im/v1/messages", "POST /open-apis/im/v1/messages/incoming/reply", "POST /open-apis/im/v1/messages/om_parent/reply":
		msg := outboundCall{path: r.URL.Path, query: r.URL.Query().Get("receive_id_type")}
		if platformtest.JSON(t, r, &msg) {
			calls <- msg
		}
		fmt.Fprint(w, `{"code":0}`)
	default:
		t.Errorf("unexpected Feishu request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}
