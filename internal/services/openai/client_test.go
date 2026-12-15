package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	llmsvc "slimebot/internal/services/llm"

	"github.com/openai/openai-go/v3"
)

type testOpenCodeTransport struct{ upstream *url.URL }

func (transport testOpenCodeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	forward := req.Clone(req.Context())
	forward.URL.Scheme, forward.URL.Host = transport.upstream.Scheme, transport.upstream.Host
	return http.DefaultTransport.RoundTrip(forward)
}

func TestOpenCodeSessionHeaderAcrossStreamingTurns(t *testing.T) {
	captured := make(chan string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/inference/go/openai/v1/chat/completions" || req.Header.Get("Authorization") != "Bearer test-key" || !strings.HasPrefix(req.UserAgent(), "SlimeBot/") {
			t.Errorf("wrong OpenCode request: %s %v", req.URL.Path, req.Header)
		}
		if session := req.Header.Get("x-opencode-session"); session != "" {
			for _, name := range []string{"X-Opencode-Session-Id", "X-Session-Affinity", "X-Session-Id"} {
				if got := req.Header.Get(name); got != session {
					t.Errorf("%s = %q, want %q", name, got, session)
				}
			}
			captured <- session
		} else {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"type":"MissingSessionID"}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	upstream, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &OpenAIClient{Client: &http.Client{Transport: testOpenCodeTransport{upstream}}}
	cfg := llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, BaseURL: "https://opencode.ai/inference/go/openai/v1", APIKey: "test-key", Model: "test", ContextSize: 8192}
	messages := []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}
	for i, session := range []string{"one", "one", "two"} {
		ctx := llmsvc.WithPrivacyScope(t.Context(), session, fmt.Sprint(i), "chat")
		if _, err := client.StreamChatWithTools(ctx, cfg, messages, nil, llmsvc.StreamCallbacks{}); err != nil {
			t.Fatal(err)
		}
	}
	var sessions []string
	for len(captured) > 0 {
		sessions = append(sessions, <-captured)
	}
	if len(sessions) != 3 || sessions[0] != sessions[1] || sessions[0] == sessions[2] {
		t.Fatalf("unexpected routing across turns: %v", sessions)
	}
}

func TestOpenCodeRetriesBareBadRequest(t *testing.T) {
	for _, tt := range []struct {
		name       string
		baseURL    string
		body       string
		failures   int32
		wantCalls  int32
		wantOK     bool
		cancelSoon bool
	}{
		{"recovers after two bare refusals", "https://api.opencode.ai/inference/go/openai/v1", `{"model":"test"}`, 2, 3, true, false},
		{"stops after two retries", "https://opencode.ai/zen/go/v1", `{}`, 5, 3, false, false},
		{"structured refusal", "https://opencode.ai/zen/go/v1", `{"error":{"message":"bad model"}}`, 1, 1, false, false},
		{"flat refusal", "https://opencode.ai/zen/go/v1", `{"type":"MissingSessionID"}`, 1, 1, false, false},
		{"non-object refusal", "https://opencode.ai/zen/go/v1", `null`, 1, 1, false, false},
		{"other provider", "https://api.example.test/v1", `{"model":"test"}`, 1, 1, false, false},
		{"honors cancellation", "https://opencode.ai/zen/go/v1", `{"model":"test"}`, 5, 1, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			requests := make(chan [2]string, 6)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				requests <- [2]string{r.Header.Get("X-Opencode-Session"), string(body)}
				if n <= tt.failures {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, tt.body)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			upstream, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			client := &OpenAIClient{Client: &http.Client{Transport: testOpenCodeTransport{upstream}}}
			ctx := t.Context()
			if tt.cancelSoon {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 300*time.Millisecond)
				defer cancel()
			}
			cfg := llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, BaseURL: tt.baseURL, Model: "test", ContextSize: 8192}
			result, err := client.StreamChatWithTools(ctx, cfg, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{})
			if tt.cancelSoon && err != context.DeadlineExceeded {
				t.Fatalf("expected deadline to interrupt backoff, got %v", err)
			}
			if got := calls.Load(); (err == nil) != tt.wantOK || got != tt.wantCalls {
				t.Fatalf("attempts = %d, want %d, result = %+v, error = %v", got, tt.wantCalls, result, err)
			}
			if tt.wantOK && result.AssistantMessage.Content != "ok" {
				t.Fatalf("unexpected completion: %+v", result)
			}
			first := <-requests
			for len(requests) > 0 {
				if got := <-requests; got != first {
					t.Fatalf("retry changed request body or affinity: %v != %v", got, first)
				}
			}
		})
	}
}

func TestStreamingNormalizesEmptyToolArgumentsAfterAccumulation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"missing","type":"function","function":{"name":"one"}},{"index":1,"id":"blank","type":"function","function":{"name":"two","arguments":" \t"}},{"index":2,"id":"split","type":"function","function":{"name":"three","arguments":"{\"n\":"}}]}}]}`,
			`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":2,"function":{"arguments":"1}"}}]}}]}`,
			`{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			"[DONE]",
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}))
	defer server.Close()
	cfg := llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, BaseURL: server.URL, Model: "test", ContextSize: 8192}
	result, err := NewOpenAIClient().StreamChatWithTools(t.Context(), cfg, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{})
	if err != nil {
		t.Fatal(err)
	}
	for _, calls := range [][]llmsvc.ToolCallInfo{result.ToolCalls, result.AssistantMessage.ToolCalls} {
		want := []string{"{}", "{}", `{"n":1}`}
		if len(calls) != len(want) {
			t.Fatalf("calls = %+v", calls)
		}
		for i, args := range want {
			if calls[i].Arguments != args {
				t.Fatalf("call %d arguments = %q, want %q", i, calls[i].Arguments, args)
			}
		}
	}
}

func TestStreamingCompatibleCompletion(t *testing.T) {
	const (
		content   = `{"id":"c","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":null}]}`
		stop      = `{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
		empty     = `{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":null}]}`
		usage     = `{"id":"c","choices":[],"usage":{"completion_tokens":2}}`
		total     = `{"id":"c","choices":[],"usage":{"total_tokens":7}}`
		toolStart = `{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call","type":"function","function":{"name":"lookup","arguments":"{\"n\":"}}]}}]}`
		toolEnd   = `{"id":"rotated","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]}}]}`
	)
	for _, tt := range []struct {
		name        string
		events      []string
		wantFinish  string
		wantContent string
		wantArgs    string
	}{
		{
			name: "trailing null finish reason", events: []string{content, stop, empty, "[DONE]"},
			wantFinish: "stop", wantContent: "ok",
		},
		{
			name: "missing final chunk ID", events: []string{content, `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, "[DONE]"},
			wantFinish: "stop", wantContent: "ok",
		},
		{
			name: "rotated ID on tool delta", events: []string{toolStart, toolEnd, `{"id":"rotated","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`, "[DONE]"},
			wantFinish: "tool_calls", wantArgs: `{"n":1}`,
		},
		{
			name: "clean EOF with output tokens", events: []string{content, usage},
			wantFinish: "stop", wantContent: "ok",
		},
		{
			name: "clean EOF with complete tool call and total tokens", events: []string{toolStart, toolEnd, total},
			wantFinish: "tool_calls", wantArgs: `{"n":1}`,
		},
		{
			name: "clean EOF without usage", events: []string{content},
		},
		{
			name: "clean EOF with truncated tool arguments", events: []string{toolStart, usage},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range tt.events {
					fmt.Fprintf(w, "data: %s\n\n", event)
				}
			}))
			defer server.Close()
			cfg := llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, BaseURL: server.URL, Model: "test", ContextSize: 8192}
			result, err := NewOpenAIClient().StreamChatWithTools(t.Context(), cfg, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{})
			if tt.wantFinish == "" {
				if err == nil || err.Error() != "Model stream ended before completion" || result != nil {
					t.Fatalf("result = %+v, error = %v, want incomplete stream error", result, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if result.FinishReason != tt.wantFinish || result.AssistantMessage.Content != tt.wantContent {
				t.Fatalf("result = %+v, want finish reason %q and content %q", result, tt.wantFinish, tt.wantContent)
			}
			if tt.wantArgs != "" {
				want := llmsvc.ToolCallInfo{ID: "call", Name: "lookup", Arguments: tt.wantArgs}
				if result.Type != llmsvc.StreamResultToolCalls || len(result.ToolCalls) != 1 || result.ToolCalls[0] != want {
					t.Fatalf("result = %+v, want tool call %+v", result, want)
				}
			}
		})
	}
}

func TestStreamingOutputBudgetAndFinishReason(t *testing.T) {
	for _, finish := range []string{"stop", "length"} {
		t.Run(finish, func(t *testing.T) {
			var request map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"summary\"},\"finish_reason\":null}]}\n\n")
				fmt.Fprintf(w, "data: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", finish)
			}))
			defer server.Close()
			user := "  当前请求 🚀\n保留缩进。  \n"
			result, err := NewOpenAIClient().StreamChatWithTools(context.Background(), llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderDeepSeek, BaseURL: server.URL, APIKey: "test-key", Model: "test", ContextSize: 8192, MaxOutputTokens: 384, ThinkingLevel: "off", Purpose: "compaction"}, []llmsvc.ChatMessage{{Role: "user", Content: user}}, nil, llmsvc.StreamCallbacks{})
			if err != nil {
				t.Fatal(err)
			}
			if request["max_tokens"] != float64(384) || request["max_completion_tokens"] != nil || result.FinishReason != finish || result.AssistantMessage.Content != "summary" {
				t.Fatalf("wire budget/termination lost: request=%v result=%+v", request, result)
			}
			messages := request["messages"].([]any)
			if messages[0].(map[string]any)["content"] != user {
				t.Fatal("wire adapter changed user whitespace")
			}
		})
	}
}

func TestSupportsDeveloperRole(t *testing.T) {
	t.Run("dashscope compatible mode should disable developer role", func(t *testing.T) {
		baseURL := "https://dashscope.aliyuncs.com/compatible-mode/v1"
		if llmsvc.ResolveCapabilities(llmsvc.ModelRuntimeConfig{BaseURL: baseURL}).SupportsDeveloperRole {
			t.Fatalf("expected developer role unsupported for %q", baseURL)
		}
	})

	t.Run("openai endpoint should keep developer role", func(t *testing.T) {
		baseURL := "https://api.openai.com/v1"
		if !llmsvc.ResolveCapabilities(llmsvc.ModelRuntimeConfig{BaseURL: baseURL}).SupportsDeveloperRole {
			t.Fatalf("expected developer role supported for %q", baseURL)
		}
	})
}

func TestBuildRequestMessages_DeveloperRoleFallback(t *testing.T) {
	source := []llmsvc.ChatMessage{
		{Role: "developer", Content: "memory context"},
	}

	unsupportedMsgs := buildRequestMessages(source, false, llmsvc.ThinkingPlan{})
	rawUnsupported, err := json.Marshal(unsupportedMsgs)
	if err != nil {
		t.Fatalf("marshal unsupported messages failed: %v", err)
	}
	unsupportedJSON := string(rawUnsupported)
	if !strings.Contains(unsupportedJSON, `"role":"system"`) {
		t.Fatalf("expected fallback role system, got: %s", unsupportedJSON)
	}
	if strings.Contains(unsupportedJSON, `"role":"developer"`) {
		t.Fatalf("unexpected developer role in unsupported provider payload: %s", unsupportedJSON)
	}

	supportedMsgs := buildRequestMessages(source, true, llmsvc.ThinkingPlan{})
	rawSupported, err := json.Marshal(supportedMsgs)
	if err != nil {
		t.Fatalf("marshal supported messages failed: %v", err)
	}
	supportedJSON := string(rawSupported)
	if !strings.Contains(supportedJSON, `"role":"developer"`) {
		t.Fatalf("expected developer role preserved, got: %s", supportedJSON)
	}
}

func TestApplyThinkingParamsDeepSeek(t *testing.T) {
	tests := []struct {
		name         string
		level        string
		wantThinking string
		wantEffort   string
		forbidEffort bool
	}{
		{name: "off disables thinking", level: "off", wantThinking: `"thinking":{"type":"disabled"}`, forbidEffort: true},
		{name: "empty disables thinking", level: "", wantThinking: `"thinking":{"type":"disabled"}`, forbidEffort: true},
		{name: "low stays low", level: "low", wantThinking: `"thinking":{"type":"enabled"}`, wantEffort: `"reasoning_effort":"low"`},
		{name: "medium stays medium", level: "medium", wantThinking: `"thinking":{"type":"enabled"}`, wantEffort: `"reasoning_effort":"medium"`},
		{name: "high maps to high", level: "high", wantThinking: `"thinking":{"type":"enabled"}`, wantEffort: `"reasoning_effort":"high"`},
		{name: "xhigh maps to max", level: "xhigh", wantThinking: `"thinking":{"type":"enabled"}`, wantEffort: `"reasoning_effort":"max"`},
		{name: "max maps to max", level: "max", wantThinking: `"thinking":{"type":"enabled"}`, wantEffort: `"reasoning_effort":"max"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := openai.ChatCompletionNewParams{}
			applyThinkingPlan(&params, llmsvc.ResolveThinkingPlan(llmsvc.ModelRuntimeConfig{
				Provider:      llmsvc.ProviderDeepSeek,
				ThinkingLevel: tt.level,
			}, nil))
			raw, err := json.Marshal(params)
			if err != nil {
				t.Fatalf("marshal params failed: %v", err)
			}
			got := string(raw)
			if !strings.Contains(got, tt.wantThinking) {
				t.Fatalf("expected %s in payload, got: %s", tt.wantThinking, got)
			}
			if tt.wantEffort != "" && !strings.Contains(got, tt.wantEffort) {
				t.Fatalf("expected %s in payload, got: %s", tt.wantEffort, got)
			}
			if tt.forbidEffort && strings.Contains(got, `"reasoning_effort"`) {
				t.Fatalf("did not expect reasoning_effort in payload, got: %s", got)
			}
		})
	}
}

func TestApplyThinkingParamsOpenAIDoesNotSendDeepSeekThinking(t *testing.T) {
	params := openai.ChatCompletionNewParams{}
	applyThinkingPlan(&params, llmsvc.ResolveThinkingPlan(llmsvc.ModelRuntimeConfig{
		Provider:      llmsvc.ProviderOpenAI,
		ThinkingLevel: "high",
	}, nil))
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params failed: %v", err)
	}
	got := string(raw)
	if strings.Contains(got, `"thinking"`) {
		t.Fatalf("openai provider should not receive DeepSeek thinking field: %s", got)
	}
	if !strings.Contains(got, `"reasoning_effort":"high"`) {
		t.Fatalf("expected generic reasoning_effort in payload, got: %s", got)
	}
}

func TestChatCompletionParamsRequestStreamUsage(t *testing.T) {
	params := openai.ChatCompletionNewParams{
		Model: openai.ChatModel("test-model"),
		StreamOptions: openai.ChatCompletionStreamOptionsParam{
			IncludeUsage: openai.Bool(true),
		},
	}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params failed: %v", err)
	}
	if !strings.Contains(string(raw), `"stream_options":{"include_usage":true}`) {
		t.Fatalf("expected stream usage request in payload, got: %s", raw)
	}
}

func TestIsStreamUsageUnsupported(t *testing.T) {
	if !isStreamUsageUnsupported(fmt.Errorf("unsupported parameter: stream_options.include_usage")) {
		t.Fatal("expected stream_options include_usage error to be recognized")
	}
	if isStreamUsageUnsupported(fmt.Errorf("connection reset")) {
		t.Fatal("generic stream errors should not be treated as usage-option incompatibility")
	}
}

func TestMergeOpenAIStreamUsagePreservesTotalTokens(t *testing.T) {
	usage := tokenUsageFromOpenAIChunkUsage(123, 12, 45, 180)
	if usage.InputTokens != 123 || usage.CacheReadInputTokens != 12 || usage.OutputTokens != 45 || usage.TotalTokens != 180 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}

func TestBuildRequestMessages_UserContentParts(t *testing.T) {
	source := []llmsvc.ChatMessage{
		{
			Role: "user",
			ContentParts: []llmsvc.ChatMessageContentPart{
				{Type: llmsvc.ChatMessageContentPartTypeText, Text: "请分析附件"},
				{Type: llmsvc.ChatMessageContentPartTypeImage, ImageURL: "data:image/png;base64,aW1hZ2UtYnl0ZXM="},
				{Type: llmsvc.ChatMessageContentPartTypeAudio, InputAudioData: "YXVkaW8tYnl0ZXM=", InputAudioFormat: "mp3"},
				{Type: llmsvc.ChatMessageContentPartTypeFile, FileDataBase64: "ZmlsZS1ieXRlcw==", Filename: "notes.bin"},
			},
		},
	}

	msgs := buildRequestMessages(source, true, llmsvc.ThinkingPlan{})
	raw, err := json.Marshal(msgs)
	if err != nil {
		t.Fatalf("marshal messages failed: %v", err)
	}
	got := string(raw)
	if !strings.Contains(got, `"type":"image_url"`) || !strings.Contains(got, `"url":"data:image/png;base64,aW1hZ2UtYnl0ZXM="`) {
		t.Fatalf("expected image content part in payload, got: %s", got)
	}
	if !strings.Contains(got, `"type":"input_audio"`) || !strings.Contains(got, `"format":"mp3"`) {
		t.Fatalf("expected audio content part in payload, got: %s", got)
	}
	if !strings.Contains(got, `"type":"file"`) || !strings.Contains(got, `"file_data":"ZmlsZS1ieXRlcw=="`) || !strings.Contains(got, `"filename":"notes.bin"`) {
		t.Fatalf("expected file content part in payload, got: %s", got)
	}
}

func TestBuildAssistantMessageParamPreservesReasoningContentWithToolCalls(t *testing.T) {
	msgs := buildRequestMessages([]llmsvc.ChatMessage{{
		Role:             "assistant",
		Content:          "I need a tool.",
		ReasoningContent: "Need to inspect before answering.",
		ToolCalls: []llmsvc.ToolCallInfo{{
			ID:        "call-1",
			Name:      "exec__run",
			Arguments: `{"command":"pwd"}`,
		}},
	}}, true, llmsvc.ThinkingPlan{})

	raw, err := json.Marshal(msgs)
	if err != nil {
		t.Fatalf("marshal messages failed: %v", err)
	}
	got := string(raw)
	if !strings.Contains(got, `"reasoning_content":"Need to inspect before answering."`) {
		t.Fatalf("expected reasoning_content extra field in tool-call assistant message, got: %s", got)
	}
	if !strings.Contains(got, `"tool_calls"`) {
		t.Fatalf("expected tool_calls to be preserved, got: %s", got)
	}
}

func TestBuildAssistantMessageParamPreservesReasoningOnlyAssistantMessage(t *testing.T) {
	msgs := buildRequestMessages([]llmsvc.ChatMessage{{
		Role:             "assistant",
		ReasoningContent: "Reasoning-only compatible response.",
	}}, true, llmsvc.ThinkingPlan{})

	raw, err := json.Marshal(msgs)
	if err != nil {
		t.Fatalf("marshal messages failed: %v", err)
	}
	got := string(raw)
	if !strings.Contains(got, `"role":"assistant"`) {
		t.Fatalf("expected assistant message to be retained, got: %s", got)
	}
	if !strings.Contains(got, `"reasoning_content":"Reasoning-only compatible response."`) {
		t.Fatalf("expected reasoning_content extra field, got: %s", got)
	}
}

func TestOutputBudgetProtocolAndModel(t *testing.T) {
	for _, tc := range []struct {
		name, provider, model, tokenField string
		deepseek                          bool
	}{
		{"generic compatible", llmsvc.ProviderOpenAI, "custom-model", "max_tokens", false},
		{"generic DeepSeek", llmsvc.ProviderOpenAI, "deepseek-flash", "max_tokens", true},
		{"native reasoning alias", llmsvc.ProviderOpenAI, "gpt-5-mini", "max_completion_tokens", false},
		{"o series alias", llmsvc.ProviderOpenAI, "o3", "max_completion_tokens", false},
		{"DeepSeek protocol", llmsvc.ProviderDeepSeek, "custom-model", "max_tokens", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				if body[tc.tokenField] != float64(384) {
					t.Errorf("output reserve not enforced: %+v", body)
				}
				other := "max_tokens"
				if tc.tokenField == other {
					other = "max_completion_tokens"
				}
				if _, ok := body[other]; ok {
					t.Error("conflicting output limit fields")
				}
				thinking, _ := body["thinking"].(map[string]any)
				if tc.deepseek && thinking["type"] != "disabled" {
					t.Error("DeepSeek off setting lost through generic protocol")
				}
				if !tc.deepseek && thinking != nil {
					t.Error("DeepSeek extension leaked into another model")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			_, err := NewOpenAIClient().StreamChatWithTools(context.Background(), llmsvc.ModelRuntimeConfig{Provider: tc.provider, BaseURL: server.URL, APIKey: "test", Model: tc.model, ContextSize: 8192, MaxOutputTokens: 384, ThinkingLevel: "off", Purpose: "compaction"}, []llmsvc.ChatMessage{{Role: "user", Content: "summarize"}}, nil, llmsvc.StreamCallbacks{})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDefaultOutputOmitsBothTokenLimits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		for _, field := range []string{"max_tokens", "max_completion_tokens"} {
			if _, ok := body[field]; ok {
				t.Errorf("unexpected %s: %v", field, body)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	for _, model := range []string{"custom-model", "gpt-5-mini"} {
		cfg, err := llmsvc.ResolveRequestConfig(llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, Model: model, BaseURL: server.URL, APIKey: "test", ThinkingLevel: "high"})
		if err != nil {
			t.Fatal(err)
		}
		if err := NewOpenAIClient().StreamChat(t.Context(), cfg, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOutputBudgetEndpointCompatibility(t *testing.T) {
	for _, tc := range []struct {
		base, model string
		want        bool
	}{
		{"https://api.openai.com/v1", "deployment-alias", true},
		{"https://example.com/v1", "deployment-alias", false},
		{"https://example.com/v1", "gpt-5-mini", true},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1", "gpt-5-alias", false},
	} {
		if got := llmsvc.ResolveCapabilities(llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, BaseURL: tc.base, Model: tc.model}).UsesMaxCompletionTokens; got != tc.want {
			t.Errorf("%s %s: completion field=%v want=%v", tc.base, tc.model, got, tc.want)
		}
	}
}

func TestAzureStreamingUsesAPIKeyAndCustomHeaders(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "ambient-secret")
	for _, tc := range []struct {
		name, preset, key, authorization, azureKey string
	}{
		{"azure", "azure", "azure-secret", "", "azure-secret"},
		{"openai", "", "openai-secret", "Bearer openai-secret", ""},
		{"keyless", "", "no-key-required", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/openai/v1/chat/completions" || r.Header.Get("Api-Key") != tc.azureKey ||
					r.Header.Get("Authorization") != tc.authorization || r.Header.Get("X-Route") != "test-route" {
					t.Errorf("unexpected request: %s %#v", r.URL, r.Header)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			_, err := NewOpenAIClient().StreamChatWithTools(context.Background(), llmsvc.ModelRuntimeConfig{
				Provider: llmsvc.ProviderOpenAI, PresetID: tc.preset, BaseURL: server.URL + "/openai/v1", Model: "test", APIKey: tc.key,
				Headers: map[string]string{"X-Route": "test-route"},
			}, []llmsvc.ChatMessage{{Role: "user", Content: "hi"}}, nil, llmsvc.StreamCallbacks{})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
