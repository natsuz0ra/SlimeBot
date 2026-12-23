package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/mcp"
	"slimebot/internal/repositories"
	llmsvc "slimebot/internal/services/llm"
)

type recordedTurnProvider struct {
	calls          int
	cancelOnAnswer bool
}

func (p *recordedTurnProvider) StreamChatWithTools(ctx context.Context, _ llmsvc.ModelRuntimeConfig, _ []llmsvc.ChatMessage, _ []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	p.calls++
	if p.calls == 1 {
		if err := cb.OnThinkingChunk("first thought"); err != nil {
			return nil, err
		}
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultToolCalls, ToolCalls: []llmsvc.ToolCallInfo{{
			ID: "list-todos", Name: "todo__list", Arguments: "{}",
		}}}, nil
	}
	if p.cancelOnAnswer {
		if err := cb.OnThinkingChunk("interrupted thought"); err != nil {
			return nil, err
		}
		return nil, ctx.Err()
	}
	if err := cb.OnChunk("complete answer"); err != nil {
		return nil, err
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

func turnTestRequest(t *testing.T, repo *repositories.Repository) ChatTurnRequest {
	t.Helper()
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "Recorded turn")
	if err != nil {
		t.Fatal(err)
	}
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{
		Name: "fake", Provider: llmsvc.ProviderOpenAI, BaseURL: "http://fake.invalid", APIKey: "fake", Model: "fake",
	})
	if err != nil {
		t.Fatal(err)
	}
	return ChatTurnRequest{
		SessionID: session.ID, RequestID: "recorded-turn", Content: "inspect todos", ModelID: model.ID,
		ThinkingLevel: "high", ApprovalModeOverride: constants.ApprovalModeAuto,
	}
}

func TestRunTurnPersistsOnlySuccessfulModelAttempts(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepo(t)
	req := turnTestRequest(t, repo)
	var calls, toolResults int
	var postToolMessages []llmsvc.ChatMessage
	provider := modelRetryProvider(func(messages []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		calls++
		switch calls {
		case 1:
			if err := cb.OnThinkingChunk("first thought"); err != nil {
				return nil, err
			}
			if err := cb.OnChunk("First step."); err != nil {
				return nil, err
			}
			return &llmsvc.StreamResult{Type: llmsvc.StreamResultToolCalls, ToolCalls: []llmsvc.ToolCallInfo{{
				ID: "list-todos", Name: "todo__list", Arguments: "{}",
			}}}, nil
		case 2:
			postToolMessages = messages
			if err := cb.OnThinkingChunk("discarded thought"); err != nil {
				return nil, err
			}
			if err := cb.OnChunk("废😀"); err != nil {
				return nil, err
			}
			return nil, io.ErrUnexpectedEOF
		case 3:
			if !reflect.DeepEqual(messages, postToolMessages) {
				t.Fatal("the failed model step entered the retry context")
			}
			if err := cb.OnThinkingChunk("replacement thought"); err != nil {
				return nil, err
			}
			return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, cb.OnChunk("Final answer.")
		default:
			return nil, errors.New("unexpected model request")
		}
	})
	service := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
	service.agent.modelRetryWait = func(context.Context, time.Duration) error { return nil }
	var retries []ModelRetryEvent
	result, err := service.RunTurn(ctx, req, AgentCallbacks{
		OnToolCallResult: func(ToolCallResult) error { toolResults++; return nil },
		OnModelRetry: func(event ModelRetryEvent) error {
			retries = append(retries, event)
			return nil
		},
	})
	if err != nil || result == nil || calls != 3 || toolResults != 1 || len(retries) != 1 {
		t.Fatalf("result=%+v err=%v calls=%d tool results=%d retries=%+v", result, err, calls, toolResults, retries)
	}
	if retries[0].ModelRetryRollback != (ModelRetryRollback{ResetStream: true, DiscardTextUTF16: 3, DiscardThinking: true}) {
		t.Fatalf("unexpected rollback: %+v", retries[0])
	}
	assistant := recordedAssistant(t, repo, req)
	thoughts, err := repo.ListSessionThinkingRecordsByAssistantMessageIDs(ctx, req.SessionID, []string{assistant.ID})
	if err != nil || len(thoughts) != 2 || thoughts[0].Content != "first thought" || thoughts[1].Content != "replacement thought" {
		t.Fatalf("thinking history = %+v, %v", thoughts, err)
	}
	for _, thought := range thoughts {
		if thought.Status != "completed" {
			t.Fatalf("unfinished thinking: %+v", thought)
		}
	}
	want := strings.TrimSpace(fmt.Sprintf(thinkingMarkerFmt, thoughts[0].ThinkingID) + "First step." +
		fmt.Sprintf(toolCallMarkerFmt, "list-todos") + fmt.Sprintf(thinkingMarkerFmt, thoughts[1].ThinkingID) + "Final answer.")
	if assistant.Content != want || result.Answer != want {
		t.Fatalf("assistant = %q, result = %q, want %q", assistant.Content, result.Answer, want)
	}
	records, err := repo.ListSessionToolCallRecordsByAssistantMessageIDs(ctx, req.SessionID, []string{assistant.ID})
	if err != nil || len(records) != 1 || records[0].ToolCallID != "list-todos" || records[0].Status != "completed" || records[0].Output == "" {
		t.Fatalf("tool history = %+v, %v", records, err)
	}
}

type mcpTurnProvider struct {
	defs     []llmsvc.ToolDef
	messages []llmsvc.ChatMessage
}

func (p *mcpTurnProvider) StreamChatWithTools(_ context.Context, _ llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, defs []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	p.defs, p.messages = defs, messages
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, cb.OnChunk("complete answer")
}

func TestRunTurnWithUnavailableMCPEmitsEphemeralWarningAndRecovers(t *testing.T) {
	const failure = "test MCP discovery failed"
	ctx := t.Context()
	repo := newTestRepo(t)
	req := turnTestRequest(t, repo)
	var offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthy":
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","result":{"tools":[{"name":"healthy_tool"}]}}`)
		case "/intermittent":
			if offline.Load() {
				http.Error(w, failure, http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","result":{"tools":[{"name":"intermittent_tool"}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for _, name := range []string{"healthy", "intermittent"} {
		if _, err := repo.CreateMCPConfig(ctx, domain.MCPConfig{
			Name: name, Config: fmt.Sprintf(`{"url":%q}`, server.URL+"/"+name), IsEnabled: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	manager := mcp.NewManager()
	t.Cleanup(manager.CloseAll)
	provider := &mcpTurnProvider{}
	service := NewChatService(repo, nil, llmsvc.NewFactory(provider), manager, nil)
	for i, unavailable := range []bool{true, false, true} {
		offline.Store(unavailable)
		req.RequestID = fmt.Sprintf("mcp-turn-%d", i)
		var warnings []mcp.LoadWarning
		result, err := service.RunTurn(ctx, req, AgentCallbacks{
			OnMCPWarning: func(failures []mcp.LoadWarning) error {
				warnings = append(warnings, failures...)
				return nil
			},
		})
		if err != nil || result == nil || result.Answer != "complete answer" {
			t.Fatalf("turn %d: result=%+v, error=%v", i, result, err)
		}
		if unavailable {
			if len(warnings) != 1 || warnings[0].ServerName != "intermittent" || !strings.Contains(warnings[0].Error, failure) {
				t.Fatalf("turn %d: unexpected warnings: %+v", i, warnings)
			}
		} else if len(warnings) != 0 {
			t.Fatalf("turn %d: warning after recovery: %+v", i, warnings)
		}
		var builtin, healthy, intermittent bool
		for _, def := range provider.defs {
			builtin = builtin || def.Name == "todo__list"
			healthy = healthy || strings.HasSuffix(def.Name, "__healthy_tool")
			intermittent = intermittent || strings.HasSuffix(def.Name, "__intermittent_tool")
		}
		if !builtin || !healthy || intermittent == unavailable {
			t.Fatalf("turn %d tool definitions: builtin=%t healthy=%t intermittent=%t", i, builtin, healthy, intermittent)
		}
		for _, message := range provider.messages {
			if strings.Contains(message.Content, failure) {
				t.Fatalf("warning reached model context: %+v", message)
			}
		}
	}
	messages, err := repo.ListAllSessionMessages(ctx, req.SessionID, 100)
	if err != nil || len(messages) != 6 {
		t.Fatalf("unexpected history: %+v, %v", messages, err)
	}
	for _, message := range messages {
		if message.Role == "assistant" && message.Content != "complete answer" || strings.Contains(message.Content, failure) {
			t.Fatalf("warning was persisted in history: %+v", message)
		}
	}
}

func TestRunTurnRollsBackPlanNarrationAndBody(t *testing.T) {
	repo := newTestRepo(t)
	req := turnTestRequest(t, repo)
	req.PlanMode = true
	retried := make(map[int]bool)
	plan := &fakePlanModeProvider{}
	provider := modelRetryProvider(func(_ []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		if !retried[plan.call] {
			retried[plan.call] = true
			if err := cb.OnThinkingChunk("discarded thought"); err != nil {
				return nil, err
			}
			if err := cb.OnChunk("discarded plan text"); err != nil {
				return nil, err
			}
			return nil, io.ErrUnexpectedEOF
		}
		return plan.StreamChatWithTools(context.Background(), llmsvc.ModelRuntimeConfig{}, nil, nil, cb)
	})
	service := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
	service.agent.modelRetryWait = func(context.Context, time.Duration) error { return nil }
	result, err := service.RunTurn(context.Background(), req, AgentCallbacks{})
	if err != nil || result == nil {
		t.Fatalf("plan = %+v, %v", result, err)
	}
	if strings.Contains(result.Answer, "discarded") || result.Narration != "Narration before plan." || result.PlanBody != "# Plan\n\nDo it." {
		t.Fatalf("unexpected plan result: %+v", result)
	}
}

func TestRunTurnEventSinkFailuresDoNotPreventRecording(t *testing.T) {
	for _, event := range []string{"turn start", "tool start", "tool result", "thinking start", "thinking chunk", "thinking done", "answer"} {
		t.Run(event, func(t *testing.T) {
			ctx := context.Background()
			repo := newTestRepo(t)
			t.Cleanup(func() { _ = repo.Close() })
			req := turnTestRequest(t, repo)
			provider := &recordedTurnProvider{}
			service := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
			pushErr := errors.New("transport unavailable")
			send := func(kind string) error {
				if kind == event {
					return pushErr
				}
				return nil
			}
			result, err := service.RunTurn(ctx, req, AgentCallbacks{
				OnTurnStarted:    func(string) error { return send("turn start") },
				OnToolCallStart:  func(ApprovalRequest) error { return send("tool start") },
				OnToolCallResult: func(ToolCallResult) error { return send("tool result") },
				OnThinkingStart:  func(ThinkingEventMeta) error { return send("thinking start") },
				OnThinkingChunk:  func(string, ThinkingEventMeta) error { return send("thinking chunk") },
				OnThinkingDone:   func(ThinkingEventMeta) error { return send("thinking done") },
				OnChunk:          func(string) error { return send("answer") },
			})
			if err != nil || !result.PushFailed || result.PushError != pushErr.Error() || StripContentMarkers(result.Answer) != "complete answer" {
				t.Fatalf("turn result = %+v, %v", result, err)
			}
			assistant := recordedAssistant(t, repo, req)
			records, err := repo.ListSessionToolCallRecordsByAssistantMessageIDs(ctx, req.SessionID, []string{assistant.ID})
			if err != nil || len(records) != 1 || records[0].Status != constants.ToolCallStatusCompleted || records[0].ToolCallID != "list-todos" {
				t.Fatalf("tool records = %+v, %v", records, err)
			}
			thoughts, err := repo.ListSessionThinkingRecordsByAssistantMessageIDs(ctx, req.SessionID, []string{assistant.ID})
			if err != nil || len(thoughts) != 1 || thoughts[0].Status != "completed" || thoughts[0].Content != "first thought" {
				t.Fatalf("thinking records = %+v, %v", thoughts, err)
			}
		})
	}
}

func TestRunTurnReportsPersistenceFailure(t *testing.T) {
	for _, tc := range []struct {
		operation string
		trigger   string
	}{
		{"tool result", "BEFORE UPDATE OF output ON tool_call_records"},
		{"thinking chunk", "BEFORE UPDATE OF content ON thinking_records"},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			db := repositories.NewSQLiteDBTest(t, "turn_recorder_failure")
			repo := repositories.New(db)
			t.Cleanup(func() { _ = repo.Close() })
			req := turnTestRequest(t, repo)
			if err := db.Exec("CREATE TRIGGER fail_record " + tc.trigger + " BEGIN SELECT RAISE(ABORT, 'injected durable write failure'); END").Error; err != nil {
				t.Fatal(err)
			}
			provider := &recordedTurnProvider{}
			service := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
			notified := false
			result, err := service.RunTurn(context.Background(), req, AgentCallbacks{
				OnTurnStarted: func(string) error { return errors.New("transport unavailable") },
				OnToolCallResult: func(ToolCallResult) error {
					notified = true
					return nil
				},
			})
			var failure *TurnPersistenceError
			if result != nil || !errors.As(err, &failure) || failure.Operation != tc.operation || !strings.Contains(failure.Err.Error(), "injected durable write failure") {
				t.Fatalf("turn result = %+v, %v", result, err)
			}
			messages, err := repo.ListAllSessionMessages(context.Background(), req.SessionID, -1)
			if err != nil || len(messages) != 1 || messages[0].Role != "user" || provider.calls != 1 || notified {
				t.Fatalf("failed turn: messages=%+v provider calls=%d tool result notified=%v err=%v", messages, provider.calls, notified, err)
			}
		})
	}
}

type turnContextKey struct{}

type completionContextStore struct {
	*repositories.Repository
	ctxErr   error
	deadline time.Duration
	value    any
}

func (s *completionContextStore) CompleteChatTurn(ctx context.Context, input domain.CompleteChatTurnInput) (*domain.CompleteChatTurnResult, error) {
	s.ctxErr = ctx.Err()
	if deadline, ok := ctx.Deadline(); ok {
		s.deadline = time.Until(deadline)
	}
	s.value = ctx.Value(turnContextKey{})
	return s.Repository.CompleteChatTurn(ctx, input)
}

func TestRunTurnCompletesInterruptedRecordsWithBoundedContext(t *testing.T) {
	db, err := repositories.NewSQLite(filepath.Join(t.TempDir(), "interrupted.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.New(db)
	t.Cleanup(func() { _ = repo.Close() })
	req := turnTestRequest(t, repo)
	if err := repo.UpsertToolCallStart(context.Background(), domain.ToolCallStartRecordInput{
		SessionID: req.SessionID, RequestID: req.RequestID, ToolCallID: "open-tool", Status: constants.ToolCallStatusExecuting,
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), turnContextKey{}, "scope"))
	defer cancel()
	store := &completionContextStore{Repository: repo}
	service := NewChatService(store, nil, llmsvc.NewFactory(&recordedTurnProvider{cancelOnAnswer: true}), nil, nil)
	result, err := service.RunTurn(ctx, req, AgentCallbacks{
		OnThinkingChunk: func(chunk string, _ ThinkingEventMeta) error {
			if chunk == "interrupted thought" {
				cancel()
			}
			return nil
		},
	})
	if err != nil || !result.IsInterrupted || result.PushFailed || ctx.Err() != context.Canceled {
		t.Fatalf("interrupted turn = %+v, %v, original context = %v", result, err, ctx.Err())
	}
	if store.ctxErr != nil || store.deadline <= 0 || store.deadline > turnFinalizeTimeout || store.value != "scope" {
		t.Fatalf("completion context: err=%v deadline=%v value=%v", store.ctxErr, store.deadline, store.value)
	}
	assistant := recordedAssistant(t, repo, req)
	readCtx := context.Background()
	records, err := repo.ListSessionToolCallRecordsByAssistantMessageIDs(readCtx, req.SessionID, []string{assistant.ID})
	if err != nil || len(records) != 2 {
		t.Fatalf("tool records = %+v, %v", records, err)
	}
	for _, tool := range records {
		if tool.ToolCallID == "open-tool" && (tool.Status != constants.ToolCallStatusError || tool.FinishedAt == nil) {
			t.Fatalf("open tool after interrupted completion = %+v", tool)
		}
	}
	thoughts, err := repo.ListSessionThinkingRecordsByAssistantMessageIDs(readCtx, req.SessionID, []string{assistant.ID})
	if err != nil || len(thoughts) != 2 || thoughts[1].Status != "completed" || thoughts[1].Content != "interrupted thought" || thoughts[1].FinishedAt == nil {
		t.Fatalf("thinking records = %+v, %v", thoughts, err)
	}
	snapshot, err := repo.GetContextSnapshot(readCtx, req.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	var bound int
	for _, entry := range snapshot.Entries {
		if entry.RequestID == req.RequestID {
			if entry.SourceMessageID != assistant.ID {
				t.Fatalf("unbound context entry = %+v", entry)
			}
			bound++
		}
	}
	if bound < 2 {
		t.Fatalf("expected assistant and tool context entries, got %d", bound)
	}
}

func TestRunTurnAcceptsBasicChatStore(t *testing.T) {
	repo := newTestRepo(t)
	t.Cleanup(func() { _ = repo.Close() })
	req := turnTestRequest(t, repo)
	store := struct{ domain.ChatStore }{repo}
	service := NewChatService(store, nil, llmsvc.NewFactory(&fakeThinkingProvider{}), nil, nil)
	if _, err := service.RunTurn(context.Background(), req, AgentCallbacks{}); err != nil {
		t.Fatal(err)
	}
	assistant := recordedAssistant(t, repo, req)
	thoughts, err := repo.ListSessionThinkingRecordsByAssistantMessageIDs(context.Background(), req.SessionID, []string{assistant.ID})
	if err != nil || len(thoughts) != 1 || thoughts[0].Content != "reasoning" {
		t.Fatalf("fallback thinking records = %+v, %v", thoughts, err)
	}
}

func recordedAssistant(t *testing.T, repo *repositories.Repository, req ChatTurnRequest) domain.Message {
	t.Helper()
	messages, err := repo.ListAllSessionMessages(context.Background(), req.SessionID, -1)
	if err != nil || len(messages) != 2 || messages[1].Role != "assistant" || messages[1].RequestID != req.RequestID {
		t.Fatalf("recorded turn = %+v, %v", messages, err)
	}
	return messages[1]
}

func TestTurnMetricsAggregateModelCallsAndExcludeToolTime(t *testing.T) {
	repo := newTestRepo(t)
	req := turnTestRequest(t, repo)
	var calls int
	provider := modelRetryProvider(func(_ []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		calls++
		if calls == 1 {
			if err := cb.OnThinkingChunk("first output"); err != nil {
				return nil, err
			}
			time.Sleep(5 * time.Millisecond)
			return &llmsvc.StreamResult{
				Type: llmsvc.StreamResultToolCalls, TokenUsage: &llmsvc.TokenUsage{OutputTokens: 16},
				ToolCalls: []llmsvc.ToolCallInfo{{ID: "todo-1", Name: "todo__list", Arguments: "{}"}},
			}, nil
		}
		if err := cb.OnChunk("answer"); err != nil {
			return nil, err
		}
		time.Sleep(5 * time.Millisecond)
		return &llmsvc.StreamResult{
			Type: llmsvc.StreamResultText, TokenUsage: &llmsvc.TokenUsage{OutputTokens: 24},
		}, nil
	})
	service := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
	var toolDelay time.Duration
	start := time.Now()
	result, err := service.RunTurn(t.Context(), req, AgentCallbacks{OnToolCallStart: func(ApprovalRequest) error {
		begin := time.Now()
		time.Sleep(60 * time.Millisecond)
		toolDelay = time.Since(begin)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	metrics := result.Metrics
	if calls != 2 || toolDelay == 0 || metrics == nil || metrics.TTFTMs == nil || metrics.OutputTokens != 40 ||
		metrics.GenerationMs < 10 || metrics.TokensPerSecond <= 0 {
		t.Fatalf("calls=%d, delay=%v, metrics=%+v", calls, toolDelay, metrics)
	}
	if got := time.Duration(metrics.GenerationMs) * time.Millisecond; got+toolDelay > time.Since(start) {
		t.Fatalf("generation %v includes tool delay %v", got, toolDelay)
	}
}
