package openai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	llm "slimebot/internal/services/llm"
)

func TestCompatiblePromptCacheMarkersAndUsage(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, model string
		markers               int
		key, header, toolPart bool
	}{
		{"openai", "https://api.openai.com/v1", "gpt-4o", 0, true, false, false},
		{"openrouter", "https://openrouter.ai/api/v1", "anthropic/claude-sonnet", 4, false, false, true},
		{"dashscope", "https://dashscope.aliyuncs.com/compatible-mode/v1", "qwen3", 4, false, true, false},
		{"deepseek", "https://api.deepseek.com/v1", "deepseek-chat", 0, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type capturedRequest struct{ body, header string }
			requests := make(chan capturedRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				requests <- capturedRequest{string(body), r.Header.Get("X-DashScope-CacheControl")}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
				fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":7,\"total_tokens\":107,\"prompt_cache_hit_tokens\":71,\"cache_creation_input_tokens\":13}}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			upstream, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			client := &OpenAIClient{Client: &http.Client{Transport: testOpenCodeTransport{upstream}}}
			ctx := llm.WithPromptCacheScope(t.Context(), llm.PromptCacheScope{ScopeID: "s", IsInteractive: true, TTL: "1h"})
			cfg := llm.ModelRuntimeConfig{Provider: llm.ProviderOpenAI, BaseURL: tc.endpoint, Model: tc.model}
			messages := []llm.ChatMessage{
				{Role: "system", Content: "system", ContextLayer: "system"}, {Role: "system", Content: "runtime"},
				{Role: "user", Content: "question"},
				{Role: "assistant", Content: "calling", ToolCalls: []llm.ToolCallInfo{{ID: "call", Name: "read", Arguments: ` {"b":2, "a":1} `}}},
				{Role: "tool", ToolCallID: "call", Content: "result"},
				{Role: "user", Content: "volatile", ContextLayer: "runtime_state"},
			}
			result, err := client.StreamChatWithTools(ctx, cfg, messages, []llm.ToolDef{{Name: "read"}}, llm.StreamCallbacks{})
			if err != nil || result.TokenUsage == nil || result.TokenUsage.CacheReadInputTokens != 71 ||
				result.TokenUsage.CacheCreationInputTokens != 13 || result.TokenUsage.InputContextTokens(cfg.Provider) != 100 {
				t.Fatalf("compatible usage = %+v, %v", result, err)
			}
			request := <-requests
			if strings.Count(request.body, `"cache_control"`) != tc.markers ||
				strings.Contains(request.body, `"prompt_cache_key"`) != tc.key || (request.header == "enable") != tc.header ||
				!strings.Contains(request.body, `"{\"a\":1,\"b\":2}"`) {
				t.Fatalf("unexpected route payload: %s", request.body)
			}
			var envelope struct {
				Messages []struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal([]byte(request.body), &envelope); err != nil {
				t.Fatal(err)
			}
			for _, m := range envelope.Messages {
				if m.Role == "tool" && strings.Contains(string(m.Content), `"cache_control"`) != tc.toolPart {
					t.Errorf("unexpected tool result cache marker: %s", m.Content)
				}
				if strings.Contains(string(m.Content), "volatile") && strings.Contains(string(m.Content), "cache_control") {
					t.Error("runtime state became a cache breakpoint")
				}
			}
		})
	}
}
