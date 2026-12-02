package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	llm "slimebot/internal/services/llm"
)

func TestSteeringIdentityPersistenceAndSeal(t *testing.T) {
	repo := newTestRepo(t)
	session, err := repo.CreateSession(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	s := NewChatService(repo, nil, nil, nil, nil)
	ctx, finish, err := s.beginTurn(context.Background(), session.ID, "turn-1")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	ctx.Value(turnInboxKey{}).(*turnInbox).open()
	if _, _, err = s.beginTurn(ctx, session.ID, "turn-2"); !errors.Is(err, ErrTurnBusy) {
		t.Fatal("concurrent session turn accepted")
	}
	if _, err = s.Steer(ctx, session.ID, "old", "input-1", "change"); !errors.Is(err, ErrStaleTurn) {
		t.Fatal("stale turn accepted")
	}
	first, err := s.Steer(ctx, session.ID, "turn-1", "input-1", "change")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Steer(ctx, session.ID, "turn-1", "input-1", "change")
	if err != nil || again.MessageID != first.MessageID {
		t.Fatal("retry was not idempotent")
	}
	if _, err = s.Steer(ctx, session.ID, "turn-1", "input-1", "different"); err == nil {
		t.Fatal("changed retry accepted")
	}
	inbox := ctx.Value(turnInboxKey{}).(*turnInbox)
	if items := inbox.drain(true); len(items) != 1 || items[0].Content != "change" {
		t.Fatal(items)
	}
	inbox.drain(true)
	if _, err = s.Steer(ctx, session.ID, "turn-1", "input-2", "late"); !errors.Is(err, ErrStaleTurn) {
		t.Fatal("sealed turn accepted input")
	}
	messages, _, err := repo.ListSessionMessagesPage(ctx, session.ID, 20, nil, nil, nil, nil)
	if err != nil || len(messages) != 1 || messages[0].Content != "change" {
		t.Fatalf("saved messages: %v %v", messages, err)
	}
	finish()
	_, endNext, err := s.beginTurn(ctx, session.ID, "turn-2")
	if err != nil {
		t.Fatal(err)
	}
	defer endNext()
	if _, err = s.Steer(ctx, session.ID, "turn-1", "input-3", "wrong turn"); !errors.Is(err, ErrStaleTurn) {
		t.Fatal("old turn steered new turn")
	}
}

type steeringProvider struct {
	fakeThinkingProvider
	first  func(context.Context, llm.StreamCallbacks) (*llm.StreamResult, error)
	calls  int
	latest []llm.ChatMessage
}

func (p *steeringProvider) StreamChatWithTools(ctx context.Context, _ llm.ModelRuntimeConfig, messages []llm.ChatMessage, _ []llm.ToolDef, cb llm.StreamCallbacks) (*llm.StreamResult, error) {
	p.calls++
	p.latest = append([]llm.ChatMessage{}, messages...)
	if p.calls == 1 {
		return p.first(ctx, cb)
	}
	if cb.OnChunk != nil {
		if err := cb.OnChunk("followed new guidance"); err != nil {
			return nil, err
		}
	}
	return &llm.StreamResult{Type: llm.StreamResultText}, nil
}

func TestSteeringSkipsOutdatedToolsAndContinuesText(t *testing.T) {
	for _, tool := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "tool"}[tool], func(t *testing.T) {
			repo := newTestRepo(t)
			session, _ := repo.CreateSession(context.Background(), "test")
			started, release := make(chan struct{}), make(chan struct{})
			p := &steeringProvider{first: func(ctx context.Context, cb llm.StreamCallbacks) (*llm.StreamResult, error) {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				if tool {
					tc := llm.ToolCallInfo{ID: "outdated", Name: "file_write__write", Arguments: `{"path":"must-not-execute","content":"old direction"}`}
					return &llm.StreamResult{Type: llm.StreamResultToolCalls, ToolCalls: []llm.ToolCallInfo{tc}, AssistantMessage: llm.ChatMessage{Role: "assistant", ToolCalls: []llm.ToolCallInfo{tc}}}, nil
				}
				_ = cb.OnChunk("original thought")
				return &llm.StreamResult{Type: llm.StreamResultText}, nil
			}}
			s := NewChatService(repo, nil, llm.NewFactory(p), nil, nil)
			ctx, end, _ := s.beginTurn(context.Background(), session.ID, "turn")
			defer end()
			ctx.Value(turnInboxKey{}).(*turnInbox).open()
			done := make(chan error, 1)
			var presentation []string
			go func() {
				_, err := s.agent.RunAgentLoop(ctx, llm.ModelRuntimeConfig{Provider: llm.ProviderOpenAI}, session.ID, []llm.ChatMessage{{Role: "user", Content: "original task"}}, nil, map[string]struct{}{}, AgentCallbacks{
					OnChunk: func(text string) error { presentation = append(presentation, text); return nil },
					OnSteeringApplied: func(change SteeringMessage) error {
						presentation = append(presentation, change.MessageID)
						return nil
					},
				}, AgentLoopOptions{steering: ctx.Value(turnInboxKey{}).(*turnInbox)})
				done <- err
			}()
			<-started
			change, err := s.Steer(ctx, session.ID, "turn", "input", "only explain, do not write files")
			if err != nil {
				t.Fatal(err)
			}
			close(release)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("turn did not continue")
			}
			if p.calls != 2 || p.latest[len(p.latest)-1].Content != "only explain, do not write files" {
				t.Fatal("guidance did not reach next request")
			}
			if len(presentation) < 2 || presentation[len(presentation)-2] != change.MessageID || presentation[len(presentation)-1] != "followed new guidance" {
				t.Fatalf("applied guidance and streamed reply order = %q", presentation)
			}
			if tool {
				found := false
				for _, msg := range p.latest {
					if msg.Role == "tool" && strings.Contains(msg.Content, "Skipped") {
						found = true
					}
				}
				if !found {
					t.Fatal("outdated tool was not resolved before new user input")
				}
			}
		})
	}
}

func TestRunTurnPersistsAppliedSteeringOrder(t *testing.T) {
	for _, stop := range []bool{false, true} {
		name := "completed"
		if stop {
			name = "stopped"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			repo := newTestRepo(t)
			req := turnTestRequest(t, repo)
			var service *ChatService
			var accepted []SteeringMessage
			provider := &steeringProvider{first: func(ctx context.Context, cb llm.StreamCallbacks) (*llm.StreamResult, error) {
				if err := cb.OnChunk("Earlier progress."); err != nil {
					return nil, err
				}
				for index, content := range []string{"Check the tests.", "Start with the fast ones."} {
					change, err := service.Steer(ctx, req.SessionID, req.RequestID, fmt.Sprint(index), content)
					if err != nil {
						return nil, err
					}
					accepted = append(accepted, change)
				}
				return &llm.StreamResult{Type: llm.StreamResultText}, nil
			}}
			service = NewChatService(repo, nil, llm.NewFactory(provider), nil, nil)
			var timeline []string
			result, err := service.RunTurn(ctx, req, AgentCallbacks{
				OnChunk: func(chunk string) error {
					timeline = append(timeline, chunk)
					return nil
				},
				OnSteeringApplied: func(change SteeringMessage) error {
					timeline = append(timeline, change.MessageID)
					if stop && change.MessageID == accepted[1].MessageID {
						cancel()
					}
					return nil
				},
			})
			if err != nil || result.IsInterrupted != stop || len(accepted) != 2 {
				t.Fatalf("turn result = %+v, accepted = %+v, err = %v", result, accepted, err)
			}
			first, second := accepted[0], accepted[1]
			wantEvents := []string{"Earlier progress.", first.MessageID, second.MessageID}
			wantAnswer := "Earlier progress." + fmt.Sprintf(steeringMarkerFmt, first.MessageID) + fmt.Sprintf(steeringMarkerFmt, second.MessageID)
			if !stop {
				wantEvents = append(wantEvents, "followed new guidance")
				wantAnswer += "followed new guidance"
			}
			if !slices.Equal(timeline, wantEvents) || result.Answer != strings.TrimSpace(wantAnswer) {
				t.Fatalf("stream events = %q, answer = %q", timeline, result.Answer)
			}
			messages, err := repo.ListAllSessionMessages(context.Background(), req.SessionID, -1)
			if err != nil || len(messages) != 4 || messages[1].ID != first.MessageID || messages[2].ID != second.MessageID || messages[3].Content != result.Answer {
				t.Fatalf("saved messages = %+v, err = %v", messages, err)
			}

			req.RequestID += "-next"
			req.Content = "Next question."
			if _, err := service.RunTurn(context.Background(), req, AgentCallbacks{}); err != nil {
				t.Fatal(err)
			}
			var userInputs []string
			for _, message := range provider.latest {
				if message.Role == "user" {
					userInputs = append(userInputs, message.Content)
				}
			}
			if want := []string{"inspect todos", first.Content, second.Content, req.Content}; !slices.Equal(userInputs, want) {
				t.Fatalf("next turn user inputs = %q, want %q", userInputs, want)
			}
		})
	}
}

func TestSteeringInterruptsApprovalWait(t *testing.T) {
	s := NewChatService(newTestRepo(t), nil, nil, nil, nil)
	ctx, end, _ := s.beginTurn(context.Background(), "session", "turn")
	defer end()
	inbox := ctx.Value(turnInboxKey{}).(*turnInbox)
	waiting, cancel := inbox.approvalContext(ctx)
	defer cancel()
	inbox.mu.Lock()
	close(inbox.changed)
	inbox.pending = append(inbox.pending, SteeringMessage{Content: "change"})
	inbox.mu.Unlock()
	select {
	case <-waiting.Done():
	case <-time.After(time.Second):
		t.Fatal("approval was left waiting on superseded action")
	}
}
