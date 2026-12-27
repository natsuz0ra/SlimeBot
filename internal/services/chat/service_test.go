package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	llmsvc "slimebot/internal/services/llm"
	memorysvc "slimebot/internal/services/memory"
	plansvc "slimebot/internal/services/plan"
	prompts "slimebot/prompts"
)

func TestHandleChatStream_PersistsThinkingHistory(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	provider := &fakeThinkingProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)

	result, err := svc.HandleChatStream(ctx, session.ID, "request-1", "hello", "", model.ID, nil, "high", false, "", "", AgentCallbacks{
		OnChunk: func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}
	if result == nil || !strings.Contains(result.Answer, "<!-- THINKING:") {
		t.Fatalf("expected stored answer to contain thinking marker, got %#v", result)
	}

	messages, _, err := repo.ListSessionMessagesPage(context.Background(), session.ID, 10, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("list messages failed: %v", err)
	}
	var assistantID string
	for _, message := range messages {
		if message.Role == "assistant" {
			assistantID = message.ID
			if !strings.Contains(message.Content, "<!-- THINKING:") {
				t.Fatalf("assistant content missing thinking marker: %q", message.Content)
			}
		}
	}
	if assistantID == "" {
		t.Fatal("expected assistant message")
	}
	records, err := repo.ListSessionThinkingRecordsByAssistantMessageIDs(context.Background(), session.ID, []string{assistantID})
	if err != nil {
		t.Fatalf("list thinking records failed: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 thinking record, got %d", len(records))
	}
	if records[0].Content != "reasoning" || records[0].Status != "completed" {
		t.Fatalf("unexpected thinking record: %+v", records[0])
	}
}

func TestHandleChatStream_FinishesThinkingBeforeAnswerChunk(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	provider := &fakeThinkingProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)

	var events []string
	_, err = svc.HandleChatStream(ctx, session.ID, "request-1", "hello", "", model.ID, nil, "high", false, "", "", AgentCallbacks{
		OnThinkingStart: func(ThinkingEventMeta) error {
			events = append(events, "thinking_start")
			return nil
		},
		OnThinkingChunk: func(string, ThinkingEventMeta) error {
			events = append(events, "thinking_chunk")
			return nil
		},
		OnThinkingDone: func(ThinkingEventMeta) error {
			events = append(events, "thinking_done")
			return nil
		},
		OnChunk: func(string) error {
			events = append(events, "chunk")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}

	want := []string{"thinking_start", "thinking_chunk", "thinking_done", "chunk"}
	if strings.Join(events, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected event order: got %v want %v", events, want)
	}
}

func TestHandleChatStream_AllowsEmptyCallbacks(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	provider := &captureMessagesProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)

	result, err := svc.HandleChatStream(ctx, session.ID, "request-empty-callbacks", "hello", "", model.ID, nil, "off", false, "", "", AgentCallbacks{})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}
	if result == nil || result.Answer != "answer" {
		t.Fatalf("result answer = %#v, want answer", result)
	}
}

func TestHandleChatStream_UsesDisplayContentForStoredUserMessage(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	provider := &captureMessagesProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)

	internalPrompt := "Execute the following approved plan:\n\n# Plan"
	displayContent := "Execute this plan"
	_, err = svc.HandleChatStream(ctx, session.ID, "request-1", internalPrompt, displayContent, model.ID, nil, "off", false, "", "", AgentCallbacks{
		OnChunk: func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}

	messages, _, err := repo.ListSessionMessagesPage(context.Background(), session.ID, 10, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("list messages failed: %v", err)
	}
	var storedUser string
	for _, message := range messages {
		if message.Role == "user" {
			storedUser = message.Content
			break
		}
	}
	if storedUser != displayContent {
		t.Fatalf("stored user message = %q, want %q", storedUser, displayContent)
	}
	if len(provider.messages) == 0 {
		t.Fatal("expected provider messages")
	}
	last := provider.messages[len(provider.messages)-1]
	if last.Role != "user" || !strings.Contains(last.Content, internalPrompt) {
		t.Fatalf("provider latest user message = (%q, %q), want internal prompt", last.Role, last.Content)
	}
}

func TestHandleEditedChatStream_UpdatesExistingUserAndPrunesOldAssistant(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	user, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "user", Content: "old question"})
	if err != nil {
		t.Fatalf("add user failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "assistant", Content: "old answer"}); err != nil {
		t.Fatalf("add assistant failed: %v", err)
	}
	provider := &captureMessagesProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
	var events []string

	result, err := svc.HandleEditedChatStream(ctx, session.ID, "request-edit", user.ID, "edited question", model.ID, "off", false, "", "", AgentCallbacks{
		OnMessageEdited: func(messageID, content string, createdAt time.Time) error {
			if messageID != user.ID || content != "edited question" {
				t.Fatalf("unexpected edit confirmation: %s %q", messageID, content)
			}
			if !createdAt.After(user.CreatedAt) {
				t.Fatalf("expected edit confirmation createdAt to advance from %s, got %s", user.CreatedAt, createdAt)
			}
			events = append(events, "message_edited")
			return nil
		},
		OnChunk: func(string) error {
			events = append(events, "chunk")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("HandleEditedChatStream failed: %v", err)
	}
	if result == nil || result.Answer != "answer" {
		t.Fatalf("unexpected stream result: %+v", result)
	}
	if strings.Join(events, ",") != "message_edited,chunk" {
		t.Fatalf("unexpected event order: %+v", events)
	}
	messages, _, err := repo.ListSessionMessagesPage(ctx, session.ID, 10, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("list messages failed: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("expected edited user plus new assistant, got %+v", messages)
	}
	if messages[0].ID != user.ID || messages[0].Content != "edited question" {
		t.Fatalf("unexpected edited user message: %+v", messages[0])
	}
	if messages[1].Role != "assistant" || messages[1].Content != "answer" {
		t.Fatalf("unexpected new assistant message: %+v", messages[1])
	}
	var sawOldAnswer bool
	var latestUser string
	for _, message := range provider.messages {
		if message.Role == "assistant" && strings.Contains(message.Content, "old answer") {
			sawOldAnswer = true
		}
		if message.Role == "user" {
			latestUser = message.Content
		}
	}
	if sawOldAnswer {
		t.Fatalf("provider context still included pruned assistant: %+v", provider.messages)
	}
	if latestUser != "edited question" {
		t.Fatalf("provider latest user = %q, want edited question; messages=%+v", latestUser, provider.messages)
	}

	t.Run("blocks edits through the compaction boundary", func(t *testing.T) {
		head, err := repo.GetContextHead(ctx, session.ID)
		if err != nil {
			t.Fatal(err)
		}
		entries, revision, err := repo.AppendContextEntries(ctx, session.ID, "", "", user.Seq, head.HistoryRevision,
			[]domain.ChatMessage{{Role: "user", Content: "edited question", SourceKind: "direct_user", SourceMessageID: user.ID}})
		if err != nil {
			t.Fatal(err)
		}
		checkpoint := domain.ContextCheckpoint{
			ID: "compacted", ScopeID: session.ID, Status: "pending", SourceIDs: fmt.Sprintf("[%d]", entries[0].ID),
			HistoryRevision: revision, ProjectionRevision: head.ProjectionRevision, Summary: "Summary of the edited question",
		}
		if err := repo.CreateContextAttempt(ctx, &checkpoint); err != nil {
			t.Fatal(err)
		}
		if err := repo.CommitContextCheckpoint(ctx, &checkpoint, nil); err != nil {
			t.Fatal(err)
		}

		result, err := svc.HandleEditedChatStream(ctx, session.ID, "rejected-edit", user.ID, "second edit", model.ID, "off", false, "", "", AgentCallbacks{
			OnMessageEdited: func(string, string, time.Time) error {
				t.Error("rejected edit was acknowledged")
				return nil
			},
		})
		if result != nil || !errors.Is(err, apperrors.ErrCompactedMessageEdit) {
			t.Fatalf("result=%+v, err=%v", result, err)
		}
		after, err := repo.ListAllSessionMessages(ctx, session.ID, -1)
		if err != nil || len(after) != 2 || after[0].Content != "edited question" || after[1].ID != messages[1].ID {
			t.Fatalf("rejected edit changed history: %+v, err=%v", after, err)
		}

		recent, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "user", Content: "new question"})
		if err != nil {
			t.Fatal(err)
		}
		var usageBoundary int64
		result, err = svc.HandleEditedChatStream(ctx, session.ID, "allowed-edit", recent.ID, "edited new question", model.ID, "off", false, "", "", AgentCallbacks{
			OnContextUsage: func(usage ContextUsage) error {
				usageBoundary = usage.CompactedUntilSeq
				return nil
			},
		})
		if err != nil || result == nil || result.Answer != "answer" {
			t.Fatalf("edit after boundary: result=%+v, err=%v", result, err)
		}
		after, err = repo.ListAllSessionMessages(ctx, session.ID, -1)
		if err != nil || len(after) != 4 || after[2].ID != recent.ID || after[2].Content != "edited new question" {
			t.Fatalf("edit after boundary did not update the recent message: %+v, err=%v", after, err)
		}
		snapshot, err := repo.GetContextSnapshot(ctx, session.ID)
		if err != nil || snapshot.CompactedUntilSeq != user.Seq || len(snapshot.Checkpoints) != 1 || usageBoundary != user.Seq {
			t.Fatalf("edit after boundary changed checkpoint or usage: %+v, usage boundary=%d, err=%v", snapshot, usageBoundary, err)
		}
	})
}

func TestHandleChatStream_PlanModeSavesOnlyPlanBody(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	planService, err := plansvc.NewPlanService()
	if err != nil {
		t.Fatalf("create plan service failed: %v", err)
	}
	provider := &fakePlanModeProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
	svc.SetPlanService(planService)

	result, err := svc.HandleChatStream(ctx, session.ID, "request-1", "make a plan", "", model.ID, nil, "high", true, "", "", AgentCallbacks{
		OnChunk:         func(string) error { return fmt.Errorf("narration push failed") },
		OnThinkingStart: func(ThinkingEventMeta) error { return nil },
		OnThinkingChunk: func(string, ThinkingEventMeta) error { return nil },
		OnThinkingDone:  func(ThinkingEventMeta) error { return nil },
		OnPlanStart:     func() error { return nil },
		OnPlanChunk:     func(string) error { return nil },
		OnPlanBody:      func(string) error { return fmt.Errorf("plan push failed") },
	})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}
	if result.PlanID == "" {
		t.Fatal("expected plan to be saved")
	}
	if !result.PushFailed || result.PushError != "narration push failed" {
		t.Fatalf("plan push outcome = %+v", result)
	}

	plans, err := planService.GetPlansBySession(session.ID)
	if err != nil {
		t.Fatalf("list plans failed: %v", err)
	}
	if len(plans) != 1 {
		t.Fatalf("expected 1 plan, got %d", len(plans))
	}
	if plans[0].Content != "# Plan\n\nDo it." {
		t.Fatalf("saved plan content = %q", plans[0].Content)
	}
	for _, marker := range []string{"<!-- THINKING:", "<!-- TOOL_CALL:", "<!-- PLAN_START -->", "<!-- PLAN_END -->", "Narration before plan."} {
		if strings.Contains(plans[0].Content, marker) {
			t.Fatalf("saved plan content should not contain %q: %q", marker, plans[0].Content)
		}
	}
	if !strings.Contains(result.Answer, "<!-- THINKING:") || !strings.Contains(result.Answer, "<!-- PLAN_START -->") {
		t.Fatalf("assistant answer should retain history markers, got %q", result.Answer)
	}
}

func TestHandleChatStream_PlanModeDoesNotSavePlanBodyWithoutSubmitTool(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	planService, err := plansvc.NewPlanService()
	if err != nil {
		t.Fatalf("create plan service failed: %v", err)
	}
	provider := &fakePlanTextProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
	svc.SetPlanService(planService)

	result, err := svc.HandleChatStream(ctx, session.ID, "request-1", "make a plan", "", model.ID, nil, "high", true, "", "", AgentCallbacks{
		OnChunk:     func(string) error { return nil },
		OnPlanStart: func() error { return nil },
		OnPlanChunk: func(string) error { return nil },
		OnPlanBody:  func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}
	if result.PlanID != "" {
		t.Fatalf("expected no plan id when submit tool is missing, got %q", result.PlanID)
	}
	if result.PlanBody != "# Plan\n\nDo it." {
		t.Fatalf("plan body = %q", result.PlanBody)
	}

	plans, err := planService.GetPlansBySession(session.ID)
	if err != nil {
		t.Fatalf("list plans failed: %v", err)
	}
	if len(plans) != 0 {
		t.Fatalf("expected 0 saved plans, got %d", len(plans))
	}
}

func TestHandleChatStream_PublishesProvisionalTitleBeforeAsyncUpgrade(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "New Chat")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}

	provider := &earlyTitleProvider{titleStarted: make(chan string, 1), releaseTitle: make(chan struct{})}
	releaseTitle := sync.OnceFunc(func() { close(provider.releaseTitle) })
	defer releaseTitle()
	factory := llmsvc.NewFactory(provider)
	factory.SetTextProtector(func(_ context.Context, _ llmsvc.ModelRuntimeConfig, text string) (string, error) {
		return strings.ReplaceAll(text, "私密", "已保护"), nil
	})
	svc := NewChatService(repo, nil, factory, nil, nil)

	titleGenerated := make(chan string, 2)
	turnDone := make(chan error, 1)
	go func() {
		var provisionalPublished bool
		_, err := svc.HandleChatStream(ctx, session.ID, "request-1", "内部请求", "私密用户消息", model.ID, nil, "off", false, "", "", AgentCallbacks{
			TitlePrefix: "定时：",
			OnTitleGenerated: func(id, title string) {
				if id != session.ID {
					t.Errorf("title event session = %q, want %q", id, session.ID)
				}
				if title == "定时：已保护用户消息" {
					provisionalPublished = true
				}
				titleGenerated <- title
			},
			OnChunk: func(string) error {
				if !provisionalPublished {
					t.Error("main reply started before the provisional title was published")
				}
				return nil
			},
		})
		turnDone <- err
	}()
	select {
	case title := <-titleGenerated:
		if title != "定时：已保护用户消息" {
			t.Fatalf("provisional title = %q", title)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the provisional title")
	}
	select {
	case prompt := <-provider.titleStarted:
		if prompt != "User: 已保护用户消息" {
			t.Fatalf("title model prompt = %q", prompt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("title request did not start")
	}
	select {
	case err := <-turnDone:
		if err != nil {
			t.Fatalf("HandleChatStream failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("chat stream waited for the blocked title request")
	}
	reloaded, err := repo.GetSessionByID(ctx, session.ID)
	if err != nil || reloaded.IsTitleLocked || reloaded.Name != "定时：已保护用户消息" {
		t.Fatalf("unexpected provisional session title: %+v, %v", reloaded, err)
	}

	releaseTitle()
	select {
	case title := <-titleGenerated:
		if title != "定时：已保护标题" {
			t.Fatalf("unexpected title %q", title)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the background title")
	}
	reloaded, err = repo.GetSessionByID(ctx, session.ID)
	if err != nil || !reloaded.IsTitleLocked || reloaded.Name != "定时：已保护标题" {
		t.Fatalf("title was not persisted and locked: %+v, %v", reloaded, err)
	}
}

func TestHandleChatStreamPushesAuthoritativeContextUsageOnly(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "usage-stream")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:        "fake",
		Provider:    llmsvc.ProviderOpenAI,
		BaseURL:     "http://fake",
		APIKey:      "key",
		Model:       "fake-model",
		ContextSize: 100_000,
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	provider := &contextUsageStreamingProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)

	var usages []ContextUsage
	_, err = svc.HandleChatStream(ctx, session.ID, "request-usage-stream", "hello", "", model.ID, nil, "off", false, "", "", AgentCallbacks{
		OnChunk: func(string) error { return nil },
		OnContextUsage: func(usage ContextUsage) error {
			usages = append(usages, usage)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}
	var reported []ContextUsage
	for _, u := range usages {
		if u.Source == "provider-reported" {
			reported = append(reported, u)
		} else if u.Source != "estimated" {
			t.Fatalf("missing usage source: %+v", u)
		}
	}
	if len(reported) != 2 || reported[0].UsedTokens != 20_000 || reported[1].UsedTokens != 45_000 {
		t.Fatalf("wrong input usage: %+v", usages)
	}
	finalUsage, err := svc.GetContextUsage(ctx, session.ID, model.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalUsage.Source != "estimated" || finalUsage.InputBudget <= 0 {
		t.Fatalf("GET must measure the current view read-only: %+v", finalUsage)
	}

}

func TestHandleChatStreamContextUsageDoesNotSpikeFromToolCallOutputTokens(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "usage-no-tool-spike")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(context.Background(), domain.LLMConfig{
		Name:        "fake",
		Provider:    llmsvc.ProviderOpenAI,
		BaseURL:     "http://fake",
		APIKey:      "key",
		Model:       "fake-model",
		ContextSize: 100_000,
	})
	if err != nil {
		t.Fatalf("create model failed: %v", err)
	}
	provider := &contextUsageSpikeProvider{}
	svc := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)

	var usages []ContextUsage
	_, err = svc.HandleChatStream(ctx, session.ID, "request-usage-spike", "hello", "", model.ID, nil, "off", false, "", "", AgentCallbacks{
		OnChunk: func(string) error { return nil },
		OnContextUsage: func(usage ContextUsage) error {
			usages = append(usages, usage)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("HandleChatStream failed: %v", err)
	}
	var reported []ContextUsage
	for _, u := range usages {
		if u.Source == "provider-reported" {
			reported = append(reported, u)
		}
	}
	if len(reported) != 2 || reported[0].UsedTokens != 10_000 || reported[1].UsedTokens != 11_000 {
		t.Fatalf("output tokens must not be counted as input: %+v", usages)
	}

}

func TestRunAgentLoopPreservesThinkingBlocksAcrossToolIterations(t *testing.T) {
	provider := &thinkingToolIterationProvider{}
	agent := NewAgentService(llmsvc.NewFactory(provider), nil, nil)

	answer, err := agent.RunAgentLoop(
		context.Background(),
		llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI},
		"session-1",
		[]llmsvc.ChatMessage{{Role: "user", Content: "inspect"}},
		nil,
		map[string]struct{}{},
		AgentCallbacks{},
		AgentLoopOptions{},
	)
	if err != nil {
		t.Fatalf("RunAgentLoop failed: %v", err)
	}
	if answer != "done" {
		t.Fatalf("answer = %q, want done", answer)
	}
	if provider.secondCallAssistant == nil {
		t.Fatal("expected second model call to include prior assistant message")
	}
	blocks := provider.secondCallAssistant.ThinkingBlocks
	if len(blocks) != 1 {
		t.Fatalf("expected one thinking block, got %d: %+v", len(blocks), blocks)
	}
	if blocks[0].Thinking != "Need a tool." || blocks[0].Signature != "sig-1" {
		t.Fatalf("thinking block was not preserved: %+v", blocks[0])
	}
}

func TestRunAgentLoopPreservesReasoningContentAcrossToolIterations(t *testing.T) {
	provider := &reasoningToolIterationProvider{}
	agent := NewAgentService(llmsvc.NewFactory(provider), nil, nil)

	answer, err := agent.RunAgentLoop(
		context.Background(),
		llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI},
		"session-1",
		[]llmsvc.ChatMessage{{Role: "user", Content: "inspect"}},
		nil,
		map[string]struct{}{},
		AgentCallbacks{},
		AgentLoopOptions{},
	)
	if err != nil {
		t.Fatalf("RunAgentLoop failed: %v", err)
	}
	if answer != "done" {
		t.Fatalf("answer = %q, want done", answer)
	}
	if provider.secondCallAssistant == nil {
		t.Fatal("expected second model call to include prior assistant message")
	}
	if got := provider.secondCallAssistant.ReasoningContent; got != "Need a tool." {
		t.Fatalf("reasoning content was not preserved: %q", got)
	}
}

func TestRunAgentLoopMemoryToolIsSilentAndWrites(t *testing.T) {
	provider := &memoryToolProvider{}
	agent := NewAgentService(llmsvc.NewFactory(provider), nil, nil)
	memoryService := memorysvc.NewService(memorysvc.NewStore(t.TempDir()), memorysvc.NewStaticSettings(memorysvc.DefaultConfig()))
	agent.SetMemoryService(memoryService)
	var started int
	var finished int

	answer, err := agent.RunAgentLoop(
		context.Background(),
		llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI},
		"session-1",
		[]llmsvc.ChatMessage{{Role: "user", Content: "记住我偏好中文"}},
		nil,
		map[string]struct{}{},
		AgentCallbacks{
			OnToolCallStart: func(ApprovalRequest) error {
				started++
				return nil
			},
			OnToolCallResult: func(ToolCallResult) error {
				finished++
				return nil
			},
		},
		AgentLoopOptions{},
	)
	if err != nil {
		t.Fatalf("RunAgentLoop failed: %v", err)
	}
	if answer != "done" {
		t.Fatalf("answer = %q, want done", answer)
	}
	if started != 0 || finished != 0 {
		t.Fatalf("memory tool should be silent, start=%d result=%d", started, finished)
	}
	snapshot, err := memoryService.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot.User.Entries) != 1 || !strings.Contains(snapshot.User.Entries[0], "中文回复") {
		t.Fatalf("memory tool did not write user memory: %#v", snapshot.User.Entries)
	}
	if !provider.sawMemoryTool {
		t.Fatal("provider did not receive memory tool definition")
	}
}

func TestMemoryReviewCollectsEveryTurnAndCanStartEarly(t *testing.T) {
	current := &learningSession{}
	current.addMemoryTurn(learningTurn{goal: "First message"}, 3)
	current.addMemoryTurn(learningTurn{goal: "Second message"}, 3)
	if current.memoryReady {
		t.Fatal("review should wait for the configured interval")
	}
	current.addMemoryTurn(learningTurn{goal: "Third message"}, 3)
	if !current.memoryReady || len(current.memoryTurns) != 3 || current.memoryTurns[0].goal != "First message" {
		t.Fatalf("review should include the entire interval: %#v", current)
	}
	current.addMemoryTurn(learningTurn{}, 0)
	if current.memoryReady || len(current.memoryTurns) != 0 {
		t.Fatal("disabling memory should discard pending review")
	}
	current.addMemoryTurn(learningTurn{goal: "以后用简体中文回复我"}, 3)
	if !current.memoryReady {
		t.Fatal("a durable preference cue should allow an early review")
	}
}

type captureMessagesProvider struct {
	messages []llmsvc.ChatMessage
}

type memoryToolProvider struct {
	calls         int
	sawMemoryTool bool
}

func (p *memoryToolProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	_ []llmsvc.ChatMessage,
	toolDefs []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	p.calls++
	for _, def := range toolDefs {
		if def.Name == "memory__add" {
			p.sawMemoryTool = true
			break
		}
	}
	if p.calls == 1 {
		return &llmsvc.StreamResult{
			Type: llmsvc.StreamResultToolCalls,
			ToolCalls: []llmsvc.ToolCallInfo{{
				ID:        "mem-1",
				Name:      "memory__add",
				Arguments: `{"target":"user","content":"用户偏好中文回复。"}`,
			}},
			AssistantMessage: llmsvc.ChatMessage{
				Role: "assistant",
				ToolCalls: []llmsvc.ToolCallInfo{{
					ID:        "mem-1",
					Name:      "memory__add",
					Arguments: `{"target":"user","content":"用户偏好中文回复。"}`,
				}},
			},
		}, nil
	}
	if callbacks.OnChunk != nil {
		if err := callbacks.OnChunk("done"); err != nil {
			return nil, err
		}
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

func (p *captureMessagesProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	p.messages = append([]llmsvc.ChatMessage{}, messages...)
	if callbacks.OnChunk != nil {
		if err := callbacks.OnChunk("answer"); err != nil {
			return nil, err
		}
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

type fakeThinkingProvider struct{}

func (p *fakeThinkingProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	_ []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	if callbacks.OnThinkingChunk != nil {
		if err := callbacks.OnThinkingChunk("reasoning"); err != nil {
			return nil, err
		}
	}
	if callbacks.OnChunk != nil {
		if err := callbacks.OnChunk("answer"); err != nil {
			return nil, err
		}
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

type thinkingToolIterationProvider struct {
	call                int
	secondCallAssistant *llmsvc.ChatMessage
}

type reasoningToolIterationProvider struct {
	call                int
	secondCallAssistant *llmsvc.ChatMessage
}

type contextUsageStreamingProvider struct {
	call int
}

type contextUsageSpikeProvider struct {
	call int
}

func (p *contextUsageStreamingProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	_ []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	p.call++
	switch p.call {
	case 1:
		return &llmsvc.StreamResult{
			Type:       llmsvc.StreamResultToolCalls,
			TokenUsage: &llmsvc.TokenUsage{InputTokens: 20_000, OutputTokens: 1_000},
			ToolCalls: []llmsvc.ToolCallInfo{{
				ID:        "plan-start-call",
				Name:      constants.PlanStartTool,
				Arguments: `{"note":"` + strings.Repeat("tool payload ", 80) + `"}`,
			}},
			AssistantMessage: llmsvc.ChatMessage{
				Role: "assistant",
				ToolCalls: []llmsvc.ToolCallInfo{{
					ID:        "plan-start-call",
					Name:      constants.PlanStartTool,
					Arguments: `{"note":"` + strings.Repeat("tool payload ", 80) + `"}`,
				}},
			},
		}, nil
	default:
		if callbacks.OnChunk != nil {
			if err := callbacks.OnChunk(strings.Repeat("streamed answer ", 40)); err != nil {
				return nil, err
			}
		}
		return &llmsvc.StreamResult{
			Type:       llmsvc.StreamResultText,
			TokenUsage: &llmsvc.TokenUsage{InputTokens: 45_000, OutputTokens: 5_000},
		}, nil
	}
}

func (p *contextUsageSpikeProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	_ []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	p.call++
	switch p.call {
	case 1:
		return &llmsvc.StreamResult{
			Type:       llmsvc.StreamResultToolCalls,
			TokenUsage: &llmsvc.TokenUsage{InputTokens: 10_000, OutputTokens: 25_000},
			ToolCalls: []llmsvc.ToolCallInfo{{
				ID:        "plan-start-call",
				Name:      constants.PlanStartTool,
				Arguments: `{}`,
			}},
			AssistantMessage: llmsvc.ChatMessage{
				Role: "assistant",
				ToolCalls: []llmsvc.ToolCallInfo{{
					ID:        "plan-start-call",
					Name:      constants.PlanStartTool,
					Arguments: `{}`,
				}},
			},
		}, nil
	default:
		if callbacks.OnChunk != nil {
			if err := callbacks.OnChunk("done"); err != nil {
				return nil, err
			}
		}
		return &llmsvc.StreamResult{
			Type:       llmsvc.StreamResultText,
			TokenUsage: &llmsvc.TokenUsage{InputTokens: 11_000, OutputTokens: 1_000},
		}, nil
	}
}

func (p *reasoningToolIterationProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	p.call++
	switch p.call {
	case 1:
		return &llmsvc.StreamResult{
			Type: llmsvc.StreamResultToolCalls,
			ToolCalls: []llmsvc.ToolCallInfo{{
				ID:        "plan-start-call",
				Name:      constants.PlanStartTool,
				Arguments: "{}",
			}},
			AssistantMessage: llmsvc.ChatMessage{
				Role:             "assistant",
				ReasoningContent: "Need a tool.",
				ToolCalls: []llmsvc.ToolCallInfo{{
					ID:        "plan-start-call",
					Name:      constants.PlanStartTool,
					Arguments: "{}",
				}},
			},
		}, nil
	default:
		for i := len(messages) - 1; i >= 0; i-- {
			if messages[i].Role == "assistant" {
				msg := messages[i]
				p.secondCallAssistant = &msg
				break
			}
		}
		if callbacks.OnChunk != nil {
			if err := callbacks.OnChunk("done"); err != nil {
				return nil, err
			}
		}
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
	}
}

func (p *thinkingToolIterationProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	p.call++
	switch p.call {
	case 1:
		return &llmsvc.StreamResult{
			Type: llmsvc.StreamResultToolCalls,
			ToolCalls: []llmsvc.ToolCallInfo{{
				ID:        "plan-start-call",
				Name:      constants.PlanStartTool,
				Arguments: "{}",
			}},
			AssistantMessage: llmsvc.ChatMessage{
				Role: "assistant",
				ThinkingBlocks: []llmsvc.ThinkingBlockInfo{{
					Thinking:  "Need a tool.",
					Signature: "sig-1",
				}},
				ToolCalls: []llmsvc.ToolCallInfo{{
					ID:        "plan-start-call",
					Name:      constants.PlanStartTool,
					Arguments: "{}",
				}},
			},
		}, nil
	default:
		for i := len(messages) - 1; i >= 0; i-- {
			if messages[i].Role == "assistant" {
				msg := messages[i]
				p.secondCallAssistant = &msg
				break
			}
		}
		if callbacks.OnChunk != nil {
			if err := callbacks.OnChunk("done"); err != nil {
				return nil, err
			}
		}
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
	}
}

type fakePlanModeProvider struct {
	call int
}

func (p *fakePlanModeProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	_ []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	p.call++
	switch p.call {
	case 1:
		if callbacks.OnThinkingChunk != nil {
			if err := callbacks.OnThinkingChunk("narration thought"); err != nil {
				return nil, err
			}
		}
		if callbacks.OnChunk != nil {
			if err := callbacks.OnChunk("Narration before plan."); err != nil {
				return nil, err
			}
		}
		return &llmsvc.StreamResult{
			Type: llmsvc.StreamResultToolCalls,
			ToolCalls: []llmsvc.ToolCallInfo{{
				ID:        "plan-start-call",
				Name:      constants.PlanStartTool,
				Arguments: "{}",
			}},
			AssistantMessage: llmsvc.ChatMessage{
				Role:    "assistant",
				Content: "Narration before plan.",
				ToolCalls: []llmsvc.ToolCallInfo{{
					ID:        "plan-start-call",
					Name:      constants.PlanStartTool,
					Arguments: "{}",
				}},
			},
		}, nil
	default:
		if callbacks.OnThinkingChunk != nil {
			if err := callbacks.OnThinkingChunk("plan thought"); err != nil {
				return nil, err
			}
		}
		if callbacks.OnChunk != nil {
			if err := callbacks.OnChunk("# Plan\n\nDo it."); err != nil {
				return nil, err
			}
		}
		return &llmsvc.StreamResult{
			Type: llmsvc.StreamResultToolCalls,
			ToolCalls: []llmsvc.ToolCallInfo{{
				ID:        "plan-complete-call",
				Name:      constants.PlanCompleteTool,
				Arguments: "{}",
			}},
			AssistantMessage: llmsvc.ChatMessage{
				Role:    "assistant",
				Content: "# Plan\n\nDo it.",
				ToolCalls: []llmsvc.ToolCallInfo{{
					ID:        "plan-complete-call",
					Name:      constants.PlanCompleteTool,
					Arguments: "{}",
				}},
			},
		}, nil
	}
}

type fakePlanTextProvider struct{}

func (p *fakePlanTextProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	if callbacks.OnChunk == nil {
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
	}
	if len(messages) == 0 || !strings.Contains(messages[len(messages)-1].Content, "Plan writing phase started.") {
		if err := callbacks.OnChunk("Narration before plan."); err != nil {
			return nil, err
		}
		return &llmsvc.StreamResult{
			Type: llmsvc.StreamResultToolCalls,
			ToolCalls: []llmsvc.ToolCallInfo{{
				ID:        "plan-start-call",
				Name:      constants.PlanStartTool,
				Arguments: "{}",
			}},
			AssistantMessage: llmsvc.ChatMessage{
				Role:    "assistant",
				Content: "Narration before plan.",
				ToolCalls: []llmsvc.ToolCallInfo{{
					ID:        "plan-start-call",
					Name:      constants.PlanStartTool,
					Arguments: "{}",
				}},
			},
		}, nil
	}
	if err := callbacks.OnChunk("# Plan\n\nDo it."); err != nil {
		return nil, err
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

type earlyTitleProvider struct {
	titleStarted chan string
	releaseTitle chan struct{}
}

func (p *earlyTitleProvider) StreamChatWithTools(
	ctx context.Context,
	_ llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	if len(messages) == 2 && messages[0].Content == titleSystemPrompt {
		p.titleStarted <- messages[1].Content
		select {
		case <-p.releaseTitle:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if callbacks.OnChunk != nil {
			if err := callbacks.OnChunk(`{"title":"私密标题"}`); err != nil {
				return nil, err
			}
		}
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
	}

	if callbacks.OnChunk != nil {
		if err := callbacks.OnChunk("answer"); err != nil {
			return nil, err
		}
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

type stubTitleUpdateStore struct {
	updated bool
	err     error

	mu       sync.Mutex
	calls    int
	lastID   string
	lastName string
	done     chan struct{}
}

func (s *stubTitleUpdateStore) UpdateProvisionalSessionTitle(context.Context, string, string) (bool, error) {
	return s.updated, s.err
}

func (s *stubTitleUpdateStore) UpdateSessionTitle(_ context.Context, id, name string) (bool, error) {
	s.mu.Lock()
	s.calls++
	s.lastID = id
	s.lastName = name
	done := s.done
	s.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		default:
			close(done)
		}
	}
	return s.updated, s.err
}

func (s *stubTitleUpdateStore) snapshot() (calls int, id string, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.lastID, s.lastName
}

func TestReadAttachmentExcerpt_TruncatesLargeText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "long.txt")
	raw := strings.Repeat("x", maxAttachmentExcerptBytes*2)
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}
	text, ok := readAttachmentExcerpt(path, "text/plain", "txt")
	if !ok {
		t.Fatal("expected excerpt to be available")
	}
	if len(text) == 0 || len(text) > maxAttachmentExcerptBytes {
		t.Fatalf("unexpected excerpt length: %d", len(text))
	}
}

func TestReadAttachmentExcerpt_SkipsUnsupportedBinaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.bin")
	if err := os.WriteFile(path, []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}
	_, ok := readAttachmentExcerpt(path, "application/octet-stream", "bin")
	if ok {
		t.Fatal("expected excerpt disabled for unsupported binary files")
	}
}

func TestSystemPrompt_DoesNotRequireLegacyMemoryProtocol(t *testing.T) {
	content := prompts.SystemPrompt()
	if strings.TrimSpace(content) == "" {
		t.Fatal("embedded system prompt is empty")
	}
	memoryTag := "<" + "memory" + ">"
	for _, token := range []string{memoryTag, `End your reply with ` + memoryTag} {
		if strings.Contains(content, token) {
			t.Fatalf("system prompt should not require legacy memory token %q", token)
		}
	}
}

func TestIsInitialSessionName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "", want: true},
		{name: "   ", want: true},
		{name: "New Chat", want: true},
		{name: " New Chat ", want: true},
		{name: "New Session", want: true},
		{name: "新会话", want: true},
		{name: "未命名会话", want: true},
		{name: "我的会话", want: false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.name), func(t *testing.T) {
			if got := isInitialSessionName(tt.name); got != tt.want {
				t.Fatalf("isInitialSessionName(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestMaybeGenerateTitleAsync_TriggersForInitialSessionName(t *testing.T) {
	store := &stubTitleUpdateStore{updated: true, done: make(chan struct{})}
	gen := newTitleGenerator(llmsvc.NewFactory(&fakeTitleProvider{title: `{"title":"自动标题"}`}), store)
	svc := &ChatService{titleGen: gen}

	resultCh := make(chan string, 1)
	svc.maybeGenerateTitleAsync(&domain.Session{ID: "sid-1", Name: " New Chat "}, llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}, "用户消息", "", "", func(sessionID, title string) {
		resultCh <- sessionID + ":" + title
	})

	select {
	case <-store.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for title persistence")
	}

	calls, id, name := store.snapshot()
	if calls != 1 {
		t.Fatalf("UpdateSessionTitle calls = %d, want 1", calls)
	}
	if id != "sid-1" {
		t.Fatalf("persisted session id = %q, want sid-1", id)
	}
	if name != "自动标题" {
		t.Fatalf("persisted title = %q, want 自动标题", name)
	}

	select {
	case got := <-resultCh:
		if got != "sid-1:自动标题" {
			t.Fatalf("unexpected callback payload: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for title callback")
	}
}

func TestMaybeGenerateTitleAsync_AppliesOptionalTitlePrefix(t *testing.T) {
	store := &stubTitleUpdateStore{updated: true, done: make(chan struct{})}
	gen := newTitleGenerator(llmsvc.NewFactory(&fakeTitleProvider{title: `{"title":"自动标题"}`}), store)
	svc := &ChatService{titleGen: gen}

	resultCh := make(chan string, 1)
	svc.maybeGenerateTitleAsync(&domain.Session{ID: "sid-prefix", Name: "New Chat"}, llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}, "用户消息", "定时：", "", func(sessionID, title string) {
		resultCh <- sessionID + ":" + title
	})

	select {
	case <-store.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for title persistence")
	}

	calls, id, name := store.snapshot()
	if calls != 1 {
		t.Fatalf("UpdateSessionTitle calls = %d, want 1", calls)
	}
	if id != "sid-prefix" {
		t.Fatalf("persisted session id = %q, want sid-prefix", id)
	}
	if name != "定时：自动标题" {
		t.Fatalf("persisted title = %q, want 定时：自动标题", name)
	}

	select {
	case got := <-resultCh:
		if got != "sid-prefix:定时：自动标题" {
			t.Fatalf("unexpected callback payload: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for title callback")
	}
}

func TestMaybeGenerateTitleAsync_SkipsWhenPreconditionsFail(t *testing.T) {
	tests := []struct {
		name        string
		session     *domain.Session
		prepare     func(*ChatService, *stubTitleUpdateStore)
		userContent string
	}{
		{
			name:        "locked title",
			session:     &domain.Session{ID: "sid-1", Name: "New Chat", IsTitleLocked: true},
			userContent: "用户消息",
		},
		{
			name:        "generator unavailable",
			session:     &domain.Session{ID: "sid-2", Name: "New Chat"},
			userContent: "用户消息",
		},
		{
			name:        "already attempted",
			session:     &domain.Session{ID: "sid-3", Name: "New Chat"},
			userContent: "用户消息",
			prepare: func(svc *ChatService, _ *stubTitleUpdateStore) {
				svc.titleGen.markAttempted("sid-3")
			},
		},
		{
			name:        "non initial name",
			session:     &domain.Session{ID: "sid-4", Name: "我的会话"},
			userContent: "用户消息",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &stubTitleUpdateStore{updated: true, done: make(chan struct{})}
			svc := &ChatService{titleGen: newTitleGenerator(llmsvc.NewFactory(&fakeTitleProvider{title: `{"title":"自动标题"}`}), store)}
			if tt.name == "generator unavailable" {
				svc.titleGen = nil
			}
			if tt.prepare != nil {
				tt.prepare(svc, store)
			}

			called := make(chan struct{}, 1)
			svc.maybeGenerateTitleAsync(tt.session, llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}, tt.userContent, "", "", func(string, string) {
				called <- struct{}{}
			})

			select {
			case <-called:
				t.Fatalf("callback should not be called for case %q", tt.name)
			default:
			}

			calls, _, _ := store.snapshot()
			if calls != 0 {
				t.Fatalf("UpdateSessionTitle calls = %d, want 0", calls)
			}
		})
	}
}

func TestMaybeGenerateTitleAsync_DoesNotCallbackWhenPersistReturnsFalse(t *testing.T) {
	store := &stubTitleUpdateStore{updated: false, done: make(chan struct{})}
	svc := &ChatService{titleGen: newTitleGenerator(llmsvc.NewFactory(&fakeTitleProvider{title: `{"title":"自动标题"}`}), store)}
	called := make(chan struct{}, 1)

	svc.maybeGenerateTitleAsync(&domain.Session{ID: "sid-6", Name: "New Chat"}, llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}, "用户消息", "", "", func(string, string) {
		called <- struct{}{}
	})

	select {
	case <-store.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for title persistence")
	}
	select {
	case <-called:
		t.Fatal("callback should not be called when persist returns false")
	default:
	}
}

type fakeTitleProvider struct {
	title          string
	err            error
	capturedPrompt string
	calls          int
}

func (p *fakeTitleProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	p.calls++
	if len(messages) > 1 {
		p.capturedPrompt = messages[1].Content
	}
	if p.err != nil {
		return nil, p.err
	}
	if callbacks.OnChunk != nil {
		if err := callbacks.OnChunk(p.title); err != nil {
			return nil, err
		}
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

func TestMaybeGenerateTitleAsync_IgnoresPersistError(t *testing.T) {
	store := &stubTitleUpdateStore{updated: true, err: fmt.Errorf("persist failed"), done: make(chan struct{})}
	svc := &ChatService{titleGen: newTitleGenerator(llmsvc.NewFactory(&fakeTitleProvider{title: `{"title":"自动标题"}`}), store)}
	called := make(chan struct{}, 1)

	svc.maybeGenerateTitleAsync(&domain.Session{ID: "sid-8", Name: "New Chat"}, llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}, "用户消息", "", "", func(string, string) {
		called <- struct{}{}
	})

	select {
	case <-store.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for persist attempt")
	}
	select {
	case <-called:
		t.Fatal("callback should not be called on persist error")
	default:
	}
}

func TestMaybeGenerateTitleAsync_UsesOnlyUserMessageForInitialTitle(t *testing.T) {
	store := &stubTitleUpdateStore{updated: true, done: make(chan struct{})}
	provider := &fakeTitleProvider{title: `{"title":"自动标题"}`}
	svc := &ChatService{titleGen: newTitleGenerator(llmsvc.NewFactory(provider), store)}

	svc.maybeGenerateTitleAsync(&domain.Session{ID: "sid-9", Name: "New Chat"}, llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}, "用户开场", "", "", func(string, string) {})

	select {
	case <-store.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for title persistence")
	}
	if strings.Contains(provider.capturedPrompt, "Assistant:") || strings.Contains(provider.capturedPrompt, "助手回复不应参与标题") {
		t.Fatalf("title prompt should not include assistant answer, got %q", provider.capturedPrompt)
	}
}

func TestDeriveInstantTitle(t *testing.T) {
	for _, tt := range []struct{ name, input, want string }{
		{"Chinese", "  修复桌面会话标题  ", "修复桌面会话标题"},
		{"Chinese truncation", strings.Repeat("中", 23) + "，后续说明", strings.Repeat("中", 23) + "…"},
		{"word boundary", "Investigate the desktop title generator", "Investigate the desktop…"},
		{"exact boundary", "Refactor title generator today", "Refactor title generator…"},
		{"short", "123456789012345678901234", "123456789012345678901234"},
		{"first meaningful line", "\r\n  \t\n  Fix\t desktop  titles  \r\nThe next line", "Fix desktop titles"},
		{"nested markdown prefixes", "###\n > - * # Repair the titles", "Repair the titles"},
		{"quoted attachment only", `@file:"folder/a b.txt" @folder:docs`, ""},
		{"workspace mentions only", `@"folder/a b.txt" @src/main.go`, ""},
		{"attachment before prose", "@file:a.go\n## Fix the title", "Fix the title"},
		{"attachment and prose", "Fix @file:a.go", "Fix @file:a.go"},
		{"attachment expansion", "Uploaded files for this turn:\n1. example.txt\nContent excerpt:", ""},
		{"machine-authored", "\n> [Runtime note: tool finished]\nInternal context", ""},
		{"empty", " \n\t", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := deriveInstantTitle(tt.input); got != tt.want {
				t.Fatalf("deriveInstantTitle(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestParseTitleFromJSON(t *testing.T) {
	for _, tt := range []struct{ name, input, want string }{
		{"JSON", `{"title":"Fix login"}`, "Fix login"},
		{"reasoning and fence", "<think>Think about {the task}</think>\n```json\n{\"title\":\"Fix login\"}\n```", "Fix login"},
		{"plain-text fallback", "<think>Draft</think>\n```\nFix login\n```", "Fix login"},
		{"truncated think", `<think>I could call this Fix login`, ""},
		{"truncated JSON value", `{"title":"foo`, ""},
		{"truncated JSON object", `{"title":"foo"`, ""},
		{"truncated fence", "```json\n{\"title\":\"foo\"}", ""},
		{"partial fence marker", "``", ""},
		{"truncated array", `[ {"title":"foo"}`, ""},
		{"malformed JSON", `{"title":foo}`, ""},
		{"long Latin answer", `{"title":"You can fix the issue by opening the settings and turning off the feature"}`, ""},
		{"long CJK answer", strings.Repeat("中", 41), ""},
		{"punctuated CJK answer", strings.Repeat("中", 21) + "。", ""},
		{"long CJK title", strings.Repeat("中", 24), strings.Repeat("中", 24)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseTitleFromJSON(tt.input); got != tt.want {
				t.Fatalf("parseTitleFromJSON(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestMaybeGenerateTitleAsync_LocksDisplayedTitleAndNeverRetries(t *testing.T) {
	repo := newTestRepo(t)
	for _, tt := range []struct {
		name, input, title string
		generationError    error
		wantCalls          int
	}{
		{"provider error", "user message", "", fmt.Errorf("provider failed"), 1},
		{"empty title", "user message", `{"title":" "}`, nil, 1},
		{"truncated title", "user message", `{"title":"abc`, nil, 1},
		{"identical title", "user message", `{"title":"user message"}`, nil, 1},
		{"empty user text", " ", "", nil, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			session, err := repo.CreateSession(ctx, "New Chat")
			if err != nil {
				t.Fatal(err)
			}
			provider := &fakeTitleProvider{title: tt.title, err: tt.generationError}
			gen := newTitleGenerator(llmsvc.NewFactory(provider), repo)
			svc := &ChatService{titleGen: gen}
			cfg := llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}
			var published []string
			provisionalTitle := gen.applyProvisionalTitle(ctx, session.ID, applyTitlePrefix("定时：", deriveInstantTitle(tt.input)), func(_ string, title string) {
				published = append(published, title)
			})
			want := "New Chat"
			if tt.wantCalls > 0 {
				want = "定时：user message"
				if provisionalTitle != want || len(published) != 1 || published[0] != want {
					t.Fatalf("provisional title = %q, events = %v, want %q", provisionalTitle, published, want)
				}
			}
			callback := func(string, string) { t.Error("unchanged title was published") }
			svc.maybeGenerateTitleAsync(session, cfg, tt.input, "定时：", provisionalTitle, callback)
			provider.err = nil
			provider.title = `{"title":"retry"}`
			svc.maybeGenerateTitleAsync(session, cfg, "later turn", "", provisionalTitle, callback)
			got, err := repo.GetSessionByID(ctx, session.ID)
			if err != nil || got.Name != want || !got.IsTitleLocked || provider.calls != tt.wantCalls {
				t.Fatalf("displayed title = %+v, generation attempts = %d, err = %v", got, provider.calls, err)
			}
		})
	}
}

func TestTitleGenerationSkipsBothStagesOnPrivacyError(t *testing.T) {
	repo := newTestRepo(t)
	ctx := t.Context()
	session, err := repo.CreateSession(ctx, "New Chat")
	if err != nil {
		t.Fatal(err)
	}
	const opener = "private user message"
	provider := &fakeTitleProvider{title: `{"title":"private user message"}`}
	factory := llmsvc.NewFactory(provider)
	factory.SetTextProtector(func(ctx context.Context, _ llmsvc.ModelRuntimeConfig, text string) (string, error) {
		if scope := llmsvc.PrivacyScopeFromContext(ctx); scope.SessionID != session.ID || scope.Source != "title" || text != opener {
			t.Errorf("privacy scope = %+v, input = %q", scope, text)
		}
		return text, fmt.Errorf("privacy processing failed")
	})
	gen := newTitleGenerator(factory, repo)
	svc := &ChatService{titleGen: gen}
	cfg := llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}
	callback := func(string, string) { t.Error("a title was published after privacy processing failed") }
	protectedOpener := gen.protectTitleOpener(llmsvc.WithPrivacyScope(ctx, session.ID, "", "title"), session.ID, cfg, opener)
	provisional := gen.applyProvisionalTitle(ctx, session.ID, deriveInstantTitle(protectedOpener), callback)
	svc.maybeGenerateTitleAsync(session, cfg, protectedOpener, "", provisional, callback)
	got, err := repo.GetSessionByID(ctx, session.ID)
	if err != nil || got.Name != "New Chat" || !got.IsTitleLocked || provider.calls != 0 {
		t.Fatalf("unexpected title after privacy error: %+v, model calls = %d, err = %v", got, provider.calls, err)
	}
}

func TestMaybeGenerateTitleAsync_PreservesUserRenameAfterProvisionalTitle(t *testing.T) {
	repo := newTestRepo(t)
	ctx := t.Context()
	session, err := repo.CreateSession(ctx, "New Chat")
	if err != nil {
		t.Fatal(err)
	}
	provider := &fakeTitleProvider{title: `{"title":"AI 标题"}`}
	gen := newTitleGenerator(llmsvc.NewFactory(provider), repo)
	svc := &ChatService{titleGen: gen}
	provisional := gen.applyProvisionalTitle(ctx, session.ID, "临时标题", nil)
	if provisional != "临时标题" {
		t.Fatalf("provisional title = %q", provisional)
	}
	if err := repo.RenameSessionByUser(ctx, session.ID, "用户标题"); err != nil {
		t.Fatal(err)
	}
	svc.maybeGenerateTitleAsync(session, llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}, "用户开场", "", provisional, func(string, string) {
		t.Error("AI title was published after the user renamed the session")
	})
	got, err := repo.GetSessionByID(ctx, session.ID)
	if err != nil || got.Name != "用户标题" || !got.IsTitleLocked || provider.calls != 1 {
		t.Fatalf("unexpected renamed session: %+v, model calls = %d, err = %v", got, provider.calls, err)
	}
}

func TestIsFirstTitleTurn(t *testing.T) {
	for _, tt := range []struct {
		roles []string
		first bool
	}{
		{[]string{"system", "developer"}, true},
		{[]string{"system", "user"}, true},
		{[]string{"system", "user", "user"}, false},
		{[]string{"assistant", "user"}, false},
		{[]string{"tool", "user"}, false},
	} {
		var messages []llmsvc.ChatMessage
		for _, role := range tt.roles {
			messages = append(messages, llmsvc.ChatMessage{Role: role})
		}
		if got := isFirstTitleTurn(messages); got != tt.first {
			t.Errorf("%v: first turn = %v, want %v", tt.roles, got, tt.first)
		}
	}
}

type storedModelForValidation struct {
	domain.ChatStore
	model domain.LLMConfig
}

func (s storedModelForValidation) GetLLMConfigByID(context.Context, string) (*domain.LLMConfig, error) {
	return &s.model, nil
}

func TestResolveLLMConfigAllowsKeylessPresets(t *testing.T) {
	for _, tt := range []struct {
		preset, key string
		allowed     bool
	}{
		{"opencode-zen", "", true},
		{"opencode-zen", llmsvc.NoAPIKey, true},
		{"kilo", "", true},
		{"opencode-go", "", false},
		{"opencode-go", "test-key", true},
	} {
		cfg := domain.LLMConfig{Name: "test", BaseURL: "https://example.test/v1", Model: "test-model", ProviderPresetID: tt.preset, APIKey: tt.key}
		svc := &ChatService{store: storedModelForValidation{model: cfg}}
		if _, err := svc.ResolveLLMConfig(t.Context(), "test-id"); (err == nil) != tt.allowed {
			t.Errorf("preset %q with key %q: error = %v, allowed = %v", tt.preset, tt.key, err, tt.allowed)
		}
	}
}
