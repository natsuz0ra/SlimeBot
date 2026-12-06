package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	llmsvc "slimebot/internal/services/llm"
	memorysvc "slimebot/internal/services/memory"
	skillsvc "slimebot/internal/services/skill"
)

type learningProviderFunc func(context.Context, llmsvc.ModelRuntimeConfig, []llmsvc.ChatMessage, []llmsvc.ToolDef, llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error)

func (f learningProviderFunc) StreamChatWithTools(ctx context.Context, cfg llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, tools []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	return f(ctx, cfg, messages, tools, cb)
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
	if err := service.reviewMemoryBatch(ctx, repo, session.ID, turns); err != nil {
		t.Fatal(err)
	}
	snapshot, err := profile.Snapshot(ctx)
	if err != nil || len(snapshot.User.Entries) != 1 || snapshot.User.Entries[0] != updated {
		t.Fatalf("review stored incorrect profile: %#v %v", snapshot.User.Entries, err)
	}
}
