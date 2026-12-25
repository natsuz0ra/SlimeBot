package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"slimebot/internal/services/llm"
)

func TestDefaultOutputOmitsGeminiLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			GenerationConfig map[string]any `json:"generationConfig"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if _, ok := body.GenerationConfig["maxOutputTokens"]; ok || body.GenerationConfig["thinkingConfig"] == nil {
			t.Errorf("unexpected config: %v", body.GenerationConfig)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeEvent(w, `{"candidates":[{"content":{"parts":[{"text":"done"}]},"finishReason":"STOP"}]}`)
	}))
	defer server.Close()
	cfg := llm.ModelRuntimeConfig{BaseURL: server.URL, Model: "gemini-2.5-flash", APIKey: "test", ThinkingLevel: "low"}
	if _, err := NewGeminiClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{}); err != nil {
		t.Fatal(err)
	}
}

func TestStreamGeminiTextThinkingAndTools(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/proxy/models/tenant/gemini%20alias:streamGenerateContent" ||
			r.URL.Query().Get("alt") != "sse" || r.Header.Get("X-Goog-Api-Key") != "override" || r.Header.Get("X-Route") != "my-route" {
			t.Errorf("unexpected request: %s %s %#v", r.Method, r.URL, r.Header)
		}
		var input request
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if input.SystemInstruction == nil || len(input.SystemInstruction.Parts) != 2 ||
			input.SystemInstruction.Parts[0].Text != "system" || input.SystemInstruction.Parts[1].Text != "developer" {
			t.Errorf("system instructions: %+v", input.SystemInstruction)
		}
		thinking := input.GenerationConfig.ThinkingConfig
		if thinking == nil || thinking.IncludeThoughts == nil || !*thinking.IncludeThoughts ||
			thinking.ThinkingBudget == nil || *thinking.ThinkingBudget != 4096 || input.GenerationConfig.MaxOutputTokens != 512 {
			t.Errorf("generation config: %+v", input.GenerationConfig)
		}
		if len(input.Tools) != 1 || len(input.Tools[0].FunctionDeclarations) != 1 {
			t.Errorf("tool definitions: %+v", input.Tools)
		} else {
			params := input.Tools[0].FunctionDeclarations[0].Parameters
			if _, found := params["$schema"]; found {
				t.Errorf("schema metadata remained: %+v", params)
			}
			properties := params["properties"].(map[string]any)
			property := properties["additionalProperties"].(map[string]any)
			if _, found := property["additionalProperties"]; found || property["type"] != "object" {
				t.Errorf("nested schema: %+v", property)
			}
		}
		if len(input.Contents) == 0 || len(input.Contents[0].Parts) != 4 {
			t.Errorf("missing user content: %+v", input.Contents)
		} else {
			for i, expected := range []string{"image/png", "audio/mpeg", "application/pdf"} {
				p := input.Contents[0].Parts[i+1]
				if p.InlineData == nil || p.InlineData.MIMEType != expected || p.InlineData.Data != "YWJj" {
					t.Errorf("unexpected media part: %+v", p.InlineData)
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if requests == 1 {
			writeEvent(w, `{"candidates":[{"content":{"parts":[{"text":"planning ","thought":true},{"text":"I will check."}]}}]}`)
			writeEvent(w, `{"candidates":[{"content":{"parts":[{"functionCall":{"id":"gemini-id","name":"lookup","args":{"query":"first"}},"thoughtSignature":"dGVzdA=="},{"functionCall":{"name":"lookup","args":{"query":"second"}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":46,"candidatesTokenCount":8,"thoughtsTokenCount":10,"cachedContentTokenCount":12,"totalTokenCount":64}}`)
			return
		}
		if len(input.Contents) != 3 || len(input.Contents[1].Parts) != 3 || len(input.Contents[2].Parts) != 2 {
			t.Errorf("tool turns were not grouped: %+v", input.Contents)
		} else {
			call := input.Contents[1].Parts[1]
			first, second := input.Contents[2].Parts[0].FunctionResponse, input.Contents[2].Parts[1].FunctionResponse
			if input.Contents[1].Role != "model" || input.Contents[2].Role != "user" || call.ThoughtSignature != "dGVzdA==" ||
				call.FunctionCall.ID != "gemini-id" || first.ID != "gemini-id" || first.Name != "lookup" || first.Response["value"] != "one" ||
				second.Name != "lookup" || second.Response["result"] != "plain text" {
				t.Errorf("invalid tool replay: %+v %+v %+v", call, first, second)
			}
		}
		writeEvent(w, `{"candidates":[{"content":{"parts":[{"text":"All done."}]},"finishReason":"STOP"}]}`)
		writeEvent(w, "[DONE]")
	}))
	defer server.Close()

	cfg := llm.ModelRuntimeConfig{Provider: llm.ProviderGemini, BaseURL: server.URL + "/proxy", Model: "models/tenant/gemini alias", APIKey: "primary", ThinkingLevel: "low", MaxOutputTokens: 512,
		Headers: map[string]string{"X-Goog-Api-Key": "override", "X-Route": "my-route"}}
	messages := []llm.ChatMessage{
		{Role: "system", Content: "system"}, {Role: "developer", Content: "developer"},
		{Role: "user", ContentParts: []llm.ChatMessageContentPart{
			{Type: llm.ChatMessageContentPartTypeText, Text: "look up"},
			{Type: llm.ChatMessageContentPartTypeImage, ImageURL: "data:image/png;base64,YWJj"},
			{Type: llm.ChatMessageContentPartTypeAudio, InputAudioData: "YWJj", InputAudioFormat: "mp3"},
			{Type: llm.ChatMessageContentPartTypeFile, FileDataBase64: "YWJj", Filename: "test.pdf"},
		}},
	}
	defs := []llm.ToolDef{{Name: "lookup", Parameters: map[string]any{
		"type": "object", "$schema": "ignore",
		"properties": map[string]any{"additionalProperties": map[string]any{"type": "object", "additionalProperties": false}},
	}}}
	var text, thoughts strings.Builder
	stream := llm.StreamCallbacks{
		OnChunk:         func(chunk string) error { text.WriteString(chunk); return nil },
		OnThinkingChunk: func(chunk string) error { thoughts.WriteString(chunk); return nil },
	}
	client := NewGeminiClient()
	result, err := client.StreamChatWithTools(context.Background(), cfg, messages, defs, stream)
	if err != nil {
		t.Fatal(err)
	}
	if result.Type != llm.StreamResultToolCalls || len(result.ToolCalls) != 2 || result.ToolCalls[0].ID != "call_1" ||
		result.ToolCalls[1].ID != "call_2" || text.String() != "I will check." || thoughts.String() != "planning " {
		t.Fatalf("unexpected first response: %+v, %q %q", result, text.String(), thoughts.String())
	}
	if result.TokenUsage == nil || *result.TokenUsage != (llm.TokenUsage{InputTokens: 46, OutputTokens: 18, CacheReadInputTokens: 12, TotalTokens: 64}) {
		t.Fatalf("unexpected token usage: %+v", result.TokenUsage)
	}
	messages = append(messages, result.AssistantMessage,
		llm.ChatMessage{Role: "tool", ToolCallID: "call_1", Content: `{"value":"one"}`},
		llm.ChatMessage{Role: "tool", ToolCallID: "call_2", Content: "plain text"},
	)
	last, err := client.StreamChatWithTools(context.Background(), cfg, messages, defs, stream)
	if err != nil || last.Type != llm.StreamResultText || last.FinishReason != "stop" || last.AssistantMessage.Content != "All done." {
		t.Fatalf("unexpected second response: %+v, %v", last, err)
	}
}

func TestGeminiClassifiesContextErrors(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				const payload = `{"error":{"message":"The input token count exceeds the maximum."}}`
				if streaming {
					writeEvent(w, payload)
				} else {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, payload)
				}
			}))
			defer server.Close()
			_, err := NewGeminiClient().StreamChatWithTools(context.Background(), llm.ModelRuntimeConfig{BaseURL: server.URL, Model: "gemini"},
				[]llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{})
			if !llm.IsContextWindowExceeded(err) {
				t.Fatalf("expected context error, got %v", err)
			}
		})
	}
}

func TestGeminiStreamCompletion(t *testing.T) {
	const (
		text         = `{"candidates":[{"content":{"parts":[{"text":"Hello"}]}}]}`
		stop         = `{"candidates":[{"finishReason":"STOP"}]}`
		maxTokens    = `{"candidates":[{"finishReason":"MAX_TOKENS"}]}`
		unspecified  = `{"candidates":[{"finishReason":"FINISH_REASON_UNSPECIFIED"}]}`
		usage        = `{"usageMetadata":{"candidatesTokenCount":4}}`
		emptyPart    = `{"candidates":[{"content":{"parts":[{}]}}]}`
		unnamedCall  = `{"candidates":[{"content":{"parts":[{"functionCall":{"args":{}}}]}}]}`
		partialFrame = `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup","args":{"query":`
		incomplete   = "Model stream ended before completion"
	)
	for _, tc := range []struct {
		name       string
		events     []string
		wantFinish string
		wantError  string
	}{
		{"keeps finish reason through trailing frames", []string{text, stop, unspecified, usage}, "stop", ""},
		{"preserves token limit reason", []string{text, maxTokens}, "length", ""},
		{"done marker with output", []string{text, "[DONE]"}, "stop", ""},
		{"partial text", []string{text}, "", incomplete},
		{"partial text with usage", []string{text, usage}, "", incomplete},
		{"unspecified reason", []string{text, unspecified}, "", incomplete},
		{"done marker with empty content", []string{emptyPart, "[DONE]"}, "", incomplete},
		{"usage without candidate", []string{usage}, "", "Gemini stream returned no candidate"},
		{"unnamed function call", []string{unnamedCall, stop}, "", "Gemini stream returned a function call without a name"},
		{"truncated function call frame", []string{text, partialFrame}, "", "decode Gemini stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stream strings.Builder
			for _, event := range tc.events {
				writeEvent(&stream, event)
			}
			result, err := readStream(strings.NewReader(stream.String()), 0, llm.StreamCallbacks{})
			if tc.wantError != "" {
				if result != nil || err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("expected error %q, got result=%+v err=%v", tc.wantError, result, err)
				}
				return
			}
			if err != nil || result == nil || result.FinishReason != tc.wantFinish || result.AssistantMessage.Content != "Hello" {
				t.Fatalf("expected finish reason %q and text, got result=%+v err=%v", tc.wantFinish, result, err)
			}
		})
	}
}

func writeEvent(w io.Writer, data string) {
	fmt.Fprintf(w, "data: %s\n\n", data)
}

func TestGeminiBareRootAndV1FallbackToV1Beta(t *testing.T) {
	for _, tc := range []struct {
		name      string
		suffix    string
		wantPaths []string
	}{
		{"bare-root-adds-v1beta", "", []string{"/v1beta/models/gemini-2.5-pro:streamGenerateContent"}},
		{"v1-404-falls-back-to-v1beta", "/v1", []string{"/v1/models/gemini-2.5-pro:streamGenerateContent", "/v1beta/models/gemini-2.5-pro:streamGenerateContent"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				if r.URL.Path != "/v1beta/models/gemini-2.5-pro:streamGenerateContent" {
					w.WriteHeader(http.StatusNotFound)
					fmt.Fprint(w, `{"error":{"message":"magpie serves /v1beta/models/*","type":"not_found_error"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				writeEvent(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
			}))
			defer server.Close()

			res, err := NewGeminiClient().StreamChatWithTools(context.Background(), llm.ModelRuntimeConfig{
				Provider: llm.ProviderGemini,
				BaseURL:  server.URL + tc.suffix,
				Model:    "gemini-2.5-pro",
				APIKey:   "magpie-key",
			}, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{})
			if err != nil || res == nil || res.AssistantMessage.Content != "ok" {
				t.Fatalf("StreamChatWithTools = %+v, err=%v, paths=%v", res, err, paths)
			}
			if strings.Join(paths, ",") != strings.Join(tc.wantPaths, ",") {
				t.Fatalf("paths = %v, want %v", paths, tc.wantPaths)
			}
		})
	}
}

func TestGeminiRelayAuthRetry(t *testing.T) {
	for _, tc := range []struct {
		name, auth string
		success    bool
		calls      int
	}{
		{"bearer relay", "", true, 2}, {"explicit auth", "Bearer custom", false, 1}, {"both refused", "", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					if r.Header.Get("X-Goog-Api-Key") != "relay-key" || r.Header.Get("Authorization") != tc.auth {
						t.Error("incorrect initial credentials")
					}
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.Header.Get("X-Goog-Api-Key") != "" || r.Header.Get("Authorization") != "Bearer relay-key" {
					t.Error("incorrect retry credentials")
				}
				if !tc.success {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				writeEvent(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
			}))
			defer server.Close()
			cfg := llm.ModelRuntimeConfig{BaseURL: server.URL, Model: "gemini-2.5-pro", APIKey: "relay-key"}
			if tc.auth != "" {
				cfg.Headers = map[string]string{"Authorization": tc.auth}
			}
			res, err := NewGeminiClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{})
			if calls != tc.calls || (err == nil) != tc.success || (tc.success && res.AssistantMessage.Content != "ok") {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}
