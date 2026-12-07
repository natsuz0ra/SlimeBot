package ws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"slimebot/internal/domain"
	"slimebot/internal/repositories"
	"slimebot/internal/server/controller"
	chatsvc "slimebot/internal/services/chat"
	llmsvc "slimebot/internal/services/llm"
	sessionsvc "slimebot/internal/services/session"
)

type sessionSyncProvider struct {
	continueTurn <-chan struct{}
	requireTool  bool
}

func (p sessionSyncProvider) StreamChatWithTools(ctx context.Context, _ llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, tools []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	text := &llmsvc.StreamResult{Type: llmsvc.StreamResultText}
	if len(tools) == 0 {
		return text, nil
	}
	if p.requireTool {
		if messages[len(messages)-1].Role != "tool" {
			calls := []llmsvc.ToolCallInfo{{ID: "shared-approval", Name: "exec__run", Arguments: `{"command":"echo approval test","description":"approval test"}`}}
			return &llmsvc.StreamResult{
				Type: llmsvc.StreamResultToolCalls, ToolCalls: calls,
				AssistantMessage: llmsvc.ChatMessage{Role: "assistant", ToolCalls: calls},
			}, nil
		}
		return text, cb.OnChunk("after tool")
	}
	if err := cb.OnChunk("first"); err != nil {
		return nil, err
	}
	select {
	case <-p.continueTurn:
		return text, cb.OnChunk("second")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func newSessionSyncTestServer(t *testing.T, provider llmsvc.Provider) (*httptest.Server, string, string) {
	t.Helper()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "ws_"+strings.ReplaceAll(t.Name(), "/", "_")))
	t.Cleanup(func() { _ = repo.Close() })
	session, err := repo.CreateSession(t.Context(), "Shared session")
	if err != nil {
		t.Fatal(err)
	}
	model, err := repo.CreateLLMConfig(t.Context(), domain.LLMConfig{
		Name: "fake", Provider: llmsvc.ProviderOpenAI, BaseURL: "http://fake.invalid", APIKey: "fake", Model: "fake",
	})
	if err != nil {
		t.Fatal(err)
	}
	service := chatsvc.NewChatService(repo, repo, llmsvc.NewFactory(provider), nil, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		service.CloseBackground(ctx)
	})
	sockets := NewController(service, nil)
	api := controller.NewHTTPController(sessionsvc.NewSessionService(repo), nil, nil, nil, nil, nil, nil, nil, nil)
	api.SetFileCheckpointService(service)
	api.SetSessionSyncPublisher(service.PublishSessionSync)
	router := chi.NewRouter()
	router.Get("/ws/chat", sockets.Chat)
	router.Post("/sessions/{id}/messages/{messageId}/rollback", func(w http.ResponseWriter, r *http.Request) {
		api.RollbackSessionMessage(controller.NewChiContext(w, r))
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server, session.ID, model.ID
}

type syncClient struct {
	t    *testing.T
	conn *websocket.Conn
}

func connectSyncClient(t *testing.T, server *httptest.Server, sessionID string) syncClient {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws/chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	client := syncClient{t: t, conn: conn}
	if sessionID != "" {
		client.send(map[string]any{"type": "watch_session", "sessionId": sessionID})
		client.readThrough("background_tasks")
	}
	return client
}

func (c syncClient) send(payload map[string]any) {
	c.t.Helper()
	if err := c.conn.WriteJSON(payload); err != nil {
		c.t.Fatal(err)
	}
}

func (c syncClient) readThrough(lastType string) []map[string]any {
	c.t.Helper()
	var events []map[string]any
	for {
		var event map[string]any
		if err := c.conn.ReadJSON(&event); err != nil {
			c.t.Fatalf("waiting for %s: %v (received %v)", lastType, err, events)
		}
		kind := event["type"]
		if kind == "error" && lastType != "error" {
			c.t.Fatal(event)
		}
		switch kind {
		case "user_message", "start", "chunk", "done", "error", "stopping", "tool_call_start", "tool_call_result", "session_sync":
			events = append(events, event)
		}
		if kind == lastType {
			return events
		}
	}
}

func requireEventTypes(t *testing.T, events []map[string]any, want ...string) {
	t.Helper()
	var got []string
	for _, event := range events {
		got = append(got, event["type"].(string))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestSessionWatchersShareLiveTurnAndReplay(t *testing.T) {
	for _, late := range []bool{false, true} {
		name := "live"
		if late {
			name = "late watch"
		}
		t.Run(name, func(t *testing.T) {
			continueTurn := make(chan struct{})
			server, sessionID, modelID := newSessionSyncTestServer(t, sessionSyncProvider{continueTurn: continueTurn})
			a := connectSyncClient(t, server, "")
			var b syncClient
			if !late {
				b = connectSyncClient(t, server, sessionID)
			}
			a.send(map[string]any{"type": "chat", "sessionId": sessionID, "modelId": modelID, "content": "hello", "submissionId": "submission-1"})
			first := a.readThrough("chunk")
			requireEventTypes(t, first, "user_message", "start", "chunk")
			if late {
				b = connectSyncClient(t, server, sessionID)
			}
			replayed := b.readThrough("chunk")
			if !reflect.DeepEqual(first, replayed) || first[0]["submissionId"] != "submission-1" || first[2]["content"] != "first" {
				t.Fatalf("first = %v, other client = %v", first, replayed)
			}
			close(continueTurn)
			second := a.readThrough("done")
			requireEventTypes(t, second, "chunk", "done")
			if other := b.readThrough("done"); !reflect.DeepEqual(second, other) || second[0]["content"] != "second" {
				t.Fatalf("second = %v, other client = %v", second, other)
			}

			path := "/sessions/" + sessionID + "/messages/" + first[0]["messageId"].(string) + "/rollback"
			response, err := server.Client().Post(server.URL+path, "application/json", nil)
			if err != nil {
				t.Fatal(err)
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("rollback status = %d", response.StatusCode)
			}
			for _, client := range []syncClient{a, b} {
				events := client.readThrough("session_sync")
				requireEventTypes(t, events, "session_sync")
				if events[0]["reason"] != "rollback" || events[0]["sessionId"] != sessionID {
					t.Fatalf("rollback event = %v", events[0])
				}
			}
		})
	}
}

func TestChatWatchesTheSessionResolvedByTheServer(t *testing.T) {
	server, _, modelID := newSessionSyncTestServer(t, wsTurnProvider{})
	client := connectSyncClient(t, server, "")
	client.send(map[string]any{"type": "chat", "sessionId": "missing", "modelId": modelID, "content": "hello"})
	events := client.readThrough("done")
	requireEventTypes(t, events, "user_message", "start", "chunk", "done")
	resolved := events[0]["sessionId"]
	if resolved == "" || resolved == "missing" {
		t.Fatalf("expected a new session, got %v", resolved)
	}
	for _, event := range events {
		if event["sessionId"] != resolved {
			t.Fatalf("event did not follow the resolved session: %v", event)
		}
	}
}

func TestSessionWatcherStopsAnotherClientsTurn(t *testing.T) {
	server, sessionID, modelID := newSessionSyncTestServer(t, sessionSyncProvider{})
	a := connectSyncClient(t, server, sessionID)
	b := connectSyncClient(t, server, sessionID)
	a.send(map[string]any{"type": "chat", "sessionId": sessionID, "modelId": modelID, "content": "stop test"})
	a.readThrough("chunk")
	b.readThrough("chunk")
	b.send(map[string]any{"type": "chat", "sessionId": sessionID, "modelId": modelID, "content": "competing prompt", "submissionId": "competing"})
	rejected := b.readThrough("error")
	requireEventTypes(t, rejected, "error")
	if rejected[0]["requestRejected"] != true || rejected[0]["submissionId"] != "competing" {
		t.Fatalf("rejection event = %v", rejected[0])
	}
	b.send(map[string]any{"type": "stop"})
	for _, client := range []syncClient{a, b} {
		events := client.readThrough("done")
		requireEventTypes(t, events, "stopping", "done")
		if events[1]["isInterrupted"] != true {
			t.Fatalf("unfinished stop result: %v", events)
		}
	}
}

func TestSessionWatcherResolvesAnotherClientsApproval(t *testing.T) {
	server, sessionID, modelID := newSessionSyncTestServer(t, sessionSyncProvider{requireTool: true})
	a := connectSyncClient(t, server, sessionID)
	b := connectSyncClient(t, server, sessionID)
	a.send(map[string]any{"type": "chat", "sessionId": sessionID, "modelId": modelID, "content": "tool test"})
	a.readThrough("tool_call_start")
	b.readThrough("tool_call_start")
	b.send(map[string]any{"type": "tool_approve", "sessionId": sessionID, "toolCallId": "shared-approval", "approved": false})
	for _, client := range []syncClient{a, b} {
		events := client.readThrough("done")
		requireEventTypes(t, events, "tool_call_result", "chunk", "done")
		if events[0]["toolCallId"] != "shared-approval" || events[0]["status"] != "rejected" {
			t.Fatalf("approval result = %v", events[0])
		}
	}
}
