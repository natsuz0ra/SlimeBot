package yuanbao

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/pbwire"
	"slimebot/internal/platforms/platformtest"
)

func TestConnMsgWireFixture(t *testing.T) {
	wire, err := hex.DecodeString("0a11080312017818072201612a016d3001500912026f6b")
	if err != nil {
		t.Fatal(err)
	}
	msg := connMessage{kind: pushAck, seq: 7, status: 9, command: "x", id: "a", module: "m", needAck: true, body: []byte("ok")}
	if got := msg.encode(); !bytes.Equal(got, wire) {
		t.Fatalf("encoded ConnMsg = %x, want %x", got, wire)
	}
	if got, err := decodeConn(wire); err != nil || !reflect.DeepEqual(got, msg) {
		t.Fatalf("decoded ConnMsg = %+v, error = %v", got, err)
	}
	if _, err := decodeConn(wire[:len(wire)-1]); err == nil {
		t.Fatal("truncated protobuf decoded successfully")
	}
}

func TestSignTokenAndWebSocketReplies(t *testing.T) {
	directReplied, pending, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var signs atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v5/robotLogic/sign-token":
			signs.Add(1)
			var req map[string]string
			if !platformtest.JSON(t, r, &req) {
				return
			}
			mac := hmac.New(sha256.New, []byte("mock-secret"))
			fmt.Fprint(mac, req["nonce"]+req["timestamp"]+"app"+"mock-secret")
			ts, err := time.Parse(time.RFC3339, req["timestamp"])
			_, offset := ts.Zone()
			if req["app_key"] != "app" || len(req["nonce"]) != 32 || req["signature"] != hex.EncodeToString(mac.Sum(nil)) ||
				err != nil || time.Since(ts).Abs() > time.Minute || offset != 8*3600 || r.Header.Get("X-Route-Env") != "mock-env" ||
				r.Header.Get("X-Instance-Id") != "17" || r.Header.Get("X-Bot-Version") == "" {
				t.Errorf("invalid sign-token payload: %+v", req)
			}
			fmt.Fprint(w, `{"code":0,"data":{"token":"signed-token","bot_id":"bot","source":"bot","route_env":"other"}}`)
		case "GET /ws":
			defer close(stopped)
			conn := platformtest.Upgrade(t, w, r)
			if conn == nil {
				return
			}
			defer conn.Close()
			read := func() (connMessage, bool) {
				kind, raw, err := conn.ReadMessage()
				if err != nil || kind != websocket.BinaryMessage {
					t.Errorf("expected binary Gateway message, kind %d, error %v", kind, err)
					return connMessage{}, false
				}
				m, err := decodeConn(raw)
				if err != nil {
					t.Errorf("decode Gateway message: %v", err)
				}
				return m, err == nil
			}
			write := func(m connMessage) bool {
				if err := conn.WriteMessage(websocket.BinaryMessage, m.encode()); err != nil {
					t.Errorf("write Gateway message: %v", err)
					return false
				}
				return true
			}
			bind, ok := read()
			if !ok {
				return
			}
			body := protobufStrings(t, bind.body)
			auth := protobufStrings(t, []byte(body[2]))
			if bind.kind != request || bind.command != "auth-bind" || bind.module != "conn_access" || bind.id == "" || bind.seq != 0 ||
				body[1] != "ybBot" || body[5] != "mock-env" || auth[1] != "bot" || auth[2] != "bot" || auth[3] != "signed-token" {
				t.Errorf("unexpected auth bind: %+v, fields: %v, credentials: %v", bind, body, auth)
			}
			if !write(connMessage{kind: response, command: "auth-bind", id: bind.id, module: connModule, body: pbwire.AppendString(nil, 3, "connection")}) {
				return
			}
			pushText := func(id, from, text string) bool {
				payload := pbwire.AppendString(nil, 2, from)
				payload = pbwire.AppendString(payload, 12, id+"-msg")
				payload = pbwire.AppendMessage(payload, 13, textElement(text))
				payload = pbwire.AppendString(payload, 19, "private-room")
				return write(connMessage{kind: push, command: "inbound", id: id, module: bizModule, needAck: true, body: payload})
			}
			for _, incoming := range []struct{ id, sender, text string }{
				{"self", "bot", "ignore self"}, {"direct", "peer", "hello"},
			} {
				if !pushText(incoming.id, incoming.sender, incoming.text) {
					return
				}
				ack, ok := read()
				if !ok || ack.kind != pushAck || ack.id != incoming.id || ack.command != "inbound" || ack.module != bizModule {
					t.Errorf("push ACK: %+v", ack)
					return
				}
			}
			expectSend := func(command, chat string, textField int, text, context string) (connMessage, bool) {
				m, ok := read()
				if !ok {
					return m, false
				}
				data := protobufStrings(t, m.body)
				elem, err := decodeElement([]byte(data[textField]))
				if m.kind != request || m.command != command || m.module != "yuanbao_openclaw_proxy" || m.id == "" || data[1] != m.id ||
					data[2] != chat || data[3] != "bot" || elem.kind != "TIMTextElem" || elem.text != text || err != nil || data[textField+1] != context {
					t.Errorf("send %s: %+v, data = %#v, element = %+v, error = %v", command, m, data, elem, err)
				}
				return m, true
			}
			reply, ok := expectSend("send_c2c_message", "peer", 5, "reply: hello", "private-room")
			if !ok || !write(connMessage{kind: response, command: reply.command, id: reply.id, module: reply.module}) {
				return
			}
			close(directReplied)
			group, ok := expectSend("send_group_message", "group", 6, "group reply", "message-id")
			if !ok || !write(connMessage{kind: response, command: group.command, id: group.id, module: group.module}) {
				return
			}
			if _, ok := expectSend("send_c2c_message", "peer", 5, "pending", ""); ok {
				close(pending)
				platformtest.ExpectClosed(t, conn)
			}
		default:
			t.Errorf("unexpected Yuanbao request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, nil)}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"appId":"app","appSecret":"mock-secret","routeEnv":"mock-env","apiDomain":%q,"wsUrl":%q}`,
		server.URL, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws"), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.client = platformtest.Client(t, server)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	platformtest.Await(t, directReplied)
	if err := a.SendTextWithContext(t.Context(), "group:group", "group reply", map[string]string{"reference": "message-id"}); err != nil {
		t.Fatal(err)
	}
	inflight := make(chan error, 1)
	go func() { inflight <- a.SendTextWithContext(t.Context(), "direct:peer", "pending", nil) }()
	platformtest.Await(t, pending)
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if err := platformtest.Await(t, inflight); err == nil {
		t.Error("unacknowledged send should fail on Stop")
	}
	if signs.Load() != 2 {
		t.Errorf("sign-token count = %d, want 2", signs.Load())
	}
}

func protobufStrings(t *testing.T, data []byte) map[int]string {
	t.Helper()
	out := make(map[int]string)
	err := fields(data, func(f pbwire.Field) error {
		if f.Type == pbwire.Bytes {
			out[f.Number] = f.String()
		}
		return nil
	})
	if err != nil {
		t.Errorf("decode protobuf fields: %v", err)
	}
	return out
}
