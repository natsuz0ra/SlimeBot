package gemini

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"slimebot/internal/logging"
	"slimebot/internal/services/llm"
)

type GeminiClient struct {
	client *http.Client
}

func NewGeminiClient() *GeminiClient {
	return &GeminiClient{client: llm.NewStreamingHTTPClient()}
}

type request struct {
	Contents          []content        `json:"contents"`
	SystemInstruction *content         `json:"systemInstruction,omitempty"`
	Tools             []tool           `json:"tools,omitempty"`
	GenerationConfig  generationConfig `json:"generationConfig"`
}

type generationConfig struct {
	MaxOutputTokens int             `json:"maxOutputTokens,omitempty"`
	ThinkingConfig  *thinkingConfig `json:"thinkingConfig,omitempty"`
}

type thinkingConfig struct {
	IncludeThoughts *bool  `json:"includeThoughts,omitempty"`
	ThinkingBudget  *int   `json:"thinkingBudget,omitempty"`
	ThinkingLevel   string `json:"thinkingLevel,omitempty"`
}

type upstreamError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

type response struct {
	Candidates []struct {
		Content      content           `json:"content"`
		FinishReason string            `json:"finishReason"`
		Grounding    groundingMetadata `json:"groundingMetadata"`
	} `json:"candidates"`
	Usage *struct {
		Prompt     int `json:"promptTokenCount"`
		Candidates int `json:"candidatesTokenCount"`
		Thoughts   int `json:"thoughtsTokenCount"`
		Cached     int `json:"cachedContentTokenCount"`
		Total      int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Error *upstreamError `json:"error"`
}

func (c *GeminiClient) StreamChatWithTools(ctx context.Context, cfg llm.ModelRuntimeConfig, messages []llm.ChatMessage, defs []llm.ToolDef, callbacks llm.StreamCallbacks) (*llm.StreamResult, error) {
	cfg.Provider = llm.ProviderGemini
	cfg, err := llm.ResolveRequestConfig(cfg)
	if err != nil {
		return nil, err
	}
	system, contents, lastCallNumber, err := buildContents(messages)
	if err != nil {
		return nil, err
	}
	if len(contents) == 0 {
		return nil, fmt.Errorf("Gemini request messages are empty")
	}
	body := request{Contents: contents}
	if !cfg.UnboundedOutput {
		body.GenerationConfig.MaxOutputTokens = cfg.MaxOutputTokens
	}
	if len(system.Parts) > 0 {
		body.SystemInstruction = &system
	}
	segments := strings.Split(strings.TrimPrefix(cfg.Model, "models/"), "/")
	for i, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, fmt.Errorf("invalid Gemini model path %q", cfg.Model)
		}
		segments[i] = url.PathEscape(segment)
	}
	target := llm.ResolveInferenceEndpoint(ctx, cfg)
	baseURL := strings.TrimRight(target.BaseURL, "/")
	buildEndpoint := func(base string) string {
		return base + "/models/" + strings.Join(segments, "/") + ":streamGenerateContent?alt=sse"
	}
	endpoint := buildEndpoint(baseURL)
	v1FallbackTried := false
	cache := &llm.ThinkingRefusals
	for retries := 0; ; {
		plan := llm.ResolveThinkingPlan(cfg, cache)
		native := llm.ResolveWebSearchPlan(cfg, cache)
		body.Tools = buildTools(llm.WebSearchAttemptDefs(ctx, cfg, native, defs))
		if native == "google" {
			body.Tools = append(body.Tools, tool{GoogleSearch: &struct{}{}})
		}
		body.GenerationConfig.ThinkingConfig = nil
		if plan.GeminiLevel != "" || plan.GeminiBudget != nil {
			body.GenerationConfig.ThinkingConfig = &thinkingConfig{IncludeThoughts: plan.IncludeThoughts, ThinkingBudget: plan.GeminiBudget, ThinkingLevel: plan.GeminiLevel}
		}
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode Gemini request: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		for name, value := range target.Headers {
			req.Header.Set(name, value)
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			defer resp.Body.Close()
			return readStream(resp.Body, lastCallNumber, callbacks)
		}
		payload, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if err != nil {
			return nil, llm.WithRetryStatus(err, resp)
		}
		if resp.StatusCode == http.StatusUnauthorized {
			if headers, ok := llm.GeminiBearerFallback(target.Headers); ok {
				target.Headers = headers
				continue
			}
		}
		if resp.StatusCode == http.StatusNotFound && !v1FallbackTried && strings.HasSuffix(baseURL, "/v1") {
			v1FallbackTried = true
			baseURL = strings.TrimSuffix(baseURL, "/v1") + "/v1beta"
			endpoint = buildEndpoint(baseURL)
			continue
		}
		if cache.LearnWebSearch(cfg, native, resp.StatusCode, string(payload)) {
			continue
		}
		if retries >= llm.MaxThinkingRetries || !cache.Learn(cfg, plan, resp.StatusCode, string(payload)) {
			err := fmt.Errorf("Gemini HTTP %d: %s", resp.StatusCode, payload)
			return nil, target.ClassifyError(llm.WithRetryStatus(err, resp))
		}
		retries++
	}
}

type streamState struct {
	text, thoughts strings.Builder
	calls          []llm.ToolCallInfo
	callNumber     int
	usage          *llm.TokenUsage
	finish         string
	sawCandidate   bool
	search         llm.WebSearchActivity
}

func readStream(r io.Reader, lastCallNumber int, callbacks llm.StreamCallbacks) (*llm.StreamResult, error) {
	state := streamState{callNumber: lastCallNumber, search: llm.WebSearchActivity{Provider: "google"}}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 32<<10), 8<<20)
	var data bytes.Buffer
	done := false
	consume := func() error {
		if data.Len() == 0 {
			return nil
		}
		event := bytes.TrimSpace(data.Bytes())
		if bytes.Equal(event, []byte("[DONE]")) {
			done = true
			data.Reset()
			return nil
		}
		var frame response
		if err := json.Unmarshal(event, &frame); err != nil {
			return fmt.Errorf("decode Gemini stream: %w", err)
		}
		data.Reset()
		return state.apply(frame, callbacks)
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			if err := consume(); err != nil {
				return nil, err
			}
			if done {
				break
			}
		} else if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			if data.Len()+len(value) >= 8<<20 {
				return nil, fmt.Errorf("Gemini stream event exceeds size limit")
			}
			data.Write(bytes.TrimPrefix(value, []byte(" ")))
			data.WriteByte('\n')
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if err := consume(); err != nil {
		return nil, err
	}
	if !state.sawCandidate {
		return nil, fmt.Errorf("Gemini stream returned no candidate")
	}
	if state.finish == "" {
		hasOutput := state.text.Len() > 0 || state.thoughts.Len() > 0 || len(state.calls) > 0
		// Gemini usage metadata can accompany intermediate chunks.
		if !done || !hasOutput {
			logging.Warn("gemini_stream_incomplete", "done", done, "text_bytes", state.text.Len(),
				"thought_bytes", state.thoughts.Len(), "tool_calls", len(state.calls), "has_usage", state.usage != nil)
			return nil, fmt.Errorf("Model stream ended before completion")
		}
		state.finish = "stop"
	}
	result := &llm.StreamResult{
		FinishReason: state.finish, TokenUsage: state.usage, ToolCalls: state.calls,
		AssistantMessage: llm.ChatMessage{Role: "assistant", Content: state.text.String(), ReasoningContent: state.thoughts.String(), ToolCalls: state.calls},
	}
	if len(state.calls) > 0 {
		result.Type = llm.StreamResultToolCalls
	}
	if err := state.search.Attach(result, callbacks); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *streamState) apply(frame response, callbacks llm.StreamCallbacks) error {
	if frame.Error != nil {
		providerError := frame.Error
		message := providerError.Message
		if providerError.Status != "" && providerError.Code < 400 {
			message += " (" + providerError.Status + ")"
		}
		err := fmt.Errorf("Gemini stream error: %s", message)
		if providerError.Code >= 400 {
			return llm.ClassifyContextError(&llm.RetryableStatusError{StatusCode: providerError.Code, Err: err})
		}
		return llm.ClassifyContextError(err)
	}
	if frame.PromptFeedback.BlockReason != "" {
		return fmt.Errorf("Gemini blocked the prompt: %s", frame.PromptFeedback.BlockReason)
	}
	if u := frame.Usage; u != nil {
		s.usage = &llm.TokenUsage{InputTokens: u.Prompt, OutputTokens: u.Candidates + u.Thoughts, CacheReadInputTokens: u.Cached, TotalTokens: u.Total}
	}
	if len(frame.Candidates) == 0 {
		return nil
	}
	candidate := frame.Candidates[0]
	candidate.Grounding.record(&s.search)
	switch reason := strings.TrimSpace(candidate.FinishReason); reason {
	case "", "FINISH_REASON_UNSPECIFIED":
	case "MAX_TOKENS":
		s.finish = "length"
	default:
		s.finish = strings.ToLower(reason)
	}
	s.sawCandidate = s.sawCandidate || len(candidate.Content.Parts) > 0 || s.finish != ""
	for _, p := range candidate.Content.Parts {
		if call := p.FunctionCall; call != nil && !llm.IsNativeSearchToolName(call.Name) {
			if callbacks.OnToolCallDelta != nil {
				callbacks.OnToolCallDelta()
			}
			if strings.TrimSpace(call.Name) == "" {
				return fmt.Errorf("Gemini stream returned a function call without a name")
			}
			s.callNumber++
			args := "{}"
			if len(call.Args) > 0 {
				args = string(call.Args)
			}
			s.calls = append(s.calls, llm.ToolCallInfo{
				ID: "call_" + strconv.Itoa(s.callNumber), Name: call.Name, Arguments: args,
				ProviderCallID: call.ID, ThoughtSignature: p.ThoughtSignature,
			})
		}
		if p.Text == "" {
			continue
		}
		target, callback := &s.text, callbacks.OnChunk
		if p.Thought {
			target, callback = &s.thoughts, callbacks.OnThinkingChunk
		}
		target.WriteString(p.Text)
		if callback != nil {
			if err := callback(p.Text); err != nil {
				return err
			}
		}
	}
	return nil
}
