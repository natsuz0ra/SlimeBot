package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"slimebot/internal/services/llm"
)

func finishChat(w http.ResponseWriter, deltas ...map[string]string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, delta := range deltas {
		raw, _ := json.Marshal(delta)
		fmt.Fprintf(w, "data: {\"id\":\"chat\",\"choices\":[{\"index\":0,\"delta\":%s}]}\n\n", raw)
	}
	fmt.Fprint(w, "data: {\"id\":\"chat\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
}

func TestChatThinkingRequestBodies(t *testing.T) {
	for _, tc := range []struct {
		model, preset, level string
		want                 map[string]any
	}{
		{"gpt-5.1", "azure", "off", map[string]any{"reasoning_effort": "none"}},
		{"gemini-3-pro-preview", "google", "medium", map[string]any{"extra_body": map[string]any{"google": map[string]any{"thinking_config": map[string]any{"thinking_level": "high", "include_thoughts": true}}}}},
		{"gemini-2.5-flash", "google", "off", map[string]any{"extra_body": map[string]any{"google": map[string]any{"thinking_config": map[string]any{"thinking_budget": float64(0)}}}}},
		{"gemini-4-neon", "google", "max", map[string]any{"extra_body": map[string]any{"google": map[string]any{"thinking_config": map[string]any{"thinking_level": "xhigh", "include_thoughts": true}}}}},
		{"gemini-3.8-flash", "openrouter", "max", map[string]any{"reasoning_effort": "high"}},
		{"qwen3.6-flash", "qwen", "low", map[string]any{"enable_thinking": true, "thinking_budget": float64(4096)}},
		{"qwen3.8-max", "qwen", "xhigh", map[string]any{"enable_thinking": true, "reasoning_effort": "xhigh"}},
		{"glm-5.3", "zai", "off", map[string]any{"thinking": map[string]any{"type": "enabled"}, "reasoning_effort": "low"}},
		{"glm-5.2", "volcengine", "off", map[string]any{"thinking": map[string]any{"type": "disabled"}}},
		{"doubao-seed-2.1-pro", "volcengine", "high", map[string]any{"reasoning_effort": "high"}},
		{"mimo-v2.6-flash", "xiaomi", "max", map[string]any{"thinking": map[string]any{"type": "enabled"}}},
		{"kimi-k3", "kimi-code", "max", map[string]any{"reasoning_effort": "max"}},
		{"kimi-k3.1-pro", "kimi-code", "off", map[string]any{}},
	} {
		t.Run(tc.preset+"/"+tc.model, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				got := map[string]any{}
				for _, key := range []string{"reasoning_effort", "thinking", "enable_thinking", "thinking_budget", "extra_body"} {
					if value, ok := body[key]; ok {
						got[key] = value
					}
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Errorf("thinking fields = %#v, want %#v", got, tc.want)
				}
				finishChat(w, map[string]string{"content": "ok"})
			}))
			defer s.Close()
			cfg := llm.ModelRuntimeConfig{Provider: llm.ProviderOpenAI, PresetID: tc.preset, BaseURL: s.URL, Model: tc.model, ThinkingLevel: tc.level}
			if _, err := NewOpenAIClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hello"}}, nil, llm.StreamCallbacks{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestChatThinkingRefusalRetriesAndLearnsGeminiFallback(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if calls == 1 {
			if body["extra_body"] == nil {
				t.Error("first request omitted thinking config")
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"unrecognized request argument: extra_body","type":"invalid_request_error"}}`)
			return
		}
		if body["extra_body"] != nil || body["reasoning_effort"] != "high" {
			t.Errorf("fallback=%v", body)
		}
		finishChat(w, map[string]string{"content": "ok"})
	}))
	defer s.Close()
	cfg := llm.ModelRuntimeConfig{PresetID: "google", BaseURL: s.URL, Model: "gemini-3-pro-preview", ThinkingLevel: "medium"}
	for _, want := range []int{2, 3} {
		if _, err := NewOpenAIClient().StreamChatWithTools(context.Background(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{}); err != nil || calls != want {
			t.Fatalf("calls=%d want %d, error %v", calls, want, err)
		}
	}
}

func TestChatThinkingTagParsingAndReplay(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if calls == 2 {
			if got := body.Messages[1]; got["content"] != "<think>one two three nested end</think>İanswer\n````xml\n```\n<think>example</think>\n````\n" || got["reasoning_content"] != nil {
				t.Errorf("unexpected MiniMax replay: %#v", got)
			}
		}
		finishChat(w,
			map[string]string{"reasoning_content": "one "},
			map[string]string{"reasoning": "two "},
			map[string]string{"reasoning_text": "three "},
			map[string]string{"content": "<th"},
			map[string]string{"content": "ought>nested "},
			map[string]string{"content": "end</thou"},
			map[string]string{"content": "ght>İanswer\n``"},
			map[string]string{"content": "``xml\n```\n<think>example</think>\n````\n"},
		)
	}))
	defer s.Close()
	var text, thought strings.Builder
	cfg := llm.ModelRuntimeConfig{BaseURL: s.URL, PresetID: "minimax", Model: "MiniMax-M2.7"}
	messages := []llm.ChatMessage{{Role: "user", Content: "hi"}}
	emit := func(out *strings.Builder) func(string) error {
		return func(value string) error { out.WriteString(value); return nil }
	}
	c := NewOpenAIClient()
	result, err := c.StreamChatWithTools(t.Context(), cfg, messages, nil, llm.StreamCallbacks{OnChunk: emit(&text), OnThinkingChunk: emit(&thought)})
	if err != nil {
		t.Fatal(err)
	}
	if result.AssistantMessage.Content != text.String() || result.AssistantMessage.ReasoningContent != "one two three nested end" || thought.String() != result.AssistantMessage.ReasoningContent {
		t.Fatalf("tagged stream = %+v, streamed %q / %q", result.AssistantMessage, text.String(), thought.String())
	}
	messages = append(messages, result.AssistantMessage, llm.ChatMessage{Role: "user", Content: "again"})
	if _, err := c.StreamChatWithTools(t.Context(), cfg, messages, nil, llm.StreamCallbacks{}); err != nil {
		t.Fatal(err)
	}
}

func TestDeepSeekToolReasoningReplayGuard(t *testing.T) {
	messages := []llm.ChatMessage{
		{Role: "user", Content: "hi"},
		{Role: "assistant", ToolCalls: []llm.ToolCallInfo{{ID: "call", Name: "tool", Arguments: "{}"}}},
		{Role: "tool", ToolCallID: "call", Content: "result"},
		{Role: "assistant", Content: "done"},
	}
	plan := llm.ResolveThinkingPlan(llm.ModelRuntimeConfig{Provider: llm.ProviderDeepSeek, Model: "deepseek-v4", ThinkingLevel: "low"}, nil)
	raw, err := json.Marshal(buildRequestMessages(messages, true, plan))
	if err != nil || strings.Count(string(raw), `"reasoning_content":" "`) != 2 || messages[1].ReasoningContent != "" {
		t.Fatalf("DeepSeek replay = %s, error %v", raw, err)
	}
}

func TestChatThinkingRecoveryStopsAfterTwoRetries(t *testing.T) {
	calls := 0
	errors := []string{
		"Unknown request argument: stream_options",
		"Unknown request argument: thinking",
		"Unknown request argument: reasoning_effort",
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls > len(errors) {
			t.Errorf("unexpected request %d", calls)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"error":{"message":%q}}`, errors[calls-1])
	}))
	defer s.Close()
	cfg := llm.ModelRuntimeConfig{Provider: llm.ProviderDeepSeek, BaseURL: s.URL, Model: "deepseek-v4-pro", ThinkingLevel: "high"}
	if _, err := NewOpenAIClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{}); err == nil || calls != 3 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
}
