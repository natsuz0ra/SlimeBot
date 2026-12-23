package ws

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/repositories"
	chatsvc "slimebot/internal/services/chat"
	llmsvc "slimebot/internal/services/llm"
)

type wsTurnProvider struct{}

func (wsTurnProvider) StreamChatWithTools(_ context.Context, _ llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, _ []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			if err := cb.OnChunk("answer: " + messages[i].Content); err != nil {
				return nil, err
			}
			break
		}
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

func TestWSRejectsMessagePlatformEditsBeforeStartingTurn(t *testing.T) {
	// Leave the chat service unset so any attempt to enter the turn path fails.
	controller := NewController(nil, nil)
	for _, sessionID := range []string{
		"im-platform-session",
		"im-platform-session:feishu",
		"im-platform-session:telegram:3d375e45-7623-435a-b12e-dc69d4801b61",
	} {
		t.Run(sessionID, func(t *testing.T) {
			var events []any
			ok := controller.handleChatIncoming(t.Context(), func(payload any) bool {
				events = append(events, payload)
				return true
			}, func(string) { t.Fatal("unexpected session watch") }, chatIncoming{
				Type: "chat_edit", SessionID: sessionID, ModelID: "model", MessageID: "user-message", Content: "edited",
			})
			if !ok || len(events) != 1 {
				t.Fatalf("handleChatIncoming = %t, events = %+v, want one error event and an open connection", ok, events)
			}
			event, ok := events[0].(wsError)
			if !ok || event.Type != "error" || event.SessionID == nil || *event.SessionID != sessionID ||
				event.Error != "Message platform session messages cannot be edited." {
				t.Fatalf("unexpected edit response: %+v", events[0])
			}
		})
	}
}

func TestWSAdaptsChatAndEditToRecordedTurns(t *testing.T) {
	ctx := context.Background()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "ws_chat_turns"))
	t.Cleanup(func() { _ = repo.Close() })
	session, err := repo.CreateSession(ctx, "WebSocket turns")
	if err != nil {
		t.Fatal(err)
	}
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{
		Name: "fake", Provider: llmsvc.ProviderOpenAI, BaseURL: "http://fake.invalid", APIKey: "fake", Model: "fake",
	})
	if err != nil {
		t.Fatal(err)
	}
	service := chatsvc.NewChatService(repo, nil, llmsvc.NewFactory(wsTurnProvider{}), nil, nil)
	controller := NewController(service, nil)

	run := func(incoming chatIncoming, wantEvents []string) (map[string]map[string]any, []domain.Message) {
		t.Helper()
		var order []string
		events := make(map[string]map[string]any)
		record := func(payload any) bool {
			data, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			var event map[string]any
			if err := json.Unmarshal(data, &event); err != nil {
				t.Fatal(err)
			}
			kind, _ := event["type"].(string)
			switch kind {
			case "session", "user_message", "start", "message_edited", "done", "error":
				order = append(order, kind)
				events[kind] = event
			}
			return true
		}
		var stream <-chan any
		var unsubscribe func()
		watch := func(id string) {
			stream, unsubscribe = service.SubscribeSessionEvents(id)
		}
		if !controller.handleChatIncoming(ctx, record, watch, incoming) {
			t.Fatal("controller stopped")
		}
		unsubscribe()
		for event := range stream {
			record(event)
		}
		if !slices.Equal(order, wantEvents) {
			t.Fatalf("events = %v, want %v (%+v)", order, wantEvents, events)
		}
		items, err := repo.ListAllSessionMessages(ctx, session.ID, -1)
		if err != nil || len(items) != 2 {
			t.Fatalf("turn history = %+v, %v", items, err)
		}
		requestID, _ := events["start"]["turnId"].(string)
		if requestID == "" || items[1].RequestID != requestID || events["done"]["answer"] != items[1].Content {
			t.Fatalf("turn identity or answer mismatch: events=%+v history=%+v", events, items)
		}
		return events, items
	}

	first, initial := run(chatIncoming{
		Type: "chat", SessionID: session.ID, ModelID: model.ID, Content: "internal prompt", DisplayContent: "visible prompt",
	}, []string{"session", "user_message", "start", "done"})
	start, err := time.Parse(time.RFC3339Nano, first["start"]["startedAt"].(string))
	if err != nil || !start.Equal(initial[0].CreatedAt) || initial[0].Content != "visible prompt" || initial[1].Content != "answer: internal prompt" {
		t.Fatalf("initial turn = %+v, start=%v (%v)", initial, start, err)
	}
	user := first["user_message"]
	if user["messageId"] != initial[0].ID || user["content"] != initial[0].Content || user["seq"] != float64(initial[0].Seq) {
		t.Fatalf("user message event = %+v, history = %+v", user, initial[0])
	}

	edited, after := run(chatIncoming{
		Type: "chat_edit", SessionID: session.ID, ModelID: model.ID, MessageID: initial[0].ID, Content: "edited prompt",
	}, []string{"session", "message_edited", "start", "done"})
	edit := edited["message_edited"]
	editAt, err := time.Parse(time.RFC3339Nano, edit["createdAt"].(string))
	if edit["messageId"] != initial[0].ID || edit["content"] != "edited prompt" || after[0].ID != initial[0].ID ||
		err != nil || !after[0].CreatedAt.Equal(editAt) || !after[0].CreatedAt.After(initial[0].CreatedAt) || after[0].Content != "edited prompt" ||
		after[1].ID == initial[1].ID || after[1].RequestID == initial[1].RequestID || after[1].Content != "answer: edited prompt" {
		t.Fatalf("edited event = %+v, edited history = %+v, initial history = %+v", edit, after, initial)
	}
}

type blockingWSTurnProvider struct {
	contexts chan context.Context
}

func (p blockingWSTurnProvider) StreamChatWithTools(ctx context.Context, _ llmsvc.ModelRuntimeConfig, _ []llmsvc.ChatMessage, _ []llmsvc.ToolDef, _ llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	p.contexts <- ctx
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestWSInteractiveTurnHasNoDeadlineAndStopCancelsIt(t *testing.T) {
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "ws_stop_turn"))
	t.Cleanup(func() { _ = repo.Close() })
	session, err := repo.CreateSession(t.Context(), "Stop test")
	if err != nil {
		t.Fatal(err)
	}
	model, err := repo.CreateLLMConfig(t.Context(), domain.LLMConfig{
		Name: "fake", Provider: llmsvc.ProviderOpenAI, BaseURL: "http://fake.invalid", APIKey: "fake", Model: "fake",
	})
	if err != nil {
		t.Fatal(err)
	}
	provider := blockingWSTurnProvider{contexts: make(chan context.Context, 1)}
	service := chatsvc.NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
	controller := NewController(service, nil)
	socketCtx, disconnect := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(disconnect)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		controller.handleChatIncoming(socketCtx, func(any) bool { return true }, func(string) {}, chatIncoming{
			Type: "chat", SessionID: session.ID, ModelID: model.ID, Content: "start",
		})
	}()
	t.Cleanup(func() {
		service.CancelActiveTurns()
		<-finished
	})
	var turnCtx context.Context
	select {
	case turnCtx = <-provider.contexts:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not start")
	}
	if deadline, ok := turnCtx.Deadline(); ok {
		t.Fatalf("interactive stream has a deadline: %v", deadline)
	}
	disconnect()
	if turnCtx.Err() != nil {
		t.Fatal("socket disconnection canceled the turn")
	}
	controller.stopSession(session.ID)
	select {
	case <-turnCtx.Done():
	default:
		t.Fatal("stopSession returned before canceling the turn")
	}
}
