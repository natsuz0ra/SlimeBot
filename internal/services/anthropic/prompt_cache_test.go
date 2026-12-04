package anthropic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	llm "slimebot/internal/services/llm"
)

func TestAnthropicPromptCacheWireLayoutAndRefusal(t *testing.T) {
	requests := make(chan string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- string(body)
		if strings.Contains(string(body), "cache_control") && r.Header.Get("X-Test-Refuse-Cache") == "yes" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"type":"error","error":{"type":"invalid_request_error","message":"cache_control is unsupported"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10,\"cache_read_input_tokens\":20,\"cache_creation_input_tokens\":30}}}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()
	client := NewAnthropicClient()
	cfg := llm.ModelRuntimeConfig{Provider: llm.ProviderAnthropic, BaseURL: server.URL, APIKey: "synthetic", Model: "claude", MaxOutputTokens: 1024}
	ctx := llm.WithPromptCacheScope(t.Context(), llm.PromptCacheScope{ScopeID: "s", IsInteractive: true, TTL: "1h"})
	messages := []llm.ChatMessage{
		{Role: "system", Content: "base", ContextLayer: "system"}, {Role: "system", Content: "runtime"},
		{Role: "user", Content: "query"},
		{Role: "assistant", ThinkingBlocks: []llm.ThinkingBlockInfo{{Thinking: "reason", Signature: "sig"}, {RedactedData: "opaque"}},
			ToolCalls: []llm.ToolCallInfo{{ID: "call", Name: "read", Arguments: "{}"}}},
		{Role: "tool", ToolCallID: "call", Content: "result"},
		{Role: "user", Content: "volatile tail", ContextLayer: "runtime_state"},
	}
	tools := []llm.ToolDef{{Name: "one"}, {Name: "read"}}
	result, err := client.StreamChatWithTools(ctx, cfg, messages, tools, llm.StreamCallbacks{})
	if err != nil || result.PromptCacheTTL != "1h" || result.TokenUsage.TotalTokens != 62 {
		t.Fatalf("request failed or lost usage/tier: %+v %v", result, err)
	}
	wire := <-requests
	if strings.Count(wire, `"cache_control"`) != 4 || strings.Count(wire, `"ttl":"1h"`) != 4 {
		t.Fatalf("expected 4 long breakpoints: %s", wire)
	}
	var body struct {
		System   []map[string]any `json:"system"`
		Tools    []map[string]any `json:"tools"`
		Messages []struct {
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(wire), &body); err != nil {
		t.Fatal(err)
	}
	if body.System[0]["cache_control"] == nil || body.System[1]["cache_control"] != nil ||
		body.Tools[0]["cache_control"] != nil || body.Tools[1]["cache_control"] == nil {
		t.Fatal("static system and last tool breakpoints were misplaced")
	}
	var rolling []string
	for _, message := range body.Messages {
		for _, part := range message.Content {
			if part["cache_control"] != nil {
				rolling = append(rolling, part["type"].(string))
			}
		}
	}
	if strings.Join(rolling, ",") != "tool_use,tool_result" {
		t.Fatalf("marked unsafe or unstable message blocks: %v", rolling)
	}
	cfg.Headers = map[string]string{"X-Test-Refuse-Cache": "yes"}
	result, err = client.StreamChatWithTools(ctx, cfg, messages, tools, llm.StreamCallbacks{})
	if err != nil || result.PromptCacheTTL != "" {
		t.Fatalf("fallback result = %+v, %v", result, err)
	}
	if long, short, fallback := <-requests, <-requests, <-requests; !strings.Contains(long, `"ttl":"1h"`) ||
		strings.Contains(short, `"ttl"`) || strings.Count(short, `"cache_control"`) != 4 || strings.Contains(fallback, `"cache_control"`) {
		t.Fatal("refusal fallback did not rebuild a clean request per attempt")
	}
	for _, purpose := range []string{"title", "prompt_suggestion", "compaction"} {
		cfg.Purpose = purpose
		if _, err := client.StreamChatWithTools(ctx, cfg, messages, tools, llm.StreamCallbacks{}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(<-requests, `"cache_control"`) {
			t.Fatalf("auxiliary purpose %s wrote cache", purpose)
		}
	}
}
