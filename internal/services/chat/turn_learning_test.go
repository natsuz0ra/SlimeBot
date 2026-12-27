package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	llmsvc "slimebot/internal/services/llm"
	memorysvc "slimebot/internal/services/memory"
	"slimebot/internal/services/privacy"
	skillsvc "slimebot/internal/services/skill"
)

type learningProviderFunc func(context.Context, llmsvc.ModelRuntimeConfig, []llmsvc.ChatMessage, []llmsvc.ToolDef, llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error)

func (f learningProviderFunc) StreamChatWithTools(ctx context.Context, cfg llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, tools []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	return f(ctx, cfg, messages, tools, cb)
}

func memoryReviewFixture(t *testing.T, factory *llmsvc.Factory) (*ChatService, domain.ChatLearningStore, string, func(string) learningTurn) {
	t.Helper()
	ctx := t.Context()
	repo := newTestRepo(t)
	t.Cleanup(func() { _ = repo.Close() })
	session, err := repo.CreateSession(ctx, "Memory review")
	if err != nil {
		t.Fatal(err)
	}
	profile := memorysvc.NewService(memorysvc.NewStore(t.TempDir()), memorysvc.NewStaticSettings(memorysvc.DefaultConfig()))
	service := NewChatServiceWithDeps(ChatServiceDeps{Store: repo, ProviderFactory: factory, Memory: profile})
	return service, repo, session.ID, func(goal string) learningTurn {
		t.Helper()
		reply, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "assistant", Content: "Acknowledged"})
		if err != nil {
			t.Fatal(err)
		}
		return learningTurn{goal: goal, answer: reply.Content, messageID: reply.ID, model: llmsvc.ModelRuntimeConfig{
			Provider: llmsvc.ProviderOpenAI, Model: "fake", ContextSize: 3000,
		}}
	}
}

func TestMemoryReviewSkipsNonRetryableTurnAndContinues(t *testing.T) {
	for _, tc := range []struct {
		name, goal string
	}{
		{"privacy block", "privacy blocked"},
		{"single turn exceeds input budget", strings.Repeat("abc", 2000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reviews []string
			factory := llmsvc.NewFactory(learningProviderFunc(func(_ context.Context, _ llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, _ []llmsvc.ToolDef, _ llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
				reviews = append(reviews, messages[1].Content)
				return learningTestAnswer(`[]`), nil
			}))
			factory.SetTextProtector(func(_ context.Context, _ llmsvc.ModelRuntimeConfig, text string) (string, error) {
				if text == "privacy blocked" {
					return "", fmt.Errorf("memory protection: %w", privacy.ErrBlocked)
				}
				return text, nil
			})
			svc, store, id, add := memoryReviewFixture(t, factory)
			bad, good := add(tc.goal), add("Use UTF-8 going forward")
			if pending := svc.reviewMemoryTurns(t.Context(), store, id, []learningTurn{bad, good}); len(pending) != 0 {
				t.Fatalf("non-retryable turn left %d turns pending", len(pending))
			}
			if len(reviews) != 1 || strings.Contains(reviews[0], tc.goal) || !strings.Contains(reviews[0], good.goal) {
				t.Fatalf("review did not reach only the subsequent turn: %v", reviews)
			}
		})
	}
}

func TestMemoryReviewBudgetSplitRetriesOnlyUncommittedSecondHalf(t *testing.T) {
	var reviewed []string
	const committed = "Project uses a stable first convention."
	transient := errors.New("provider temporarily unavailable")
	factory := llmsvc.NewFactory(learningProviderFunc(func(_ context.Context, _ llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, _ []llmsvc.ToolDef, _ llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		var payload struct{ Turns []struct{ User string } }
		if err := json.Unmarshal([]byte(messages[1].Content), &payload); err != nil || len(payload.Turns) != 1 {
			t.Fatalf("the input budget should produce single-turn requests: %d turns, %v", len(payload.Turns), err)
		}
		name, _, _ := strings.Cut(payload.Turns[0].User, ":")
		reviewed = append(reviewed, name)
		if name == "First convention" {
			return learningTestAnswer(`[{"target":"memory","text":"` + committed + `","turn":1,"quote":"First convention"}]`), nil
		}
		if len(reviewed) == 2 {
			return nil, transient
		}
		return learningTestAnswer(`[]`), nil
	}))
	svc, store, id, add := memoryReviewFixture(t, factory)
	first := add("First convention: " + strings.Repeat("abc", 700))
	second := add("Second convention: " + strings.Repeat("abc", 700))
	pending := svc.reviewMemoryTurns(t.Context(), store, id, []learningTurn{first, second})
	if len(pending) != 1 || pending[0].messageID != second.messageID {
		t.Fatalf("split left the wrong retry queue: %v", pending)
	}
	snapshot, err := svc.memory.Snapshot(t.Context())
	if err != nil || !slices.Equal(snapshot.Memory.Entries, []string{committed}) {
		t.Fatalf("first half was not committed before second half failed: %v, %v", snapshot.Memory.Entries, err)
	}
	if retry := svc.reviewMemoryTurns(t.Context(), store, id, pending); len(retry) != 0 {
		t.Fatalf("second half did not complete on retry: %v", retry)
	}
	if want := []string{"First convention", "Second convention", "Second convention"}; !slices.Equal(reviewed, want) {
		t.Fatalf("review order = %v, want %v", reviewed, want)
	}
}

func TestMemoryReviewRetainsPreferenceCueThroughRetryBackoff(t *testing.T) {
	calls := 0
	factory := llmsvc.NewFactory(learningProviderFunc(func(_ context.Context, _ llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, _ []llmsvc.ToolDef, _ llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("temporary failure")
		}
		for _, goal := range []string{"I prefer concise replies", "during backoff", "after backoff"} {
			if !strings.Contains(messages[1].Content, goal) {
				t.Fatalf("retried review is missing %q", goal)
			}
		}
		return learningTestAnswer(`[]`), nil
	}))
	svc, store, id, add := memoryReviewFixture(t, factory)
	const interval = 10
	current := &learningSession{running: true}
	svc.learningSessions[id] = current
	current.addMemoryTurn(add("I prefer concise replies"), interval)
	svc.runTurnLearning(t.Context(), store, id, current)
	if !current.hasPreferenceCue || current.memoryReady || !current.memoryRetryAfter.After(time.Now()) || len(current.memoryTurns) != 1 {
		t.Fatalf("failed preference review did not enter backoff: %+v", current)
	}
	current.addMemoryTurn(add("during backoff"), interval)
	if current.memoryReady {
		t.Fatal("the preference cue bypassed retry backoff")
	}
	current.memoryRetryAfter = time.Now().Add(-time.Second)
	current.addMemoryTurn(add("after backoff"), interval)
	if !current.memoryReady {
		t.Fatal("the saved cue did not trigger a retry below the turn threshold")
	}
	svc.runTurnLearning(t.Context(), store, id, current)
	if calls != 2 || current.hasPreferenceCue || len(current.memoryTurns) != 0 {
		t.Fatalf("review did not drain on retry: %d calls, %+v", calls, current)
	}
}

func TestForgetTurnLearningEvictsSessionAndDiscardsInFlightRetry(t *testing.T) {
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	factory := llmsvc.NewFactory(learningProviderFunc(func(ctx context.Context, _ llmsvc.ModelRuntimeConfig, _ []llmsvc.ChatMessage, _ []llmsvc.ToolDef, _ llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		close(started)
		select {
		case <-release:
			return nil, errors.New("temporary failure")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	svc, store, id, add := memoryReviewFixture(t, factory)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	current := &learningSession{running: true}
	other := &learningSession{}
	svc.learningSessions[id], svc.learningSessions["other"] = current, other
	current.addMemoryTurn(add("I prefer concise replies"), 10)
	go func() {
		defer close(done)
		svc.runTurnLearning(ctx, store, id, current)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("review did not start")
	}
	queued := add("queued during review")
	svc.learningMu.Lock()
	current.addMemoryTurn(queued, 10)
	current.skillTurns = []learningTurn{queued}
	svc.learningMu.Unlock()
	svc.ForgetTurnLearning(id)
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("review did not finish")
	}
	if _, exists := svc.learningSessions[id]; exists || svc.learningSessions["other"] != other {
		t.Fatalf("unexpected session cache after eviction: %v", svc.learningSessions)
	}
	if current.running || len(current.memoryTurns) != 0 || len(current.skillTurns) != 0 {
		t.Fatalf("deleted session retained queued learning: %+v", current)
	}
}

func learningTestAnswer(text string) *llmsvc.StreamResult {
	return &llmsvc.StreamResult{
		Type: llmsvc.StreamResultText, FinishReason: "stop",
		AssistantMessage: llmsvc.ChatMessage{Role: "assistant", Content: text},
	}
}

func TestAutomaticSkillLearningFollowsCommittedReplyAndReplaysNotice(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	repo := newTestRepo(t)
	defer repo.Close()
	req := turnTestRequest(t, repo)
	req.Content = "验证本地待办恢复流程"
	if err := repo.SetSetting(ctx, constants.SettingSkillAutoLearning, "true"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	runtime := skillsvc.NewSkillRuntimeService(skillsvc.NewFileSystemSkillStore(root), root)
	reviewStarted := make(chan struct{})
	allowWrite := make(chan struct{})
	var foregroundCalls, reviews atomic.Int32
	factory := llmsvc.NewFactory(learningProviderFunc(func(ctx context.Context, model llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, tools []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		switch model.Purpose {
		case "skill_learning":
			if len(tools) != 0 {
				return nil, fmt.Errorf("learning should receive no tools")
			}
			if strings.HasPrefix(messages[0].Content, "Evaluate") {
				if reviews.Add(1) == 1 {
					close(reviewStarted)
					select {
					case <-allowWrite:
						return learningTestAnswer(`{"action":"create","name":"todo-review"}`), nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return learningTestAnswer(`{"action":"update","name":"todo-review"}`), nil
			}
			return learningTestAnswer(fmt.Sprintf("---\nname: todo-review\ndescription: Verify todo recovery.\n---\n\n# Todo recovery\n\nVerified procedure revision %d.\n", reviews.Load())), nil
		case "title", "prompt_suggestion":
			return learningTestAnswer("待办恢复"), nil
		default:
			if foregroundCalls.Add(1)%2 == 1 {
				return &llmsvc.StreamResult{Type: llmsvc.StreamResultToolCalls, ToolCalls: []llmsvc.ToolCallInfo{{
					ID: fmt.Sprintf("todos-%d", foregroundCalls.Load()), Name: "todo__list", Arguments: "{}",
				}}}, nil
			}
			if err := cb.OnChunk("已验证待办列表和恢复流程。"); err != nil {
				return nil, err
			}
			return learningTestAnswer("已验证待办列表和恢复流程。"), nil
		}
	}))
	service := NewChatServiceWithDeps(ChatServiceDeps{
		Store: repo, ProviderFactory: factory, SkillRuntime: runtime, SkillLearning: skillsvc.NewLearningService(factory, runtime),
	})
	defer func() {
		cancel()
		stop, done := context.WithTimeout(context.Background(), 2*time.Second)
		defer done()
		service.CloseBackground(stop)
	}()
	events, unsubscribe := service.SubscribeSessionEvents(req.SessionID)
	defer unsubscribe()
	firstResult := make(chan error, 1)
	go func() {
		result, err := service.RunTurn(ctx, req, AgentCallbacks{})
		if err == nil && (result.SkillLearning != nil || StripContentMarkers(result.Answer) == "") {
			err = fmt.Errorf("foreground reply unexpectedly depends on automatic learning")
		}
		firstResult <- err
	}()
	select {
	case <-reviewStarted:
	case <-ctx.Done():
		t.Fatal("automatic review was not started", ctx.Err())
	}
	select {
	case err := <-firstResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("foreground reply waited for skill generation")
	}
	close(allowWrite)
	first := awaitLearnedActivity(t, ctx, events)
	if first.Action != "create" || first.TurnID != req.RequestID || first.SkillID == "" {
		t.Fatalf("unexpected create event: %#v", first)
	}
	next := req
	next.RequestID = "update-review"
	next.Content = "验证重启后的待办恢复流程"
	if _, err := service.RunTurn(ctx, next, AgentCallbacks{}); err != nil {
		t.Fatal(err)
	}
	updated := awaitLearnedActivity(t, ctx, events)
	if updated.Action != "update" || updated.SkillID != first.SkillID || updated.MessageID == first.MessageID {
		t.Fatalf("unexpected update event: %#v", updated)
	}
	document, err := os.ReadFile(filepath.Join(root, "todo-review", "SKILL.md"))
	if err != nil || !strings.Contains(string(document), "revision 2") {
		t.Fatalf("updated skill was not written: %s %v", document, err)
	}
	history, _, err := repo.ListSessionMessagesPage(ctx, req.SessionID, 10, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved := make(map[string]domain.SkillLearningActivity)
	for _, message := range history {
		if message.SkillLearning != nil {
			saved[message.ID] = *message.SkillLearning
		}
	}
	if saved[first.MessageID] != first.SkillLearningActivity || saved[updated.MessageID] != updated.SkillLearningActivity {
		t.Fatalf("history lost notices: %#v", saved)
	}
	replay, closeReplay := service.SubscribeSessionEvents(req.SessionID)
	defer closeReplay()
	if restored := awaitLearnedActivity(t, ctx, replay); restored != updated {
		t.Fatalf("reconnect did not restore the latest notice: %#v", restored)
	}
}

func awaitLearnedActivity(t *testing.T, ctx context.Context, events <-chan any) skillLearnedEvent {
	t.Helper()
	for {
		select {
		case event, open := <-events:
			if !open {
				t.Fatal("session event stream closed")
			}
			if data, ok := event.(skillLearnedEvent); ok {
				return data
			}
			if raw, ok := event.(json.RawMessage); ok {
				var notice skillLearnedEvent
				if json.Unmarshal(raw, &notice) == nil && notice.Type == "skill_learned" {
					return notice
				}
			}
		case <-ctx.Done():
			t.Fatal("expected a skill activity", ctx.Err())
		}
	}
}

func TestMemoryReviewUsesEarlierUserEvidenceAndUpdatesPreference(t *testing.T) {
	ctx := t.Context()
	repo := newTestRepo(t)
	defer repo.Close()
	session, err := repo.CreateSession(ctx, "Memory review")
	if err != nil {
		t.Fatal(err)
	}
	profile := memorysvc.NewService(memorysvc.NewStore(t.TempDir()), memorysvc.NewStaticSettings(memorysvc.DefaultConfig()))
	const old = "用户偏好英文回复"
	const updated = "用户偏好简体中文回复"
	if _, err := profile.Add(ctx, domain.MemoryTargetUser, old); err != nil {
		t.Fatal(err)
	}
	factory := llmsvc.NewFactory(learningProviderFunc(func(_ context.Context, model llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, tools []llmsvc.ToolDef, _ llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		if model.Purpose != "memory" || len(tools) != 0 || !strings.Contains(messages[1].Content, "后续用简体中文") {
			return nil, fmt.Errorf("missing earlier evidence or unexpected tool access")
		}
		return learningTestAnswer(`[
			{"target":"user","previous":"用户偏好英文回复","text":"用户偏好简体中文回复","turn":1,"quote":"后续用简体中文"},
			{"target":"user","text":"用户喜欢日语","turn":2,"quote":"以后总是说日语"}
		]`), nil
	}))
	service := NewChatServiceWithDeps(ChatServiceDeps{Store: repo, ProviderFactory: factory, Memory: profile})
	var turns []learningTurn
	for _, goal := range []string{"更正一下，后续用简体中文", "继续当前任务"} {
		reply, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "assistant", Content: "收到"})
		if err != nil {
			t.Fatal(err)
		}
		turns = append(turns, learningTurn{goal: goal, answer: reply.Content, messageID: reply.ID,
			model: llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, Model: "fake", ContextSize: 32768}})
	}
	if _, err := service.reviewMemoryBatch(ctx, repo, session.ID, turns); err != nil {
		t.Fatal(err)
	}
	snapshot, err := profile.Snapshot(ctx)
	if err != nil || len(snapshot.User.Entries) != 1 || snapshot.User.Entries[0] != updated {
		t.Fatalf("review stored incorrect profile: %#v %v", snapshot.User.Entries, err)
	}
}
