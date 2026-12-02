package simplex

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

func TestDefaultWebSocketURL(t *testing.T) {
	if err := platforms.ValidateAuthConfig("simplex", `{}`); err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntimeAdapter(`{}`, platforms.AdapterDeps{})
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.(*adapter).cfg.WSURL; got != "ws://127.0.0.1:5225" {
		t.Fatalf("unexpected default WebSocket URL: %q", got)
	}
}

func TestWebSocketQueriesAutoAcceptAndRouting(t *testing.T) {
	const direct = `{"chatInfo":{"type":"direct","contact":{"contactId":7,"profile":{"displayName":"Peer"}}},"chatItem":{"chatDir":{"type":"directRcv"},"meta":{"itemId":101},"content":{"type":"rcvMsgContent","msgContent":{"type":"text","text":"hello"}}}}`
	const group = `{"chatInfo":{"type":"group","groupInfo":{"groupId":5}},"chatItem":{"chatDir":{"type":"groupRcv","groupMember":{"groupMemberId":9,"memberId":"a1"}},"meta":{"itemId":102},"content":{"type":"rcvMsgContent","msgContent":{"type":"text","text":"group hello"}}}}`
	echo := strings.ReplaceAll(direct, "directRcv", "directSnd")
	echo = strings.ReplaceAll(echo, "hello", "own")
	calls := make(chan command, 8)
	stopped := make(chan struct{})
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn := platformtest.Upgrade(t, w, r)
		if conn == nil {
			return
		}
		defer conn.Close()
		n := connections.Add(1)
		var query command
		if !platformtest.ReadSocketJSON(t, conn, &query) {
			return
		}
		if !strings.HasPrefix(query.CorrID, correlationPrefix) || query.Cmd != "/u" {
			t.Errorf("unexpected SimpleX probe: %+v", query)
		}
		if !platformtest.WriteSocketJSON(t, conn, fmt.Sprintf(`{"corrId":%q,"resp":{"type":"activeUser","user":{"userId":1}}}`, query.CorrID)) {
			return
		}
		if n == 1 {
			platformtest.ExpectClosed(t, conn)
			return
		}
		defer close(stopped)
		for _, event := range []string{
			`{"resp":{"type":"receivedContactRequest","contactRequest":{"contactRequestId":42}}}`,
			`{"corrId":"slimebot-echo","resp":{"type":"newChatItems","chatItems":[` + strings.ReplaceAll(direct, "hello", "correlated echo") + `]}}`,
			`{"resp":{"type":"newChatItems","chatItems":[` + echo + "," + direct + "," + direct + "," + group + `]}}`,
		} {
			if !platformtest.WriteSocketJSON(t, conn, event) {
				return
			}
		}
		for range 3 {
			var cmd command
			if !platformtest.ReadSocketJSON(t, conn, &cmd) {
				return
			}
			calls <- cmd
		}
		platformtest.ExpectClosed(t, conn)
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"wsUrl":%q,"freeResponseChats":"group:5"}`, "ws"+strings.TrimPrefix(server.URL, "http")), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	got := map[string]bool{}
	for range 3 {
		call := platformtest.Await(t, calls)
		if !strings.HasPrefix(call.CorrID, correlationPrefix) {
			t.Fatalf("unexpected correlation ID: %q", call.CorrID)
		}
		got[call.Cmd] = true
	}
	for _, expected := range []string{"/_accept 42", "/_send @7 text reply: hello", "/_send #5 text reply: group hello"} {
		if !got[expected] {
			t.Fatalf("missing %q in %v", expected, got)
		}
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
}
