package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	llmsvc "slimebot/internal/services/llm"
)

func TestDefaultMessagesOutputLimit(t *testing.T) {
	for _, tc := range []struct {
		model, level string
		window, want int
	}{
		{"unknown", "off", 100000, 16384},
		{"unknown", "high", 100000, 24000 + 8192},
		{"unknown", "low", 8192, 8191},
		{"claude-haiku-4-5", "off", 200000, llmsvc.ModelCatalogSpec(llmsvc.ModelRuntimeConfig{Model: "claude-haiku-4-5"}).Output},
	} {
		t.Run(tc.model+tc.level, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["max_tokens"] != float64(tc.want) {
					t.Errorf("want max_tokens %d, got %v", tc.want, body)
				}
				finishMessages(w)
			}))
			defer server.Close()
			cfg := llmsvc.ModelRuntimeConfig{BaseURL: server.URL, APIKey: "test", Model: tc.model, ThinkingLevel: tc.level, ContextSize: tc.window}
			if _, err := NewAnthropicClient().StreamChatWithTools(t.Context(), cfg, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStreamChatWithToolsCapturesCompatibleReasoningContentAsThinking(t *testing.T) {
	var request map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/v1/messages" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":100,"cache_creation_input_tokens":5,"cache_read_input_tokens":7,"output_tokens":2}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","reasoning_content":"Need "}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","reasoning_content":"a tool."}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"exec__run","input":{}}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"pwd\"}"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":42}}`,
			`{"type":"message_stop"}`,
		}
		for _, event := range events {
			var envelope struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal([]byte(event), &envelope); err != nil {
				t.Fatalf("failed to parse event type from %s: %v", event, err)
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", envelope.Type, event)
		}
	}))
	defer server.Close()

	client := NewAnthropicClient()
	result, err := client.StreamChatWithTools(
		context.Background(),
		llmsvc.ModelRuntimeConfig{
			Provider:      llmsvc.ProviderAnthropic,
			BaseURL:       server.URL,
			APIKey:        "key",
			Model:         "deepseek-compatible",
			ThinkingLevel: "low",
		},
		[]llmsvc.ChatMessage{{Role: "user", ContentParts: []llmsvc.ChatMessageContentPart{{Type: llmsvc.ChatMessageContentPartTypeText, Text: "  inspect 🚀\n "}}}},
		[]llmsvc.ToolDef{{
			Name:        "exec__run",
			Description: "Run command",
			Parameters:  map[string]any{"type": "object"},
		}},
		llmsvc.StreamCallbacks{},
	)
	if err != nil {
		t.Fatalf("StreamChatWithTools failed: %v", err)
	}
	if result.Type != llmsvc.StreamResultToolCalls {
		t.Fatalf("result type = %v, want tool calls", result.Type)
	}
	if request["max_tokens"] != float64(16384) || result.FinishReason != "tool_use" {
		t.Fatalf("thinking output budget/termination lost: request=%v finish=%s", request, result.FinishReason)
	}
	messages := request["messages"].([]any)
	parts := messages[0].(map[string]any)["content"].([]any)
	if parts[0].(map[string]any)["text"] != "  inspect 🚀\n " {
		t.Fatal("wire adapter changed user content block")
	}
	if len(result.AssistantMessage.ThinkingBlocks) != 1 {
		t.Fatalf("expected one thinking block, got %+v", result.AssistantMessage.ThinkingBlocks)
	}
	if got := result.AssistantMessage.ThinkingBlocks[0].Thinking; got != "Need a tool." {
		t.Fatalf("thinking = %q, want compatible reasoning content", got)
	}
	if len(result.ToolCalls) != 1 || !strings.Contains(result.ToolCalls[0].Arguments, "pwd") {
		t.Fatalf("tool call was not preserved: %+v", result.ToolCalls)
	}
	if result.TokenUsage == nil {
		t.Fatalf("expected token usage from message_start/message_delta")
	}
	if result.TokenUsage.InputTokens != 100 || result.TokenUsage.OutputTokens != 42 || result.TokenUsage.CacheCreationInputTokens != 5 || result.TokenUsage.CacheReadInputTokens != 7 {
		t.Fatalf("unexpected token usage: %+v", result.TokenUsage)
	}
	if got := result.TokenUsage.InputContextTokens(llmsvc.ProviderAnthropic); got != 112 {
		t.Fatalf("anthropic context tokens should ignore output tokens, got %d from %+v", got, result.TokenUsage)
	}
}

func TestMergeAnthropicUsageKeepsInputAndUpdatesOutput(t *testing.T) {
	var usage llmsvc.TokenUsage
	mergeAnthropicUsage(&usage, 100, 2, 5, 7)
	mergeAnthropicUsage(&usage, 0, 42, 0, 0)
	if usage.InputTokens != 100 || usage.OutputTokens != 42 || usage.CacheCreationInputTokens != 5 || usage.CacheReadInputTokens != 7 {
		t.Fatalf("unexpected merged usage: %+v", usage)
	}
}

func TestStreamingPreservesInitialBlocksAndOptionalCallback(t *testing.T) {
	for _, kind := range []string{"text", "tool_use", "fragmented_tool"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				blocks := []string{
					`{"type":"message_start","message":{"usage":{"input_tokens":5,"output_tokens":0}}}`,
				}
				switch kind {
				case "text":
					blocks = append(blocks, `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"initial "}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"report"}}`)
				case "tool_use":
					blocks = append(blocks, `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_1","name":"spawn_agent","input":{"title":"worker","task":"write proof"}}}`)
				case "fragmented_tool":
					blocks = append(blocks, `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_1","name":"spawn_agent","input":{}}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"title\":\"worker\","}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"task\":\"write proof\"}"}}`)
				}
				stop := "tool_use"
				if kind == "text" {
					stop = "end_turn"
				}
				blocks = append(blocks, `{"type":"content_block_stop","index":0}`, fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q},"usage":{"output_tokens":9}}`, stop), `{"type":"message_stop"}`)
				for _, block := range blocks {
					var e struct {
						Type string `json:"type"`
					}
					_ = json.Unmarshal([]byte(block), &e)
					fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, block)
				}
			}))
			defer server.Close()
			result, err := NewAnthropicClient().StreamChatWithTools(context.Background(), llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderAnthropic, BaseURL: server.URL, APIKey: "test", Model: "test"}, []llmsvc.ChatMessage{{Role: "user", Content: "delegate"}}, nil, llmsvc.StreamCallbacks{})
			if err != nil {
				t.Fatal(err)
			}
			if kind == "text" {
				if result.AssistantMessage.Content != "initial report" {
					t.Fatalf("initial text was lost: %+v", result)
				}
			} else {
				if len(result.ToolCalls) != 1 {
					t.Fatalf("tool call missing: %+v", result)
				}
				var input map[string]string
				if err := json.Unmarshal([]byte(result.ToolCalls[0].Arguments), &input); err != nil || input["title"] != "worker" || input["task"] != "write proof" {
					t.Fatalf("tool input lost: %+v error=%v", result.ToolCalls, err)
				}
			}
		})
	}
}

func TestAnthropicStreamCompletion(t *testing.T) {
	const (
		messageStart = `{"type":"message_start","message":{"usage":{"input_tokens":5,"output_tokens":1}}}`
		textStart    = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hello"}}`
		blockStop    = `{"type":"content_block_stop","index":0}`
		messageStop  = `{"type":"message_stop"}`
		endTurn      = `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`
		usageOnly    = `{"type":"message_delta","delta":{"stop_reason":null},"usage":{"output_tokens":9}}`
		toolStart    = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_1","name":"lookup","input":{}}}`
		toolDelta    = `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"hello\"}"}}`
		partialTool  = `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":"}}`
		toolStop     = `{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`
		unnamedTool  = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_1","input":{}}}`
	)
	for _, tc := range []struct {
		name            string
		events          []string
		wantFinish      string
		wantOutputUsage int
	}{
		{"keeps explicit reason after trailing usage", []string{textStart, blockStop, endTurn, usageOnly, messageStop}, "end_turn", 9},
		{"explicit reason without message stop", []string{textStart, blockStop, endTurn}, "end_turn", 0},
		{"message stop and usage without a reason", []string{textStart, blockStop, usageOnly, messageStop}, "end_turn", 9},
		{"message stop without usage or a reason", []string{textStart, blockStop, messageStop}, "end_turn", 0},
		{"final usage without message stop", []string{textStart, blockStop, usageOnly}, "end_turn", 9},
		{"infers tool use", []string{toolStart, toolDelta, blockStop, usageOnly, messageStop}, "tool_use", 9},
		{"partial text", []string{textStart}, "", 0},
		{"initial usage with partial text", []string{messageStart, textStart}, "", 0},
		{"no usable output", []string{usageOnly, messageStop}, "", 0},
		{"truncated tool with explicit reason", []string{toolStart, partialTool, toolStop, messageStop}, "", 0},
		{"truncated tool with final usage", []string{toolStart, partialTool, usageOnly}, "", 0},
		{"unnamed tool", []string{unnamedTool, blockStop, toolStop, messageStop}, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range tc.events {
					var e struct {
						Type string `json:"type"`
					}
					if err := json.Unmarshal([]byte(event), &e); err != nil {
						t.Error(err)
						return
					}
					fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, event)
				}
			}))
			defer server.Close()
			result, err := NewAnthropicClient().StreamChatWithTools(context.Background(), llmsvc.ModelRuntimeConfig{
				BaseURL: server.URL, APIKey: "test", Model: "claude-test",
			}, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{})
			if tc.wantFinish == "" {
				if result != nil || err == nil || err.Error() != "Model stream ended before message completion" {
					t.Fatalf("expected an incomplete stream error, got result=%+v err=%v", result, err)
				}
				return
			}
			if err != nil || result == nil || result.FinishReason != tc.wantFinish {
				t.Fatalf("expected finish reason %q, got result=%+v err=%v", tc.wantFinish, result, err)
			}
			if tc.wantOutputUsage > 0 && (result.TokenUsage == nil || result.TokenUsage.OutputTokens != tc.wantOutputUsage) {
				t.Fatalf("expected %d output tokens, got %+v", tc.wantOutputUsage, result.TokenUsage)
			}
			if tc.wantFinish == "tool_use" {
				if result.Type != llmsvc.StreamResultToolCalls || len(result.ToolCalls) != 1 || result.ToolCalls[0].Arguments != `{"query":"hello"}` {
					t.Fatalf("tool call was lost: %+v", result)
				}
			} else if result.AssistantMessage.Content != "Hello" {
				t.Fatalf("text was lost: %+v", result)
			}
		})
	}
}

func TestAnthropicStreamingAuthenticationModes(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "ambient-secret")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "ambient-token")
	for _, tc := range []struct {
		name, mode, preset, key, apiKey, bearer string
	}{
		{"automatic", "", "", "secret", "secret", "Bearer secret"},
		{"bearer", "bearer", "", "secret", "", "Bearer secret"},
		{"api-key", "x-api-key", "", "secret", "secret", ""},
		{"bedrock", "bearer", "bedrock", "secret", "secret", ""},
		{"keyless", "", "ollama", "no-key-required", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/messages" || r.Header.Get("X-Api-Key") != tc.apiKey ||
					r.Header.Get("Authorization") != tc.bearer || r.Header.Get("Anthropic-Version") != "2024-01-01" {
					t.Errorf("unexpected request: %s %#v", r.URL, r.Header)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"test\",\"role\":\"assistant\",\"content\":[]}}\n\n")
				fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
				fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			}))
			defer server.Close()
			_, err := NewAnthropicClient().StreamChatWithTools(context.Background(), llmsvc.ModelRuntimeConfig{
				Provider: llmsvc.ProviderAnthropic, PresetID: tc.preset, BaseURL: server.URL + "/v1", Model: "claude-test", APIKey: tc.key, AuthHeader: tc.mode,
				Headers: map[string]string{"Anthropic-Version": "2024-01-01"},
			}, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAnthropicDualAuthRefusalFallsBackToBearerAndCachesWinner(t *testing.T) {
	var attempts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hasKey := r.Header.Get("X-Api-Key") != ""
		hasBearer := r.Header.Get("Authorization") != ""
		switch {
		case hasKey && hasBearer:
			attempts = append(attempts, "both")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"type":"authentication_error","message":"鉴权 header，x-api-key 和 Authorization 不可以同时存在"}}`)
		case hasKey:
			attempts = append(attempts, "x-api-key")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"type":"authentication_error","message":"missing Authorization bearer token"}}`)
		case hasBearer:
			attempts = append(attempts, "bearer")
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"test\",\"role\":\"assistant\",\"content\":[]}}\n\n")
			fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"ok\"}}\n\n")
			fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
			fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer server.Close()

	cfg := llmsvc.ModelRuntimeConfig{
		ProviderID: "relay-bearer-only-" + t.Name(),
		Provider:   llmsvc.ProviderAnthropic,
		BaseURL:    server.URL + "/v1",
		Model:      "claude-sonnet-4-6",
		APIKey:     "secret-token",
	}
	res, err := NewAnthropicClient().StreamChatWithTools(context.Background(), cfg, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{DisableSDKRetries: true})
	if err != nil || res.AssistantMessage.Content != "ok" {
		t.Fatalf("first call failed: res=%+v err=%v attempts=%v", res, err, attempts)
	}
	if strings.Join(attempts, ",") != "both,x-api-key,bearer" {
		t.Fatalf("attempts = %v, want [both x-api-key bearer]", attempts)
	}
	if got := llmsvc.ThinkingRefusals.LearnedAnthropicAuth(cfg); got != "bearer" {
		t.Fatalf("learned auth = %q, want bearer", got)
	}

	// Second request on another model of the same provider should go straight to bearer.
	attempts = nil
	cfg.Model = "claude-opus-4-6"
	if _, err := NewAnthropicClient().StreamChatWithTools(context.Background(), cfg, []llmsvc.ChatMessage{{Role: "user", Content: "hi again"}}, nil, llmsvc.StreamCallbacks{DisableSDKRetries: true}); err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if strings.Join(attempts, ",") != "bearer" {
		t.Fatalf("second call attempts = %v, want [bearer]", attempts)
	}
}

func TestAnthropicStreamingWorksWithoutEnvCredentials(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("ANTHROPIC_FEDERATION_RULE_ID", "")
	t.Setenv("ANTHROPIC_ORGANIZATION_ID", "")
	t.Setenv("ANTHROPIC_IDENTITY_TOKEN_FILE", "")
	t.Setenv("HOME", t.TempDir())

	for _, tc := range []struct {
		name, key, wantKey, wantBearer string
	}{
		{"custom-key", "magpie-key", "magpie-key", "Bearer magpie-key"},
		{"keyless-local", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Api-Key") != tc.wantKey || r.Header.Get("Authorization") != tc.wantBearer {
					t.Errorf("headers = X-Api-Key:%q Authorization:%q", r.Header.Get("X-Api-Key"), r.Header.Get("Authorization"))
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"test\",\"role\":\"assistant\",\"content\":[]}}\n\n")
				fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"ok\"}}\n\n")
				fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
				fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
				fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			}))
			defer server.Close()
			res, err := NewAnthropicClient().StreamChatWithTools(context.Background(), llmsvc.ModelRuntimeConfig{
				Provider: llmsvc.ProviderAnthropic,
				BaseURL:  server.URL + "/v1",
				Model:    "claude-sonnet-4-6",
				APIKey:   tc.key,
			}, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{DisableSDKRetries: true})
			if err != nil || res.AssistantMessage.Content != "ok" {
				t.Fatalf("call failed without env credentials: res=%+v err=%v", res, err)
			}
		})
	}
}
