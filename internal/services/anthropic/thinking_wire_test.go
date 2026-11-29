package anthropic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"slimebot/internal/services/llm"
)

func finishMessages(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
}

func TestMessagesThinkingWire(t *testing.T) {
	for _, tc := range []struct {
		model, level, mode, effort string
		budget                     int
		display                    bool
	}{
		{"claude-haiku-4-5", "high", "enabled", "", 24000, false},
		{"claude-opus-4-6", "xhigh", "adaptive", "max", 0, true},
		{"claude-opus-4-7", "xhigh", "adaptive", "xhigh", 0, true},
		{"claude-sonnet-5-5", "off", "between_tools", "", 0, false},
		{"claude-opus-5-5", "off", "", "low", 0, false},
		{"deepseek-v4-pro", "low", "enabled", "low", 4096, false},
		{"glm-5.3", "off", "adaptive", "low", 0, false},
		{"minimax-m3.1-flash", "xhigh", "enabled", "xhigh", 32000, false},
		{"gemini-3.5-flash", "max", "adaptive", "high", 0, false},
		{"gpt-4o", "high", "", "", 0, false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				var wantThinking, wantOutput map[string]any
				if tc.mode != "" {
					wantThinking = map[string]any{"type": tc.mode}
				}
				if tc.budget > 0 {
					wantThinking["budget_tokens"] = float64(tc.budget)
				}
				if tc.display {
					wantThinking["display"] = "summarized"
				}
				if tc.effort != "" {
					wantOutput = map[string]any{"effort": tc.effort}
				}
				thinking, _ := body["thinking"].(map[string]any)
				output, _ := body["output_config"].(map[string]any)
				if !reflect.DeepEqual(thinking, wantThinking) || !reflect.DeepEqual(output, wantOutput) || body["max_tokens"] != float64(max(512, tc.budget+1)) {
					t.Errorf("unexpected wire request: %v", body)
				}
				finishMessages(w)
			}))
			defer s.Close()
			cfg := llm.ModelRuntimeConfig{BaseURL: s.URL, APIKey: "local-test-key", Model: tc.model, ThinkingLevel: tc.level, MaxOutputTokens: 512, ContextSize: 100000}
			if _, err := NewAnthropicClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMessagesLearnsThinkingRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, level, message string
		before, after        map[string]any
	}{
		{"display", "high", "thinking.adaptive.display: Extra inputs are not permitted", map[string]any{"type": "adaptive", "display": "summarized"}, map[string]any{"type": "adaptive"}},
		{"off", "off", "thinking.type disabled is not supported", map[string]any{"type": "disabled"}, map[string]any{"type": "adaptive", "display": "summarized"}},
		{"between tools", "off", "Use thinking.type between_tools instead of disabled", map[string]any{"type": "disabled"}, map[string]any{"type": "between_tools"}},
		{"enabled", "off", "thinking.type must be enabled", map[string]any{"type": "disabled"}, map[string]any{"type": "enabled", "budget_tokens": float64(1024)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if calls == 1 {
					if !reflect.DeepEqual(body["thinking"], tc.before) {
						t.Errorf("initial thinking = %v", body)
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(422)
					fmt.Fprintf(w, `{"error":{"type":"invalid_request_error","message":%q}}`, tc.message)
					return
				}
				if !reflect.DeepEqual(body["thinking"], tc.after) || tc.name == "enabled" && body["max_tokens"] != float64(1025) {
					t.Errorf("recovered request = %v", body)
				}
				finishMessages(w)
			}))
			defer s.Close()
			cfg := llm.ModelRuntimeConfig{BaseURL: s.URL, APIKey: "local-test-key", Model: "claude-sonnet-5", ThinkingLevel: tc.level, MaxOutputTokens: 512}
			for _, want := range []int{2, 3} {
				if _, err := NewAnthropicClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{}); err != nil || calls != want {
					t.Fatalf("calls=%d want %d, error %v", calls, want, err)
				}
			}
		})
	}
}

func TestMessagesDeepSeekToolReasoningReplayGuard(t *testing.T) {
	messages := []llm.ChatMessage{
		{Role: "user", Content: "hi"},
		{Role: "assistant", ToolCalls: []llm.ToolCallInfo{{ID: "call", Name: "tool", Arguments: "{}"}}, ThinkingBlocks: []llm.ThinkingBlockInfo{{RedactedData: "sealed"}}},
		{Role: "tool", ToolCallID: "call", Content: "result"},
		{Role: "assistant", Content: "done"},
	}
	_, wire := buildAnthropicMessages(messages, true)
	raw, err := json.Marshal(wire)
	if err != nil || strings.Contains(string(raw), "redacted_thinking") || strings.Count(string(raw), `"thinking":" "`) != 2 || strings.Count(string(raw), `"signature":""`) != 2 {
		t.Fatalf("DeepSeek tool reasoning replay: %s, error %v", raw, err)
	}
}

func TestThinkingRetryRespectsRemainingSessionOutputBudget(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"type":"invalid_request_error","message":"thinking.type must be enabled"}}`)
	}))
	defer server.Close()
	cfg := llm.ModelRuntimeConfig{BaseURL: server.URL, APIKey: "local-test-key", Model: "claude-sonnet-5", ThinkingLevel: "off", OutputTokenLimit: 512}
	_, err := NewAnthropicClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{})
	if err == nil || !strings.Contains(err.Error(), "512 remaining") || calls != 1 {
		t.Fatalf("calls=%d, error=%v", calls, err)
	}
}
