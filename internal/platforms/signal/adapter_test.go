package signal

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestSSEReconnectEchoFilterAndRPC(t *testing.T) {
	type rpcCall struct {
		JSONRPC, ID, Method string
		Params              struct {
			Account, GroupID, Message string
			Recipient                 []string
		}
	}
	sends := make(chan rpcCall, 4)
	status := make(chan error, 8)
	stopped := make(chan struct{})
	var streams atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/check":
			w.WriteHeader(http.StatusNoContent)
		case "GET /api/v1/events":
			if r.Header.Get("Accept") != "text/event-stream" || r.URL.Query().Get("account") != "+15550101" {
				t.Error("unexpected signal-cli subscription")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			if streams.Add(1) == 1 {
				fmt.Fprint(w, "id: 17\n: disconnect to exercise retry\n\n")
				return
			}
			if r.Header.Get("Last-Event-ID") != "17" {
				t.Error("Signal reconnect lost the event cursor")
			}
			fmt.Fprint(w, `: keepalive

data: {"account":"+15550101","envelope":{"sourceNumber":"+15550101","dataMessage":{"timestamp":1,"message":"own"}}}

data: {"account":"+15550102","envelope":{"sourceNumber":"+15550103","dataMessage":{"timestamp":2,"message":"different account"}}}

event: receive
data: {"account":"+15550101","envelope":{"sourceNumber":"+15550103",
data: "dataMessage":{"timestamp":3,"message":"@+15550101 hello","groupInfo":{"groupId":"grp+/="}}}}

data: {"jsonrpc":"2.0","method":"receive","params":{"envelope":{"sourceUuid":"uuid-peer","dataMessage":{"timestamp":4,"message":"direct"}}}}

`)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(stopped)
		case "POST /api/v1/rpc":
			var call rpcCall
			if platformtest.JSON(t, r, &call) {
				sends <- call
			}
			fmt.Fprint(w, `{"jsonrpc":"2.0","result":{"timestamp":5}}`)
		default:
			t.Errorf("unexpected signal-cli request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{
		Dispatcher:       platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker()),
		ReportConnection: func(err error) { status <- err },
	}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"httpUrl":%q,"account":"+15550101"}`, server.URL), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	if first, disconnect, recovered := platformtest.Await(t, status), platformtest.Await(t, status), platformtest.Await(t, status); first != nil || disconnect == nil || recovered != nil {
		t.Fatalf("unexpected stream states: %v, %v, %v", first, disconnect, recovered)
	}
	replies := map[string]rpcCall{}
	for range 2 {
		got := platformtest.Await(t, sends)
		if got.JSONRPC != "2.0" || got.Method != "send" || got.ID == "" || got.Params.Account != "+15550101" {
			t.Fatalf("unexpected Signal RPC: %+v", got)
		}
		replies[got.Params.Message] = got
	}
	if group := replies["reply: hello"].Params; group.GroupID != "grp+/=" || len(group.Recipient) != 0 {
		t.Fatalf("wrong group destination: %+v", group)
	}
	if direct := replies["reply: direct"].Params; len(direct.Recipient) != 1 || direct.Recipient[0] != "uuid-peer" || direct.GroupID != "" {
		t.Fatalf("wrong individual destination: %+v", direct)
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(sends) != 0 {
		t.Fatal("unexpected Signal reply")
	}
}
