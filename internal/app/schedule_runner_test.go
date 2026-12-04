package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/platforms"
	"slimebot/internal/repositories"
	chatsvc "slimebot/internal/services/chat"
	llmsvc "slimebot/internal/services/llm"
	schedulesvc "slimebot/internal/services/schedule"
)

type scheduledRunnerProvider struct{ answer string }

func (p *scheduledRunnerProvider) StreamChatWithTools(
	_ context.Context,
	_ llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	if len(messages) > 0 && strings.Contains(messages[0].Content, "concise title generator") {
		if callbacks.OnChunk != nil {
			if err := callbacks.OnChunk(`{"title":"任务摘要"}`); err != nil {
				return nil, err
			}
		}
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
	}
	if callbacks.OnChunk != nil {
		answer := p.answer
		if answer == "" {
			answer = "scheduled answer"
		}
		if err := callbacks.OnChunk(answer); err != nil {
			return nil, err
		}
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

type scheduledDeliverFunc func(context.Context, platforms.ProactiveSendRequest) (string, error)

func (f scheduledDeliverFunc) SendProactive(ctx context.Context, req platforms.ProactiveSendRequest) (string, error) {
	return f(ctx, req)
}

func TestScheduledRunPersistsDeliveryWithoutChangingExecutionStatus(t *testing.T) {
	ctx := t.Context()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "scheduled_delivery_history"))
	t.Cleanup(func() { _ = repo.Close() })
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{Name: "fake", Provider: llmsvc.ProviderOpenAI, BaseURL: "http://fake", APIKey: "key", Model: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	source, err := repo.CreatePlatformSession(ctx, "origin-route", "qqbot", "Source")
	if err != nil {
		t.Fatal(err)
	}
	origin := domain.ScheduledTaskDeliveryOrigin{Platform: "qqbot", ConfigID: "bot-config", ChatID: "c2c:compound:id", ThreadID: "source-thread"}
	if err := repo.UpdatePlatformSessionRoute(ctx, source.SessionID, origin); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, answer, target, status, text string
		success                            bool
	}{
		{"silent", "  <!-- PLAN_START -->\n[SILENT]\n<!-- PLAN_END -->  ", "origin", "skipped_silent", "", true},
		{"delivery failed", "  <!-- PLAN_START -->\nReport\n<!-- PLAN_END -->  ", "origin", "failed", "**Reminder**\n\nReport", true},
		{"local", "Report", "local", "", "", true},
		{"execution failed", "", "qqbot:c2c:compound:id", "delivered", "**[Scheduled Task Failed] Reminder**\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := schedulesvc.NewService(repo, nil, schedulesvc.Options{
				KnownPlatform: platforms.IsKnownPlatform, PlatformSessionLookup: repo.GetPlatformSessionBySessionID,
			})
			chat := chatsvc.NewChatService(repo, repo, llmsvc.NewFactory(&scheduledRunnerProvider{answer: tc.answer}), nil, nil)
			calls := 0
			service.SetRunner(scheduleChatRunner{core: &Core{Repo: repo, ChatService: chat, ScheduleService: service},
				deliverer: scheduledDeliverFunc(func(ctx context.Context, req platforms.ProactiveSendRequest) (string, error) {
					calls++
					deadline, bounded := ctx.Deadline()
					if req.Platform != "qqbot" || req.ChatID != origin.ChatID || !bounded || time.Until(deadline) > 30*time.Second {
						t.Fatalf("send = %+v, deadline %v", req, deadline)
					}
					if tc.target == "origin" && (req.ConfigID != origin.ConfigID || req.ThreadID != "override-thread") {
						t.Fatalf("origin = %+v", req)
					}
					if !strings.HasPrefix(req.Text, tc.text) {
						t.Fatalf("delivery text = %q, want prefix %q", req.Text, tc.text)
					}
					if tc.status == "failed" {
						return "qqbot:" + req.ChatID, platforms.ProactiveSendError{Message: "Platform disconnected."}
					}
					return "qqbot:" + req.ChatID, nil
				}),
			})
			modelID := model.ID
			if !tc.success {
				modelID = "missing-model"
			}
			task, err := service.Create(ctx, schedulesvc.CreateInput{
				Name: "Reminder", Prompt: "Check for changes", SessionID: source.SessionID, ModelConfigID: modelID,
				DeliveryTarget: tc.target, DeliveryThreadID: "override-thread",
				Schedule: domain.ScheduleSpec{Kind: domain.ScheduleKindOnce, RunAt: time.Now().Add(time.Hour)},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.Trigger(ctx, task.ID); err != nil {
				t.Fatal(err)
			}
			if err := service.RunDue(ctx); err != nil {
				t.Fatal(err)
			}
			page, err := service.ListRuns(ctx, task.ID, "", 1, 0)
			if err != nil || len(page.Runs) != 1 {
				t.Fatalf("run history = %+v, %v", page, err)
			}
			run := page.Runs[0]
			wantStatus, wantCalls := "ok", 0
			if !tc.success {
				wantStatus = "error"
			}
			if tc.text != "" {
				wantCalls = 1
			}
			if run.Status != wantStatus || run.DeliveryStatus != tc.status || calls != wantCalls {
				t.Fatalf("run = %+v, sends = %d", run, calls)
			}
			if strings.Contains(run.Answer, "<!--") || tc.status == "failed" && (run.DeliveryError != "Platform disconnected." || run.DeliveryResolvedTarget != "qqbot:"+origin.ChatID) {
				t.Fatalf("invalid delivery record = %+v", run)
			}
		})
	}
}

func TestScheduledDeliveryRetriesTransientFailureOnce(t *testing.T) {
	attempts := 0
	runner := scheduleChatRunner{deliverer: scheduledDeliverFunc(func(ctx context.Context, req platforms.ProactiveSendRequest) (string, error) {
		attempts++
		if ctx.Err() != nil || req.Text != "**Empty report**\n\nTask completed with no output." || req.ChatID != "19:room@thread.tacv2" {
			t.Fatalf("attempt %d = %+v, %v", attempts, req, ctx.Err())
		}
		if attempts == 1 {
			return "teams:" + req.ChatID, platforms.ProactiveSendError{Message: "Retry later.", Transient: true}
		}
		return "", platforms.ProactiveSendError{Message: "Still unavailable.", Transient: true}
	})}
	result := schedulesvc.RunResult{Success: true}
	runner.deliverResult(t.Context(), domain.ScheduledTask{Name: "Empty report", DeliveryTarget: "teams:19:room@thread.tacv2"}, &result)
	if attempts != 2 || !result.Success || result.DeliveryStatus != "failed" || result.DeliveryError != "Still unavailable." || result.DeliveryResolvedTarget != "teams:19:room@thread.tacv2" {
		t.Fatalf("attempts = %d, result = %+v", attempts, result)
	}
}

func TestScheduleChatRunnerCreatesIsolatedTaskExecution(t *testing.T) {
	db := repositories.NewSQLiteDBTest(t, "app_schedule_runner_new_session")
	repo := repositories.New(db)
	ctx := context.Background()
	sourceSession, err := repo.CreateSession(ctx, "来源会话", "/tmp")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{
		Name:     "fake",
		Provider: llmsvc.ProviderOpenAI,
		BaseURL:  "http://fake",
		APIKey:   "key",
		Model:    "fake-model",
	})
	if err != nil {
		t.Fatalf("CreateLLMConfig failed: %v", err)
	}
	chatService := chatsvc.NewChatService(repo, repo, llmsvc.NewFactory(&scheduledRunnerProvider{}), nil, nil)
	core := &Core{Repo: repo, ChatService: chatService}
	task := domain.ScheduledTask{
		ID:            "task-1",
		Name:          "每日摘要",
		Prompt:        "总结今天的项目状态",
		SessionID:     sourceSession.ID,
		ModelConfigID: model.ID,
		ThinkingLevel: "off",
	}

	result := scheduleChatRunner{core: core}.RunScheduledTask(ctx, task)
	if !result.Success {
		t.Fatalf("RunScheduledTask failed: %s", result.Error)
	}
	if result.SessionID == "" {
		t.Fatal("RunScheduledTask should return the new session ID")
	}
	if result.SessionID == sourceSession.ID {
		t.Fatalf("scheduled run used source session %q; want a new session", sourceSession.ID)
	}

	sourceMessages, _, err := repo.ListSessionMessagesPage(ctx, sourceSession.ID, 10, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("ListSessionMessagesPage(source) failed: %v", err)
	}
	if len(sourceMessages) != 0 {
		t.Fatalf("source session messages = %d, want 0", len(sourceMessages))
	}

	runMessages, _, err := repo.ListSessionMessagesPage(ctx, result.SessionID, 10, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("ListSessionMessagesPage(run) failed: %v", err)
	}
	if len(runMessages) != 2 {
		t.Fatalf("new session messages = %d, want 2", len(runMessages))
	}
	if runMessages[0].Role != "user" || runMessages[0].Content != task.Prompt {
		t.Fatalf("stored scheduled user message = (%s, %q), want display content", runMessages[0].Role, runMessages[0].Content)
	}
	if !runMessages[0].CreatedAt.Equal(result.StartedAt) {
		t.Fatalf("stored scheduled user time = %v, want %v", runMessages[0].CreatedAt, result.StartedAt)
	}
	if runMessages[1].Role != "assistant" || runMessages[1].Content != "scheduled answer" {
		t.Fatalf("stored scheduled assistant message = (%s, %q), want scheduled answer", runMessages[1].Role, runMessages[1].Content)
	}
	if result.RequestID == "" || runMessages[1].RequestID != result.RequestID {
		t.Fatalf("scheduled assistant request = %q, run request = %q", runMessages[1].RequestID, result.RequestID)
	}

	execution, err := repo.GetSessionByID(ctx, result.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if execution.Kind != domain.SessionKindTaskRun || execution.Name != task.Name || !execution.IsTitleLocked || execution.WorkingDirectory != "/tmp" {
		t.Fatalf("execution context: %+v", execution)
	}
	chats, err := repo.ListSessions(ctx, 100, 0, "")
	if err != nil || len(chats) != 1 || chats[0].ID != sourceSession.ID {
		t.Fatalf("ordinary chats polluted: %+v, %v", chats, err)
	}
	hits, err := repo.SearchChats(ctx, "scheduled answer", "all", 30, 0)
	if err != nil || len(hits) != 0 {
		t.Fatalf("task execution appears in chat search: %+v, %v", hits, err)
	}
	task.SessionID = ""
	task.WorkingDirectory = t.TempDir()
	next := scheduleChatRunner{core: core}.RunScheduledTask(ctx, task)
	if !next.Success || next.SessionID == result.SessionID {
		t.Fatalf("executions share a context: %+v", next)
	}
	independent, err := repo.GetSessionByID(ctx, next.SessionID)
	if err != nil || independent.WorkingDirectory != task.WorkingDirectory || independent.Kind != domain.SessionKindTaskRun {
		t.Fatalf("independent task context: %+v, %v", independent, err)
	}
}
