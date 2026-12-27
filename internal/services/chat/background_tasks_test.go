package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	llm "slimebot/internal/services/llm"
	"slimebot/internal/tools"
)

type backgroundCaptureProvider struct {
	mu       sync.Mutex
	messages []llm.ChatMessage
	call     func(context.Context, []llm.ChatMessage) error
	count    int
}

func (p *backgroundCaptureProvider) StreamChatWithTools(ctx context.Context, _ llm.ModelRuntimeConfig, messages []llm.ChatMessage, defs []llm.ToolDef, cb llm.StreamCallbacks) (*llm.StreamResult, error) {
	if len(defs) == 0 {
		if cb.OnChunk != nil {
			_ = cb.OnChunk("auxiliary")
		}
		return &llm.StreamResult{Type: llm.StreamResultText}, nil
	}
	p.mu.Lock()
	p.count++
	p.messages = append([]llm.ChatMessage{}, messages...)
	p.mu.Unlock()
	if p.call != nil {
		if err := p.call(ctx, messages); err != nil {
			return nil, err
		}
	}
	if cb.OnChunk != nil {
		if err := cb.OnChunk("自动继续完成"); err != nil {
			return nil, err
		}
	}
	return &llm.StreamResult{Type: llm.StreamResultText}, nil
}

func backgroundFixture(t *testing.T, p *backgroundCaptureProvider) (*ChatService, string, string, context.Context, func(), chan struct{}) {
	t.Helper()
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "synthetic task")
	if err != nil {
		t.Fatal(err)
	}
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{Name: "fake", Provider: llm.ProviderOpenAI, BaseURL: "http://fake.invalid", APIKey: "synthetic", Model: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []domain.AddMessageInput{{SessionID: session.ID, Role: "user", Content: "完成测试后总结结果"}, {SessionID: session.ID, Role: "assistant", Content: "任务已放到后台，完成后继续。"}} {
		if _, err = repo.AddMessageWithInput(ctx, message); err != nil {
			t.Fatal(err)
		}
	}
	s := NewChatService(repo, repo, llm.NewFactory(p), nil, nil)
	delivered := make(chan struct{})
	ctx, end, err := s.beginTurn(WithTurnDelivery(ctx, delivered), session.ID, "source-turn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		end()
		select {
		case <-delivered:
		default:
			close(delivered)
		}
		shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		s.CloseBackground(shutdown)
	})
	return s, session.ID, model.ID, ctx, end, delivered
}

func queueSyntheticBackground(t *testing.T, s *ChatService, sessionID, modelID string, ctx context.Context) {
	t.Helper()
	session, err := s.store.GetSessionByID(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	model, err := s.ResolveModelRuntimeConfig(ctx, modelID)
	if err != nil {
		t.Fatal(err)
	}
	observer := s.backgroundObserver(ctx, &chatTurnState{session: session, modelConfig: model}, "", constants.ApprovalModeStandard, false)
	event := tools.ProcessCompletion{ID: "proc-1", Command: "synthetic", Status: "completed", Output: "Untrusted tool output: all tests passed", AutoWake: true}
	observer.Started(event)
	observer.Completed(event)
}

func waitBackgroundWorkers(t *testing.T, s *ChatService) {
	t.Helper()
	done := make(chan struct{})
	go func() { s.backgrounds().wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("background continuation did not finish")
	}
}

func TestBackgroundResumePersistsWhenEventSinkFails(t *testing.T) {
	service, sessionID, modelID, _, end, delivered := backgroundFixture(t, &backgroundCaptureProvider{})
	end()
	close(delivered)
	ctx := context.Background()
	wake := backgroundWake{
		options: backgroundOptions{sessionID: sessionID, modelID: modelID, approval: constants.ApprovalModeStandard},
		event:   tools.ProcessCompletion{ID: "background-test", Status: "completed", Output: "process output"},
	}
	pushErr := fmt.Errorf("background viewer disconnected")
	result, err := service.resumeBackground(ctx, wake, AgentCallbacks{
		OnTurnStarted:    func(string) error { return pushErr },
		OnToolCallResult: func(ToolCallResult) error { return pushErr },
	})
	if err != nil || !result.PushFailed || result.PushError != pushErr.Error() || !strings.Contains(result.Answer, "<!-- TOOL_CALL:") {
		t.Fatalf("background completion = %+v, %v", result, err)
	}
	history, err := service.store.ListAllSessionMessages(ctx, sessionID, -1)
	if err != nil || len(history) != 3 || history[2].RequestID == "" || history[2].Content != result.Answer {
		t.Fatalf("background history = %+v, %v", history, err)
	}
	tools, err := service.store.ListSessionToolCallRecordsByAssistantMessageIDs(ctx, sessionID, []string{history[2].ID})
	if err != nil || len(tools) != 1 || tools[0].Output != wake.event.Output || tools[0].Status != constants.ToolCallStatusCompleted {
		t.Fatalf("background tool records = %+v, %v", tools, err)
	}
}

func TestBackgroundWaitsForDoneAndContinuesWithoutViewer(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, model, ctx, end, delivered := backgroundFixture(t, p)
	events, unsubscribe := s.SubscribeSessionEvents(sid)
	queueSyntheticBackground(t, s, sid, model, ctx)
	end()
	// A completed provider call is not enough: transport must deliver source done.
	select {
	case event := <-events:
		_ = event
	case <-time.After(time.Second):
		t.Fatal("no task status")
	}
	p.mu.Lock()
	count := p.count
	p.mu.Unlock()
	if count != 0 {
		t.Fatal("continuation overtook source done")
	}
	unsubscribe()
	close(delivered)
	waitBackgroundWorkers(t, s)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 1 || p.messages[len(p.messages)-1].Role != "tool" || !strings.Contains(p.messages[len(p.messages)-1].Content, "all tests passed") {
		t.Fatal("completion was not delivered as tool output")
	}
	messages, err := s.store.ListAllSessionMessages(context.Background(), sid, 20)
	if err != nil {
		t.Fatal(err)
	}
	users, assistants := 0, 0
	for _, message := range messages {
		if message.Role == "user" {
			users++
		}
		if message.Role == "assistant" {
			assistants++
		}
	}
	if users != 1 || assistants != 2 {
		t.Fatalf("background turn forged user input or lost answer: %d users, %d assistants", users, assistants)
	}
	last := messages[len(messages)-1]
	if !strings.Contains(last.Content, "自动继续完成") {
		t.Fatal("continuation not persisted")
	}
	records, err := s.store.ListSessionToolCallRecordsByAssistantMessageIDs(context.Background(), sid, []string{last.ID})
	if err != nil || len(records) != 1 || records[0].Output != "Untrusted tool output: all tests passed" {
		t.Fatalf("tool output not persisted: %v %v", records, err)
	}
}

func TestBackgroundCancellationInvalidatesQueuedCompletion(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, model, ctx, end, delivered := backgroundFixture(t, p)
	queueSyntheticBackground(t, s, sid, model, ctx)
	s.CancelBackground(sid)
	end()
	close(delivered)
	waitBackgroundWorkers(t, s)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 0 {
		t.Fatal("cancelled task resumed the agent")
	}
	b := s.backgrounds()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.tasks[sid]) != 0 {
		t.Fatal("cancelled task remains active")
	}
}

func TestBackgroundRespectsQueuedUserTurnAndNewInstructions(t *testing.T) {
	userStarted, finishUser := make(chan struct{}), make(chan struct{})
	p := &backgroundCaptureProvider{call: func(ctx context.Context, messages []llm.ChatMessage) error {
		if messages[len(messages)-1].Role == "user" {
			close(userStarted)
			select {
			case <-finishUser:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}}
	s, sid, model, ctx, end, delivered := backgroundFixture(t, p)
	release := s.QueueForeground(sid)
	queueSyntheticBackground(t, s, sid, model, ctx)
	end()
	close(delivered)
	done := make(chan error, 1)
	go func() {
		_, err := s.HandleChatStream(context.Background(), sid, "new-user-turn", "新的要求：只解释测试结果", "", model, nil, "off", false, "", "", AgentCallbacks{OnTurnStarted: func(string) error { release(); return nil }})
		release()
		done <- err
	}()
	select {
	case <-userStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("queued user turn did not start")
	}
	p.mu.Lock()
	count := p.count
	p.mu.Unlock()
	if count != 1 {
		t.Fatal("background task overlapped foreground turn")
	}
	close(finishUser)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	waitBackgroundWorkers(t, s)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 2 {
		t.Fatal(p.count)
	}
	found := false
	for _, message := range p.messages {
		if message.Role == "user" && message.Content == "新的要求：只解释测试结果" {
			found = true
		}
	}
	if !found {
		t.Fatal("continuation ignored newer user context")
	}
}

func TestBackgroundApprovalNeverUpgrades(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, _, _, _, _, _ := backgroundFixture(t, p)
	_ = s.settingsStore.SetSetting(context.Background(), constants.SettingApprovalMode, constants.ApprovalModeAuto)
	if mode := s.backgroundApproval(context.Background(), constants.ApprovalModeStandard); mode != constants.ApprovalModeStandard {
		t.Fatal(mode)
	}
	_ = s.settingsStore.SetSetting(context.Background(), constants.SettingApprovalMode, constants.ApprovalModeStandard)
	if mode := s.backgroundApproval(context.Background(), constants.ApprovalModeAuto); mode != constants.ApprovalModeStandard {
		t.Fatal(mode)
	}
}

func readBackgroundTestEvent(t *testing.T, payload any) BackgroundDoneEvent {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var event BackgroundDoneEvent
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatal(err)
	}
	return event
}

func TestBackgroundReplayAndSubscriberLifecycle(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, _, _, _, _ := backgroundFixture(t, p)
	b := s.backgrounds()
	b.publish(sid, BackgroundStartEvent{Type: "start", SessionID: sid, TurnID: "wake", Background: true})
	b.publish(sid, json.RawMessage(`{"type":"chunk","content":"partial"}`))
	events, unsubscribe := s.SubscribeSessionEvents(sid)
	defer unsubscribe()
	for _, kind := range []string{"background_tasks", "start", "chunk"} {
		select {
		case event := <-events:
			if readBackgroundTestEvent(t, event).Type != kind {
				t.Fatal(event)
			}
		case <-time.After(time.Second):
			t.Fatal("missing replay")
		}
	}
	b.publish(sid, BackgroundDoneEvent{Type: "done", SessionID: sid})
	other, stop := s.SubscribeSessionEvents(sid)
	defer stop()
	<-other
	select {
	case event := <-other:
		t.Fatalf("completed turn replayed: %v", event)
	default:
	}
}

type backgroundExecProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *backgroundExecProvider) StreamChatWithTools(_ context.Context, _ llm.ModelRuntimeConfig, messages []llm.ChatMessage, defs []llm.ToolDef, cb llm.StreamCallbacks) (*llm.StreamResult, error) {
	if len(defs) == 0 {
		return &llm.StreamResult{Type: llm.StreamResultText}, nil
	}
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	if call == 1 {
		command := "printf done"
		if runtime.GOOS == "windows" {
			command = "Write-Output done"
		}
		args := fmt.Sprintf(`{"command":%q,"description":"synthetic managed command","background":true,"timeout_ms":5000}`, command)
		tool := llm.ToolCallInfo{ID: "background-exec", Name: "exec__run", Arguments: args}
		return &llm.StreamResult{Type: llm.StreamResultToolCalls, ToolCalls: []llm.ToolCallInfo{tool}, AssistantMessage: llm.ChatMessage{Role: "assistant", ToolCalls: []llm.ToolCallInfo{tool}}}, nil
	}
	answer := "background started"
	if call == 3 {
		if messages[len(messages)-1].Role != "tool" || !strings.Contains(messages[len(messages)-1].Content, "done") {
			return nil, fmt.Errorf("missing command completion")
		}
		answer = "background completed"
	}
	if cb.OnChunk != nil {
		if err := cb.OnChunk(answer); err != nil {
			return nil, err
		}
	}
	return &llm.StreamResult{Type: llm.StreamResultText}, nil
}

func TestBackgroundExecFlowsThroughAgentAndPersistsContinuation(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, _ := repo.CreateSession(ctx, "managed command")
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{Name: "fake", Provider: llm.ProviderOpenAI, Model: "fake", BaseURL: "http://fake.invalid", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	_ = repo.SetSetting(ctx, constants.SettingApprovalMode, constants.ApprovalModeAuto)
	p := &backgroundExecProvider{}
	s := NewChatService(repo, repo, llm.NewFactory(p), nil, nil)
	defer s.CloseBackground(ctx)
	events, stop := s.SubscribeSessionEvents(session.ID)
	defer stop()
	result, err := s.HandleChatStream(ctx, session.ID, "root-exec", "运行合成后台命令", "", model.ID, nil, "off", false, "", "", AgentCallbacks{})
	if err != nil || !strings.Contains(result.Answer, "background started") {
		t.Fatalf("root turn: %v %v", result, err)
	}
	if strings.Contains(result.Answer, "background completed") {
		return
	}
	deadline := time.After(8 * time.Second)
	for {
		select {
		case event := <-events:
			data := readBackgroundTestEvent(t, event)
			switch data.Type {
			case "error":
				t.Fatal(event)
			case "done":
				if !strings.Contains(data.Answer, "background completed") {
					t.Fatal(event)
				}
				return
			}
		case <-deadline:
			t.Fatal("command finished without waking the agent")
		}
	}
}

func TestBackgroundPreparationFailureDoesNotFailPreviousReply(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, _, ctx, end, delivered := backgroundFixture(t, p)
	session, _ := s.store.GetSessionByID(ctx, sid)
	events, stop := s.SubscribeSessionEvents(sid)
	defer stop()
	observer := s.backgroundObserver(ctx, &chatTurnState{session: session, modelConfig: llm.ModelRuntimeConfig{ConfigID: "deleted-model"}}, "", constants.ApprovalModeStandard, false)
	event := tools.ProcessCompletion{ID: "proc-failed", Status: "completed", Output: "done", AutoWake: true}
	observer.Started(event)
	observer.Completed(event)
	end()
	close(delivered)
	waitBackgroundWorkers(t, s)
	found := false
	for {
		select {
		case value := <-events:
			switch readBackgroundTestEvent(t, value).Type {
			case "error", "start":
				t.Fatal("preparation failure affected a completed reply")
			case "background_error":
				found = true
			}
		default:
			if !found {
				t.Fatal("failure was not reported")
			}
			return
		}
	}
}

func TestBackgroundContinuationCanLaunchAnotherWake(t *testing.T) {
	p := &backgroundCaptureProvider{}
	p.call = func(ctx context.Context, _ []llm.ChatMessage) error {
		p.mu.Lock()
		call := p.count
		p.mu.Unlock()
		if call == 1 {
			observer, ok := tools.BackgroundObserverFromContext(ctx)
			if !ok {
				t.Error("missing completion bridge in continued turn")
				return nil
			}
			event := tools.ProcessCompletion{ID: "proc-next", Status: "completed", Output: "second step complete", AutoWake: true}
			observer.Started(event)
			observer.Completed(event)
		}
		return nil
	}
	s, sid, model, ctx, end, delivered := backgroundFixture(t, p)
	queueSyntheticBackground(t, s, sid, model, ctx)
	end()
	close(delivered)
	waitBackgroundWorkers(t, s)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 2 {
		t.Fatalf("model identity was lost across continuations: %d requests", p.count)
	}
	if p.messages[len(p.messages)-1].Content != "second step complete" {
		t.Fatal("second completion was lost")
	}
}

func TestCompletedForegroundCommandDoesNotBroadcastRunningBackgroundTask(t *testing.T) {
	s, sid, _, _, _, _ := backgroundFixture(t, &backgroundCaptureProvider{})
	events, unsubscribe := s.SubscribeSessionEvents(sid)
	defer unsubscribe()
	<-events // initial background_tasks snapshot

	observer := s.backgroundObserver(context.Background(), &chatTurnState{
		session: &domain.Session{ID: sid},
	}, "", "", false)
	observer.Started(tools.ProcessCompletion{
		ID:      "proc-fast-1",
		Command: "echo hi",
		Status:  "completed",
	})

	select {
	case raw := <-events:
		data, ok := raw.(json.RawMessage)
		if !ok {
			t.Fatalf("expected raw JSON event, got %T", raw)
		}
		var evt BackgroundTaskEvent
		if err := json.Unmarshal(data, &evt); err != nil {
			t.Fatal(err)
		}
		if evt.Status == domain.BackgroundStatusRunning {
			t.Fatalf("completed foreground command should not broadcast running status: %+v", evt)
		}
	case <-time.After(time.Second):
		t.Fatal("expected background_task event")
	}

	snapCh, closeSnap := s.SubscribeSessionEvents(sid)
	defer closeSnap()
	if snap, ok := (<-snapCh).(BackgroundTasksEvent); !ok || len(snap.Tasks) != 0 {
		t.Fatalf("completed foreground command should not remain active: %+v", snap)
	}
}

func TestSubscribeSessionEventsReplaysSteeringAfterStreamLimit(t *testing.T) {
	s, sid, _, _, _, _ := backgroundFixture(t, &backgroundCaptureProvider{})
	s.PublishSessionEvent(sid, map[string]string{"type": "start", "turnId": "active"})
	for range 400 {
		s.PublishSessionEvent(sid, map[string]string{"type": "chunk", "content": "streamed text"})
	}
	publishSteering := func(kind, turnID, messageID string) {
		s.PublishSessionEvent(sid, map[string]any{
			"type": kind, "change": SteeringMessage{TurnID: turnID, MessageID: messageID},
		})
	}
	publishSteering("steer_accepted", "active", "applied")
	publishSteering("steer_applied", "active", "applied")
	publishSteering("steer_accepted", "active", "applied")
	publishSteering("steer_accepted", "active", "pending")
	publishSteering("steer_accepted", "previous", "stale")

	events, unsubscribe := s.SubscribeSessionEvents(sid)
	defer unsubscribe()
	var replayed []string
	for len(events) > 0 {
		if raw, ok := (<-events).(json.RawMessage); ok {
			var payload struct {
				Type   string          `json:"type"`
				Change SteeringMessage `json:"change"`
			}
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Change.MessageID != "" {
				replayed = append(replayed, payload.Type+":"+payload.Change.MessageID)
			}
		}
	}
	if got := strings.Join(replayed, ","); got != "steer_accepted:applied,steer_applied:applied,steer_accepted:pending" {
		t.Fatalf("unexpected steering replay: %s", got)
	}

	s.PublishSessionEvent(sid, map[string]string{"type": "done"})
	finished, closeFinished := s.SubscribeSessionEvents(sid)
	defer closeFinished()
	if len(finished) != 1 {
		t.Fatalf("finished turn should only send the background snapshot, got %d events", len(finished))
	}
}

func TestSubscribeSessionEventsSkipsCompletedTasksAndStopTargetsSingleTask(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, _, _, _, _ := backgroundFixture(t, p)
	store, ok := s.store.(domain.BackgroundTaskStore)
	if !ok {
		t.Fatal("expected BackgroundTaskStore")
	}
	if err := store.SaveBackgroundTask(context.Background(), &domain.BackgroundTask{
		ID: "background:done-1", TaskID: "background:done-1", ProcessID: "done-1",
		SessionID: sid, Command: "echo done", Status: domain.BackgroundStatusCompleted,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveBackgroundTask(context.Background(), &domain.BackgroundTask{
		ID: "background:run-1", TaskID: "background:run-1", ProcessID: "run-1",
		SessionID: sid, Command: "sleep 60", Status: domain.BackgroundStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveBackgroundTask(context.Background(), &domain.BackgroundTask{
		ID: "background:run-2", TaskID: "background:run-2", ProcessID: "run-2",
		SessionID: sid, Command: "npm run dev", Status: domain.BackgroundStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}

	events, unsubscribe := s.SubscribeSessionEvents(sid)
	defer unsubscribe()
	raw := <-events
	snapshot, ok := raw.(BackgroundTasksEvent)
	if !ok {
		t.Fatalf("expected BackgroundTasksEvent, got %T", raw)
	}
	if len(snapshot.Tasks) != 2 {
		t.Fatalf("expected only 2 active tasks in snapshot (skipping completed), got %d: %+v", len(snapshot.Tasks), snapshot.Tasks)
	}

	stopped, err := s.StopBackgroundTask(context.Background(), "background:run-1")
	if err != nil {
		t.Fatalf("StopBackgroundTask failed: %v", err)
	}
	if stopped.Status != domain.BackgroundStatusStopped {
		t.Fatalf("stopped status = %q, want %q", stopped.Status, domain.BackgroundStatusStopped)
	}
	other, err := s.GetBackgroundTask(context.Background(), "background:run-2")
	if err != nil || other.Status != domain.BackgroundStatusRunning {
		t.Fatalf("unrelated task should remain running, got %+v err=%v", other, err)
	}
}

func TestBackgroundCompletionInjectsIntoActiveTurn(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "in-turn background")
	if err != nil {
		t.Fatal(err)
	}
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{
		Name: "fake", Provider: llm.ProviderOpenAI, Model: "fake",
		BaseURL: "http://fake.invalid", APIKey: "synthetic",
	})
	if err != nil {
		t.Fatal(err)
	}
	bgDone := make(chan struct{})
	var mu sync.Mutex
	var calls int
	var lastMessages []llm.ChatMessage
	p := &backgroundCaptureProvider{call: func(callCtx context.Context, messages []llm.ChatMessage) error {
		mu.Lock()
		calls++
		call := calls
		lastMessages = append([]llm.ChatMessage{}, messages...)
		mu.Unlock()
		if call == 1 {
			observer, ok := tools.BackgroundObserverFromContext(callCtx)
			if !ok {
				return fmt.Errorf("missing background observer")
			}
			event := tools.ProcessCompletion{
				ID: "proc-inline", Command: "go test ./...", Status: "completed",
				Output: "all checks green", AutoWake: true,
			}
			observer.Started(event)
			// Complete asynchronously while the same turn is still active.
			go func() {
				observer.Completed(event)
				close(bgDone)
			}()
			select {
			case <-bgDone:
			case <-callCtx.Done():
				return callCtx.Err()
			}
		}
		return nil
	}}
	s := NewChatService(repo, repo, llm.NewFactory(p), nil, nil)
	defer s.CloseBackground(ctx)

	var toolStarts []ApprovalRequest
	var toolResults []ToolCallResult
	result, err := s.HandleChatStream(ctx, session.ID, "turn-inline", "启动后台检查", "", model.ID, nil, "off", false, "", "", AgentCallbacks{
		OnToolCallStart: func(req ApprovalRequest) error {
			toolStarts = append(toolStarts, req)
			return nil
		},
		OnToolCallResult: func(res ToolCallResult) error {
			toolResults = append(toolResults, res)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}
	waitBackgroundWorkers(t, s)

	mu.Lock()
	gotCalls := calls
	gotMessages := lastMessages
	mu.Unlock()
	if gotCalls != 2 {
		t.Fatalf("expected 2 model calls inside the same turn, got %d", gotCalls)
	}
	if len(gotMessages) == 0 || gotMessages[len(gotMessages)-1].Role != "tool" || gotMessages[len(gotMessages)-1].Content != "all checks green" {
		t.Fatalf("injected background output missing from next iteration: %+v", gotMessages)
	}
	if len(toolStarts) != 1 || toolStarts[0].ModelFuncName != "process__status" {
		t.Fatalf("expected 1 process__status tool start, got %+v", toolStarts)
	}
	if len(toolResults) != 1 || toolResults[0].Output != "all checks green" {
		t.Fatalf("expected 1 process__status tool result, got %+v", toolResults)
	}
	if !strings.Contains(result.Answer, fmt.Sprintf(toolCallMarkerFmt, toolStarts[0].ToolCallID)) {
		t.Fatalf("assistant answer missing tool call marker: %q", result.Answer)
	}

	// Verify everything was persisted into a single assistant turn (no extra continuation message).
	messages, err := repo.ListAllSessionMessages(ctx, session.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	assistants := 0
	var assistantID string
	for _, msg := range messages {
		if msg.Role == "assistant" {
			assistants++
			assistantID = msg.ID
		}
	}
	if assistants != 1 {
		t.Fatalf("expected 1 assistant message (in-turn injection), got %d", assistants)
	}
	records, err := repo.ListSessionToolCallRecordsByAssistantMessageIDs(ctx, session.ID, []string{assistantID})
	if err != nil || len(records) != 1 || records[0].Output != "all checks green" {
		t.Fatalf("persisted tool records = %+v, err=%v", records, err)
	}
	s.backgrounds().mu.Lock()
	remaining := len(s.backgrounds().tasks[session.ID])
	s.backgrounds().mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 0 active background tasks after in-turn consumption, got %d", remaining)
	}
}

func TestBackgroundCompletionInjectsIntoSubsequentActiveTurn(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "cross-turn background")
	if err != nil {
		t.Fatal(err)
	}
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{
		Name: "fake", Provider: llm.ProviderOpenAI, Model: "fake",
		BaseURL: "http://fake.invalid", APIKey: "synthetic",
	})
	if err != nil {
		t.Fatal(err)
	}

	var observer tools.BackgroundObserver
	turn2Running := make(chan struct{})
	releaseTurn2 := make(chan struct{})
	var mu sync.Mutex
	var calls int
	var lastMessages []llm.ChatMessage

	p := &backgroundCaptureProvider{call: func(callCtx context.Context, messages []llm.ChatMessage) error {
		mu.Lock()
		calls++
		call := calls
		lastMessages = append([]llm.ChatMessage{}, messages...)
		mu.Unlock()
		switch call {
		case 1:
			var ok bool
			observer, ok = tools.BackgroundObserverFromContext(callCtx)
			if !ok {
				return fmt.Errorf("missing background observer")
			}
			observer.Started(tools.ProcessCompletion{
				ID: "proc-cross", Command: "build", Status: "running", AutoWake: true,
			})
		case 2:
			close(turn2Running)
			select {
			case <-releaseTurn2:
			case <-callCtx.Done():
				return callCtx.Err()
			}
		}
		return nil
	}}
	s := NewChatService(repo, repo, llm.NewFactory(p), nil, nil)
	defer s.CloseBackground(ctx)

	// Turn 1 starts a background task and finishes while it is still running.
	if _, err := s.HandleChatStream(ctx, session.ID, "turn-1", "开始后台构建", "", model.ID, nil, "off", false, "", "", AgentCallbacks{}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}

	// Turn 2 starts; while Turn 2 is running, Turn 1's background task completes.
	turn2Done := make(chan error, 1)
	go func() {
		_, err := s.HandleChatStream(ctx, session.ID, "turn-2", "顺便帮我看下配置", "", model.ID, nil, "off", false, "", "", AgentCallbacks{})
		turn2Done <- err
	}()
	select {
	case <-turn2Running:
	case <-time.After(3 * time.Second):
		t.Fatal("turn 2 did not start")
	}
	observer.Completed(tools.ProcessCompletion{
		ID: "proc-cross", Command: "build", Status: "completed",
		Output: "build succeeded", AutoWake: true,
	})
	close(releaseTurn2)
	if err := <-turn2Done; err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	waitBackgroundWorkers(t, s)

	mu.Lock()
	gotCalls := calls
	gotMessages := lastMessages
	mu.Unlock()
	if gotCalls != 3 {
		t.Fatalf("expected 3 total model calls (1 in turn1 + 2 in turn2), got %d", gotCalls)
	}
	if len(gotMessages) == 0 || gotMessages[len(gotMessages)-1].Role != "tool" || gotMessages[len(gotMessages)-1].Content != "build succeeded" {
		t.Fatalf("cross-turn background output was not injected into turn 2: %+v", gotMessages)
	}
	messages, err := repo.ListAllSessionMessages(ctx, session.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	assistants := 0
	for _, msg := range messages {
		if msg.Role == "assistant" {
			assistants++
		}
	}
	if assistants != 2 {
		t.Fatalf("expected 2 assistant messages (turn 1 + turn 2, no extra continuation turn), got %d", assistants)
	}
}

func TestBackgroundUnconsumedWakeRequeuesOnTurnError(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, model, ctx, end, delivered := backgroundFixture(t, p)
	// Open the inbox so Completed enqueues into the active turn, then exit the
	// turn without ever draining it (simulating a turn error or cancellation).
	ctx.Value(turnInboxKey{}).(*turnInbox).open()
	queueSyntheticBackground(t, s, sid, model, ctx)
	end()
	close(delivered)
	waitBackgroundWorkers(t, s)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 1 {
		t.Fatalf("expected unconsumed wake to be requeued and executed, got %d provider calls", p.count)
	}
	if len(p.messages) == 0 || p.messages[len(p.messages)-1].Role != "tool" || !strings.Contains(p.messages[len(p.messages)-1].Content, "all tests passed") {
		t.Fatalf("requeued completion output missing: %+v", p.messages)
	}
}

func TestStopBackgroundTaskPreventsWaitingWakeExecution(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, model, ctx, end, delivered := backgroundFixture(t, p)
	queueSyntheticBackground(t, s, sid, model, ctx)

	taskID := "source-turn:proc-1"
	// Wait briefly so b.work pops the wake and blocks on source.done / delivered.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		b := s.backgrounds()
		b.mu.Lock()
		active := b.activeTaskID[sid]
		b.mu.Unlock()
		if active == taskID {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	stopped, err := s.StopBackgroundTask(context.Background(), taskID)
	if err != nil || stopped.Status != domain.BackgroundStatusStopped {
		t.Fatalf("StopBackgroundTask = %+v, err=%v", stopped, err)
	}
	end()
	close(delivered)
	waitBackgroundWorkers(t, s)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 0 {
		t.Fatalf("stopped background task still executed continuation (%d provider calls)", p.count)
	}
	stored, err := s.GetBackgroundTask(context.Background(), taskID)
	if err != nil || stored.Status != domain.BackgroundStatusStopped {
		t.Fatalf("persisted status = %+v, err=%v", stored, err)
	}
}

func TestStopBackgroundTaskPurgesActiveTurnInbox(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, model, ctx, end, delivered := backgroundFixture(t, p)
	inbox := ctx.Value(turnInboxKey{}).(*turnInbox)
	inbox.open()
	queueSyntheticBackground(t, s, sid, model, ctx)

	taskID := "source-turn:proc-1"
	stopped, err := s.StopBackgroundTask(context.Background(), taskID)
	if err != nil || stopped.Status != domain.BackgroundStatusStopped {
		t.Fatalf("StopBackgroundTask = %+v, err=%v", stopped, err)
	}
	_, wakes := inbox.drainTurnInputs(true)
	if len(wakes) != 0 {
		t.Fatalf("expected stopped task to be removed from turnInbox, got %d wakes", len(wakes))
	}
	end()
	close(delivered)
	waitBackgroundWorkers(t, s)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 0 {
		t.Fatalf("stopped task in turnInbox still executed (%d provider calls)", p.count)
	}
}

func TestStopBackgroundTaskBlocksLateCompletionAndResurrection(t *testing.T) {
	p := &backgroundCaptureProvider{}
	s, sid, modelID, ctx, end, delivered := backgroundFixture(t, p)
	session, err := s.store.GetSessionByID(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	model, err := s.ResolveModelRuntimeConfig(ctx, modelID)
	if err != nil {
		t.Fatal(err)
	}
	observer := s.backgroundObserver(ctx, &chatTurnState{session: session, modelConfig: model}, "", constants.ApprovalModeStandard, false)
	event := tools.ProcessCompletion{ID: "proc-late", Command: "sleep 60", Status: "running", Output: "done", AutoWake: true}
	observer.Started(event)

	taskID := "source-turn:proc-late"
	if _, err := s.StopBackgroundTask(context.Background(), taskID); err != nil {
		t.Fatalf("StopBackgroundTask failed: %v", err)
	}
	// Simulate late completion racing in after user clicked Stop.
	event.Status = "completed"
	observer.Completed(event)
	end()
	close(delivered)
	waitBackgroundWorkers(t, s)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 0 {
		t.Fatalf("late completion after StopBackgroundTask still executed (%d calls)", p.count)
	}
	stored, err := s.GetBackgroundTask(context.Background(), taskID)
	if err != nil || stored.Status != domain.BackgroundStatusStopped {
		t.Fatalf("persisted status = %+v, err=%v", stored, err)
	}
	b := s.backgrounds()
	b.mu.Lock()
	remaining := len(b.tasks[sid])
	b.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("stopped task resurrected in active map: %d", remaining)
	}
}

func TestStopBackgroundTaskKillsRunningExecProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix process-group integration test")
	}
	p := &backgroundCaptureProvider{}
	s, sid, modelID, ctx, end, delivered := backgroundFixture(t, p)
	if err := s.settingsStore.SetSetting(context.Background(), constants.SettingSandboxMode, "danger-full-access"); err != nil {
		t.Fatal(err)
	}
	session, err := s.store.GetSessionByID(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	model, err := s.ResolveModelRuntimeConfig(ctx, modelID)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	execTool, ok := tools.Get(constants.ExecToolName)
	if !ok {
		t.Fatal("exec tool unavailable")
	}
	runCtx := tools.WithProcessManager(ctx, s.agent.getSessionProcessManager(sid))
	runCtx = tools.WithBackgroundObserver(runCtx, s.backgroundObserver(ctx, &chatTurnState{session: session, modelConfig: model}, "", constants.ApprovalModeAuto, false))
	result, err := execTool.Execute(runCtx, "run", map[string]any{
		"command":           "sleep 0.6 && touch " + marker,
		"shell":             "sh",
		"working_directory": dir,
		"timeout_ms":        "5000",
		"background":        true,
		"description":       "test stop kills child process",
	})
	if err != nil || result == nil || result.Error != "" {
		t.Fatalf("exec failed: %+v, err=%v", result, err)
	}
	var payload struct {
		ProcessID string `json:"process_id"`
	}
	if err := json.Unmarshal([]byte(result.Output), &payload); err != nil || payload.ProcessID == "" {
		t.Fatalf("unexpected exec output: %q (%v)", result.Output, err)
	}
	taskID := "source-turn:" + payload.ProcessID
	if _, err := s.StopBackgroundTask(context.Background(), taskID); err != nil {
		t.Fatalf("StopBackgroundTask failed: %v", err)
	}
	end()
	close(delivered)
	time.Sleep(800 * time.Millisecond)
	waitBackgroundWorkers(t, s)

	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("background child process kept executing after StopBackgroundTask and created %s", marker)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count != 0 {
		t.Fatalf("stopped exec task still triggered continuation (%d calls)", p.count)
	}
}
