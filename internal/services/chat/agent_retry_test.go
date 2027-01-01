package chat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/services/anthropic"
	"slimebot/internal/services/gemini"
	llmsvc "slimebot/internal/services/llm"
	"slimebot/internal/services/openai"
	"slimebot/internal/services/privacy"
)

type modelRetryProvider func([]llmsvc.ChatMessage, llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error)

func (p modelRetryProvider) StreamChatWithTools(_ context.Context, _ llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, _ []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	return p(messages, cb)
}

func runModelRetryTurn(ctx context.Context, agent *AgentService, cfg llmsvc.ModelRuntimeConfig, cb AgentCallbacks, opts AgentLoopOptions) (string, error) {
	return agent.RunAgentLoop(ctx, cfg, "retry-session", []llmsvc.ChatMessage{{Role: "user", Content: "hello"}}, nil, nil, cb, opts)
}

func TestAgentRecoversAfterUnresolvedToolPlaceholder(t *testing.T) {
	ctx := t.Context()
	protection := privacy.NewService(newTestRepo(t), t.TempDir())
	t.Cleanup(protection.Close)
	config := privacy.DefaultConfig()
	config.Enabled = true
	if err := protection.Update(ctx, config); err != nil {
		t.Fatal(err)
	}
	const unknown = "{{SB_PASSWORD_0123456789abcdef0123456789abcdef}}"
	rounds := 0
	provider := modelRetryProvider(func(messages []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		rounds++
		if rounds == 1 {
			return &llmsvc.StreamResult{Type: llmsvc.StreamResultToolCalls, ToolCalls: []llmsvc.ToolCallInfo{
				{ID: "bad", Name: "exec", Arguments: `{"command":"` + unknown + `"}`},
			}}, nil
		}
		last := messages[len(messages)-1]
		if last.Role != "tool" || last.ToolCallID != "bad" || !strings.Contains(last.Content, "privacy placeholder") {
			t.Fatalf("expected corrective tool result, got %+v", last)
		}
		if calls := messages[len(messages)-2].ToolCalls; len(calls) != 1 || calls[0].Arguments != "{}" {
			t.Fatal("invalid arguments replayed")
		}
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, cb.OnChunk("continued")
	})
	factory := llmsvc.NewFactory(protection.Wrap(provider))
	factory.SetPrivacyTurnHook(protection.BeginTurn)
	answer, err := runModelRetryTurn(ctx, NewAgentService(factory, nil, nil), llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI}, AgentCallbacks{
		OnToolCallStart: func(ApprovalRequest) error { t.Fatal("rejected command reached approval"); return nil },
	}, AgentLoopOptions{})
	if err != nil || rounds != 2 || answer != "continued" {
		t.Fatalf("answer=%q rounds=%d err=%v", answer, rounds, err)
	}
}

func TestAgentModelRetrySuccessAndExhaustion(t *testing.T) {
	for _, tt := range []struct {
		name     string
		retries  int
		succeeds bool
	}{
		{"succeeds on third retry", 3, true},
		{"exhausts all retries", llmsvc.DefaultMaxModelRetries, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls, prepares int
			var firstWire []llmsvc.ChatMessage
			failure := &llmsvc.RetryableStatusError{StatusCode: 429}
			provider := modelRetryProvider(func(messages []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
				calls++
				if calls == 1 {
					firstWire = messages
				} else if !reflect.DeepEqual(firstWire, messages) {
					t.Fatalf("retry changed the wire messages: %+v", messages)
				}
				if tt.succeeds && calls == tt.retries+1 {
					return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, cb.OnChunk("ok")
				}
				return nil, failure
			})
			agent := NewAgentService(llmsvc.NewFactory(provider), nil, nil)
			var waits []time.Duration
			agent.modelRetryWait = func(_ context.Context, delay time.Duration) error {
				waits = append(waits, delay)
				return nil
			}
			var events []ModelRetryEvent
			answer, err := runModelRetryTurn(context.Background(), agent, llmsvc.ModelRuntimeConfig{}, AgentCallbacks{
				OnModelRetry: func(event ModelRetryEvent) error {
					if len(waits) != len(events) {
						t.Fatal("retry notice was emitted after waiting")
					}
					events = append(events, event)
					return nil
				},
			}, AgentLoopOptions{PrepareWireMessages: func(messages []llmsvc.ChatMessage) []llmsvc.ChatMessage {
				prepares++
				return messages
			}})
			if tt.succeeds {
				if err != nil || answer != "ok" {
					t.Fatalf("turn = (%q, %v)", answer, err)
				}
			} else if !errors.Is(err, failure) {
				t.Fatalf("expected the original model error, got %v", err)
			}
			if calls != tt.retries+1 || len(events) != tt.retries || len(waits) != tt.retries || prepares != 1 {
				t.Fatalf("calls=%d events=%d waits=%d preparations=%d", calls, len(events), len(waits), prepares)
			}
			for i, event := range events {
				if event.Attempt != i+1 || event.MaxAttempts != llmsvc.DefaultMaxModelRetries || event.DelayMs != waits[i].Milliseconds() ||
					event.StatusCode != 429 || event.Reason != "HTTP 429 Rate Limit" {
					t.Errorf("retry event %d = %+v", i+1, event)
				}
				if _, err := time.Parse(time.RFC3339Nano, event.NextRetryAt); err != nil {
					t.Errorf("invalid retry timestamp: %v", err)
				}
			}
		})
	}
}

func TestAgentModelRetryRollsBackPartialOutput(t *testing.T) {
	for _, tt := range []struct {
		name     string
		emit     func(llmsvc.StreamCallbacks) error
		text     int
		thinking bool
	}{
		{"text", func(cb llmsvc.StreamCallbacks) error { return cb.OnChunk("文😀") }, 3, false},
		{"thinking", func(cb llmsvc.StreamCallbacks) error { return cb.OnThinkingChunk("partial") }, 0, true},
		{"thinking and text", func(cb llmsvc.StreamCallbacks) error {
			if err := cb.OnThinkingChunk("partial"); err != nil {
				return err
			}
			return cb.OnChunk("文😀")
		}, 3, true},
		{"tool delta", func(cb llmsvc.StreamCallbacks) error { cb.OnToolCallDelta(); return nil }, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls, starts, finishes, tools int
			agent := NewAgentService(llmsvc.NewFactory(modelRetryProvider(func(_ []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
				calls++
				if calls <= llmsvc.DefaultMaxModelRetries {
					if err := tt.emit(cb); err != nil {
						return nil, err
					}
					return nil, io.ErrUnexpectedEOF
				}
				if err := cb.OnThinkingChunk("new thought"); err != nil {
					return nil, err
				}
				return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, cb.OnChunk("replacement")
			})), nil, nil)
			agent.modelRetryWait = func(context.Context, time.Duration) error { return nil }
			var events []ModelRetryEvent
			answer, err := runModelRetryTurn(context.Background(), agent, llmsvc.ModelRuntimeConfig{}, AgentCallbacks{
				OnThinkingStart: func(ThinkingEventMeta) error { starts++; return nil },
				OnThinkingDone:  func(ThinkingEventMeta) error { finishes++; return nil },
				OnToolCallStart: func(ApprovalRequest) error { tools++; return nil },
				OnModelRetry: func(event ModelRetryEvent) error {
					events = append(events, event)
					return nil
				},
			}, AgentLoopOptions{})
			if err != nil || answer != "replacement" || calls != 6 || len(events) != 5 || tools != 0 {
				t.Fatalf("answer=%q err=%v calls=%d events=%+v tools=%d", answer, err, calls, events, tools)
			}
			for i, event := range events {
				want := ModelRetryRollback{ResetStream: true, DiscardTextUTF16: tt.text, DiscardThinking: tt.thinking}
				if event.Attempt != i+1 || event.ModelRetryRollback != want {
					t.Errorf("retry %d = %+v, want %+v", i+1, event, want)
				}
			}
			wantStarts, wantFinishes := 1, 1
			if tt.thinking {
				wantStarts += len(events)
				if tt.text > 0 {
					wantFinishes += len(events)
				}
			}
			if starts != wantStarts || finishes != wantFinishes {
				t.Fatalf("thinking starts=%d finishes=%d, want %d/%d", starts, finishes, wantStarts, wantFinishes)
			}
		})
	}
}

func TestAgentModelRetryLeavesNonRetryablePartialOutputAlone(t *testing.T) {
	for _, err := range []error{context.Canceled, errors.New("invalid API key")} {
		t.Run(err.Error(), func(t *testing.T) {
			agent := NewAgentService(llmsvc.NewFactory(modelRetryProvider(func(_ []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
				if err := cb.OnChunk("partial"); err != nil {
					return nil, err
				}
				return nil, err
			})), nil, nil)
			_, runErr := runModelRetryTurn(context.Background(), agent, llmsvc.ModelRuntimeConfig{}, AgentCallbacks{
				OnModelRetry: func(ModelRetryEvent) error { t.Fatal("unexpected retry"); return nil },
			}, AgentLoopOptions{})
			if !errors.Is(runErr, err) {
				t.Fatalf("got %v, want %v", runErr, err)
			}
		})
	}
}

func TestAgentModelRetryCancelsDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls int
	agent := NewAgentService(llmsvc.NewFactory(modelRetryProvider(func(_ []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		calls++
		if err := cb.OnChunk("partial"); err != nil {
			return nil, err
		}
		return nil, &llmsvc.RetryableStatusError{StatusCode: 503, RetryAfter: "60"}
	})), nil, nil)
	notice := make(chan ModelRetryEvent, 1)
	done := make(chan error, 1)
	go func() {
		_, err := runModelRetryTurn(ctx, agent, llmsvc.ModelRuntimeConfig{}, AgentCallbacks{
			OnModelRetry: func(event ModelRetryEvent) error { notice <- event; return nil },
		}, AgentLoopOptions{})
		done <- err
	}()
	select {
	case event := <-notice:
		if event.DelayMs != 60_000 || !event.ResetStream || event.DiscardTextUTF16 != 7 {
			t.Fatalf("unexpected retry notice: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("retry notice did not arrive")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("canceled run made %d calls and returned %v", calls, err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not interrupt the backoff")
	}
}

func TestAgentModelRetryUsesHTTPStatusAndRetryAfterAcrossProviders(t *testing.T) {
	for name, provider := range map[string]llmsvc.Provider{
		llmsvc.ProviderOpenAI: openai.NewOpenAIClient(), llmsvc.ProviderAnthropic: anthropic.NewAnthropicClient(),
		llmsvc.ProviderGemini: gemini.NewGeminiClient(),
	} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Retry-After", "4")
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, "<html>upstream error body</html>")
			}))
			defer server.Close()
			factory := llmsvc.NewFactory(nil)
			factory.Register(name, provider)
			agent := NewAgentService(factory, nil, nil)
			stop := errors.New("skip waiting in test")
			agent.modelRetryWait = func(context.Context, time.Duration) error { return stop }
			var retry ModelRetryEvent
			_, err := runModelRetryTurn(context.Background(), agent, llmsvc.ModelRuntimeConfig{Provider: name, BaseURL: server.URL, APIKey: "test", Model: "test"}, AgentCallbacks{
				OnModelRetry: func(event ModelRetryEvent) error { retry = event; return nil },
			}, AgentLoopOptions{})
			if requests.Load() != 1 || !errors.Is(err, stop) || retry.StatusCode != 503 || retry.DelayMs != 4000 || retry.Reason != "HTTP 503 Service Unavailable" {
				t.Fatalf("requests=%d retry=%+v err=%v", requests.Load(), retry, err)
			}
		})
	}
}
