package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/logging"
	llmsvc "slimebot/internal/services/llm"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"
)

// OpenAIClient wraps an OpenAI-compatible HTTP API client and implements llmsvc.Provider.
type OpenAIClient struct {
	Client *http.Client
}

func NewOpenAIClient() *OpenAIClient {
	return &OpenAIClient{Client: llmsvc.NewStreamingHTTPClient()}
}

// StreamChat starts a streaming chat request without tools (legacy compatibility).
func (c *OpenAIClient) StreamChat(ctx context.Context, modelConfig llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, onChunk func(string) error) error {
	result, err := c.StreamChatWithTools(ctx, modelConfig, messages, nil, llmsvc.StreamCallbacks{OnChunk: onChunk})
	if err != nil {
		return err
	}
	if result.Type == llmsvc.StreamResultToolCalls {
		return fmt.Errorf("The model unexpectedly returned tool calls while tools are disabled.")
	}
	return nil
}

// StreamChatWithTools starts a streaming chat with function calling; implements llmsvc.Provider.
func (c *OpenAIClient) StreamChatWithTools(
	ctx context.Context,
	modelConfig llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	toolDefs []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	var configErr error
	modelConfig, configErr = llmsvc.ResolveRequestConfig(modelConfig)
	if configErr != nil {
		return nil, configErr
	}
	target := llmsvc.ResolveInferenceEndpoint(ctx, modelConfig)
	model := modelConfig.Model
	opts := []option.RequestOption{
		option.WithBaseURL(target.BaseURL),
		option.WithHTTPClient(c.Client),
		option.WithHeaderDel("Authorization"),
	}
	if callbacks.DisableSDKRetries {
		opts = append(opts, option.WithMaxRetries(0))
	}
	for name, value := range target.Headers {
		opts = append(opts, option.WithHeader(name, value))
	}
	client := openai.NewClient(opts...)

	capabilities := llmsvc.ResolveCapabilities(modelConfig)
	requestMessages := buildRequestMessages(messages, capabilities.SupportsDeveloperRole, llmsvc.ThinkingPlan{})
	if len(requestMessages) == 0 {
		return nil, fmt.Errorf("Request messages are empty.")
	}

	params := openai.ChatCompletionNewParams{
		Messages: requestMessages,
		Model:    openai.ChatModel(model),
		StreamOptions: openai.ChatCompletionStreamOptionsParam{
			IncludeUsage: openai.Bool(true),
		},
		//Temperature: openai.Float(modelConfig.Temperature),
	}

	if !modelConfig.UnboundedOutput && modelConfig.MaxOutputTokens > 0 {
		if capabilities.UsesMaxCompletionTokens {
			params.MaxCompletionTokens = openai.Int(int64(modelConfig.MaxOutputTokens))
		} else {
			params.MaxTokens = openai.Int(int64(modelConfig.MaxOutputTokens))
		}
	}

	if len(toolDefs) > 0 {
		params.Tools = buildToolParams(toolDefs)
	}

	cache := &llmsvc.ThinkingRefusals
	promptCache := llmsvc.PlanPromptCache(ctx, modelConfig, messages, toolDefs)
	openCode := llmsvc.OpenCodeEndpoint(target.BaseURL) != ""
	bareBackoff := [...]time.Duration{500 * time.Millisecond, 1500 * time.Millisecond}
	for retries, bareRetries := 0, 0; ; {
		plan := llmsvc.ResolveThinkingPlan(modelConfig, cache)
		attempt := params
		if !modelConfig.UnboundedOutput && modelConfig.MaxOutputTokens > 0 {
			useCompletion := capabilities.UsesMaxCompletionTokens
			if cache.Has(modelConfig, "use_max_completion_tokens") {
				useCompletion = true
			} else if cache.Has(modelConfig, "use_max_tokens") {
				useCompletion = false
			}
			if useCompletion {
				attempt.MaxCompletionTokens = openai.Int(int64(modelConfig.MaxOutputTokens))
				attempt.MaxTokens = param.Opt[int64]{}
			} else {
				attempt.MaxTokens = openai.Int(int64(modelConfig.MaxOutputTokens))
				attempt.MaxCompletionTokens = param.Opt[int64]{}
			}
		}
		if plan.ReplayDeepSeek || plan.ReplayMiniMax || promptCache.Explicit {
			attempt.Messages = buildRequestMessages(messages, capabilities.SupportsDeveloperRole, plan, promptCache)
		}
		if promptCache.Key != "" {
			attempt.PromptCacheKey = openai.String(promptCache.Key)
		}
		applyThinkingPlan(&attempt, plan)
		var response *http.Response
		result, sawStreamEvent, err := streamChatCompletion(ctx, client, attempt, callbacks, option.WithResponseInto(&response))
		if err == nil {
			result.PromptCacheTTL = promptCache.TTL
			return result, nil
		}
		err = llmsvc.WithRetryStatus(err, response)
		if !sawStreamEvent && openCode && isOpenCodeBareBadRequest(response) {
			if bareRetries == len(bareBackoff) {
				return nil, fmt.Errorf("OpenCode returned HTTP 400 without error details: %w", err)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(bareBackoff[bareRetries]):
			}
			bareRetries++
			continue
		}
		var upstream *openai.Error
		if sawStreamEvent || !errors.As(err, &upstream) {
			return nil, target.ClassifyError(err)
		}
		if promptCache.Downgrade(upstream.StatusCode, upstream.RawJSON()) {
			continue
		}
		if retries >= llmsvc.MaxThinkingRetries {
			return nil, target.ClassifyError(err)
		}
		retries++
		if (upstream.StatusCode == 400 || upstream.StatusCode == 422) && params.StreamOptions.IncludeUsage.Valid() && isStreamUsageUnsupported(upstream) {
			params.StreamOptions = openai.ChatCompletionStreamOptionsParam{}
			continue
		}
		if !cache.Learn(modelConfig, plan, upstream.StatusCode, upstream.RawJSON()) {
			return nil, target.ClassifyError(err)
		}
	}
}

func isOpenCodeBareBadRequest(response *http.Response) bool {
	if response == nil || response.StatusCode != http.StatusBadRequest || response.Body == nil {
		return false
	}
	// The SDK buffers the response body but extracts only the nested "error" field.
	const maxBody = 64 << 10
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), response.Body), response.Body}
	var fields map[string]json.RawMessage
	if err != nil || len(body) > maxBody || json.Unmarshal(body, &fields) != nil || fields == nil {
		return false
	}
	for _, key := range []string{"error", "message", "msg", "code", "type", "param", "detail", "reason", "description"} {
		if _, exists := fields[key]; exists {
			return false
		}
	}
	return true
}

func streamChatCompletion(ctx context.Context, client openai.Client, params openai.ChatCompletionNewParams, callbacks llmsvc.StreamCallbacks, opts ...option.RequestOption) (*llmsvc.StreamResult, bool, error) {
	stream := client.Chat.Completions.NewStreaming(ctx, params, opts...)
	acc := openai.ChatCompletionAccumulator{}
	defer stream.Close()
	var textBuf, reasoningBuf strings.Builder
	emitText := func(value string) error {
		textBuf.WriteString(value)
		if callbacks.OnChunk != nil {
			return callbacks.OnChunk(value)
		}
		return nil
	}
	emitThought := func(value string) error {
		reasoningBuf.WriteString(value)
		if callbacks.OnThinkingChunk != nil {
			return callbacks.OnThinkingChunk(value)
		}
		return nil
	}
	parser := thoughtParser{onText: emitText, onThought: emitThought}
	var tokenUsage llmsvc.TokenUsage
	var chunkCount, idChanges int
	var finishReason string
	var hasChoice bool

	for stream.Next() {
		chunkCount++
		chunk := stream.Current()
		// The SDK rejects chunks whose ID differs from the accumulated ID.
		if acc.ID != "" && chunk.ID != acc.ID {
			idChanges++
			chunk.ID = acc.ID
		}
		acc.AddChunk(chunk)
		if usage := compatibleUsage(chunk.Usage); !usage.IsZero() {
			tokenUsage = usage
		}

		if len(chunk.Choices) > 0 {
			hasChoice = true
			choice := chunk.Choices[0]
			// Trailing empty deltas can clear the SDK's accumulated finish reason.
			if reason := strings.TrimSpace(string(choice.FinishReason)); reason != "" {
				finishReason = reason
			}

			delta := choice.Delta
			if len(delta.ToolCalls) > 0 && callbacks.OnToolCallDelta != nil {
				callbacks.OnToolCallDelta()
			}
			if reasoning := extractReasoningContent(delta); reasoning != "" {
				if err := emitThought(reasoning); err != nil {
					return nil, true, err
				}
			}
			if err := parser.feed(delta.Content, false); err != nil {
				return nil, true, err
			}
		}
	}
	sawStreamEvent := chunkCount > 0
	if err := stream.Err(); err != nil {
		return nil, sawStreamEvent, fmt.Errorf("Model request failed: %w", err)
	}

	if err := parser.feed("", true); err != nil {
		return nil, sawStreamEvent, err
	}
	if !hasChoice || len(acc.Choices) == 0 {
		return nil, sawStreamEvent, fmt.Errorf("Model stream ended without a completion")
	}
	choice := acc.Choices[0]
	if finishReason == "" {
		finishReason = strings.TrimSpace(string(choice.FinishReason))
	}
	if finishReason == "" {
		toolCallsComplete := true
		for _, tc := range choice.Message.ToolCalls {
			args := strings.TrimSpace(tc.Function.Arguments)
			if strings.TrimSpace(tc.Function.Name) == "" || (args != "" && !json.Valid([]byte(tc.Function.Arguments))) {
				toolCallsComplete = false
				break
			}
		}
		hasUsage := !tokenUsage.IsZero()
		usageConfirmsCompletion := hasUsage && (tokenUsage.OutputTokens > 0 || tokenUsage.TotalTokens > 0)
		hasOutput := textBuf.Len() > 0 || reasoningBuf.Len() > 0 || len(choice.Message.ToolCalls) > 0
		if !usageConfirmsCompletion || !hasOutput || !toolCallsComplete {
			logging.Warn("openai_stream_incomplete", "model", params.Model, "chunks", chunkCount,
				"text_bytes", textBuf.Len(), "reasoning_bytes", reasoningBuf.Len(), "tool_calls", len(choice.Message.ToolCalls),
				"has_usage", hasUsage, "id_changes", idChanges)
			return nil, sawStreamEvent, fmt.Errorf("Model stream ended before completion")
		}
		finishReason = "stop"
		if len(choice.Message.ToolCalls) > 0 {
			finishReason = "tool_calls"
		}
		logging.Warn("openai_stream_inferred_finish", "model", params.Model, "chunks", chunkCount,
			"inferred", finishReason, "output_tokens", tokenUsage.OutputTokens, "id_changes", idChanges)
	}
	if len(choice.Message.ToolCalls) > 0 {
		var calls []llmsvc.ToolCallInfo
		for _, tc := range choice.Message.ToolCalls {
			args := tc.Function.Arguments
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			calls = append(calls, llmsvc.ToolCallInfo{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: args,
			})
		}
		return &llmsvc.StreamResult{
			FinishReason: finishReason,
			Type:         llmsvc.StreamResultToolCalls,
			TokenUsage:   nonZeroUsage(tokenUsage),
			ToolCalls:    calls,
			AssistantMessage: llmsvc.ChatMessage{
				Role:             "assistant",
				Content:          textBuf.String(),
				ToolCalls:        calls,
				ReasoningContent: reasoningBuf.String(),
			},
		}, sawStreamEvent, nil
	}

	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText, FinishReason: finishReason, TokenUsage: nonZeroUsage(tokenUsage), AssistantMessage: llmsvc.ChatMessage{Role: "assistant", Content: textBuf.String(), ReasoningContent: reasoningBuf.String()}}, sawStreamEvent, nil
}

func tokenUsageFromOpenAIChunkUsage(promptTokens, cachedTokens, completionTokens, totalTokens int64) llmsvc.TokenUsage {
	return llmsvc.TokenUsage{
		InputTokens:          int(promptTokens),
		OutputTokens:         int(completionTokens),
		CacheReadInputTokens: int(cachedTokens),
		TotalTokens:          int(totalTokens),
	}
}

func nonZeroUsage(usage llmsvc.TokenUsage) *llmsvc.TokenUsage {
	if usage.IsZero() {
		return nil
	}
	return &usage
}

func isStreamUsageUnsupported(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "stream_options") || strings.Contains(msg, "include_usage")
}

func applyThinkingPlan(params *openai.ChatCompletionNewParams, plan llmsvc.ThinkingPlan) {
	params.ReasoningEffort = shared.ReasoningEffort(plan.ReasoningEffort)
	fields := map[string]any{}
	if plan.ChatThinking != "" {
		fields["thinking"] = map[string]string{"type": plan.ChatThinking}
	}
	if plan.EnableThinking != nil {
		fields["enable_thinking"] = *plan.EnableThinking
	}
	if plan.ChatBudget != nil {
		fields["thinking_budget"] = *plan.ChatBudget
	}
	if plan.StepFunReasoningFormat != "" {
		fields["reasoning_format"] = plan.StepFunReasoningFormat
	}
	if plan.GeminiExtraBody {
		config := map[string]any{}
		if plan.IncludeThoughts != nil {
			config["include_thoughts"] = *plan.IncludeThoughts
		}
		if plan.GeminiLevel != "" {
			config["thinking_level"] = plan.GeminiLevel
		}
		if plan.GeminiBudget != nil {
			config["thinking_budget"] = *plan.GeminiBudget
		}
		fields["extra_body"] = map[string]any{"google": map[string]any{"thinking_config": config}}
	}
	if len(fields) > 0 {
		params.SetExtraFields(fields)
	}
}

func extractReasoningContent(delta openai.ChatCompletionChunkChoiceDelta) string {
	for _, key := range []string{"reasoning_content", "reasoning", "reasoning_text"} {
		var reasoning string
		if err := json.Unmarshal([]byte(delta.JSON.ExtraFields[key].Raw()), &reasoning); err == nil && reasoning != "" {
			return reasoning
		}
	}
	return ""
}

// buildRequestMessages converts internal ChatMessages to SDK message params.
func buildRequestMessages(messages []llmsvc.ChatMessage, supportDeveloperRole bool, plan llmsvc.ThinkingPlan, caching ...llmsvc.PromptCachePlan) []openai.ChatCompletionMessageParamUnion {
	var result []openai.ChatCompletionMessageParamUnion
	var markers map[int]bool
	if len(caching) > 0 && caching[0].Explicit {
		markers = cacheMessageIndices(messages, caching[0])
	}
	for i, msg := range messages {
		content := msg.Content

		switch strings.ToLower(strings.TrimSpace(msg.Role)) {
		case "system":
			if content == "" {
				continue
			}
			result = append(result, openai.SystemMessage(content))
		case "assistant":
			if plan.ReplayMiniMax && msg.ReasoningContent != "" {
				content = "<think>" + msg.ReasoningContent + "</think>" + content
				msg.ReasoningContent = ""
			}
			if plan.ReplayDeepSeek && msg.ReasoningContent == "" &&
				(len(msg.ToolCalls) > 0 || i > 0 && strings.EqualFold(messages[i-1].Role, "tool")) {
				msg.ReasoningContent = " "
			}
			ap := buildAssistantMessageParam(msg, content)
			if ap == nil {
				continue
			}
			result = append(result, openai.ChatCompletionMessageParamUnion{OfAssistant: ap})
		case "tool":
			result = append(result, openai.ToolMessage(msg.Content, msg.ToolCallID))
		case "developer":
			if content == "" {
				continue
			}
			if supportDeveloperRole {
				result = append(result, openai.DeveloperMessage(content))
			} else {
				result = append(result, openai.SystemMessage(content))
			}
		case "user":
			if len(msg.ContentParts) > 0 {
				userParts := buildRequestUserContentParts(msg.ContentParts)
				if len(userParts) > 0 {
					result = append(result, openai.UserMessage(userParts))
					if markers[i] {
						markCachedMessage(&result[len(result)-1], caching[0].TTL)
					}
					continue
				}
			}
			if content == "" {
				continue
			}
			result = append(result, openai.UserMessage(content))
		default:
			if content == "" {
				continue
			}
			result = append(result, openai.UserMessage(content))
		}
		if markers[i] {
			markCachedMessage(&result[len(result)-1], caching[0].TTL)
		}
	}
	return result
}

// buildAssistantMessageParam builds the SDK assistant message param, including
// reasoning_content via SetExtraFields when present (required by DeepSeek).
func buildAssistantMessageParam(msg llmsvc.ChatMessage, content string) *openai.ChatCompletionAssistantMessageParam {
	if len(msg.ToolCalls) > 0 {
		var toolCalls []openai.ChatCompletionMessageToolCallUnionParam
		for _, tc := range msg.ToolCalls {
			toolCalls = append(toolCalls, openai.ChatCompletionMessageToolCallUnionParam{
				OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
					ID: tc.ID,
					Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
						Name:      tc.Name,
						Arguments: domain.WireToolArguments(tc.Arguments),
					},
				},
			})
		}
		ap := &openai.ChatCompletionAssistantMessageParam{
			Content:   openai.ChatCompletionAssistantMessageParamContentUnion{OfString: openai.String(content)},
			ToolCalls: toolCalls,
		}
		if msg.ReasoningContent != "" {
			ap.SetExtraFields(map[string]any{"reasoning_content": msg.ReasoningContent})
		}
		return ap
	}

	if content == "" && msg.ReasoningContent == "" {
		return nil
	}
	ap := &openai.ChatCompletionAssistantMessageParam{
		Content: openai.ChatCompletionAssistantMessageParamContentUnion{OfString: openai.String(content)},
	}
	if msg.ReasoningContent != "" {
		ap.SetExtraFields(map[string]any{"reasoning_content": msg.ReasoningContent})
	}
	return ap
}

// buildRequestUserContentParts converts multimodal ContentParts to OpenAI user content parts (image/audio/file blocks).
func buildRequestUserContentParts(parts []llmsvc.ChatMessageContentPart) []openai.ChatCompletionContentPartUnionParam {
	result := make([]openai.ChatCompletionContentPartUnionParam, 0, len(parts))
	for _, part := range parts {
		switch part.Type {
		case llmsvc.ChatMessageContentPartTypeText:
			text := part.Text
			if text == "" {
				continue
			}
			result = append(result, openai.TextContentPart(text))
		case llmsvc.ChatMessageContentPartTypeImage:
			imageURL := strings.TrimSpace(part.ImageURL)
			if imageURL == "" {
				continue
			}
			image := openai.ChatCompletionContentPartImageImageURLParam{URL: imageURL}
			if detail := strings.TrimSpace(part.ImageDetail); detail != "" {
				image.Detail = detail
			}
			result = append(result, openai.ImageContentPart(image))
		case llmsvc.ChatMessageContentPartTypeAudio:
			data := strings.TrimSpace(part.InputAudioData)
			format := strings.TrimSpace(part.InputAudioFormat)
			if data == "" || format == "" {
				continue
			}
			result = append(result, openai.InputAudioContentPart(openai.ChatCompletionContentPartInputAudioInputAudioParam{
				Data:   data,
				Format: format,
			}))
		case llmsvc.ChatMessageContentPartTypeFile:
			fileData := strings.TrimSpace(part.FileDataBase64)
			if fileData == "" {
				continue
			}
			file := openai.ChatCompletionContentPartFileFileParam{
				FileData: openai.String(fileData),
			}
			if filename := strings.TrimSpace(part.Filename); filename != "" {
				file.Filename = openai.String(filename)
			}
			result = append(result, openai.FileContentPart(file))
		}
	}
	return result
}

func buildToolParams(defs []llmsvc.ToolDef) []openai.ChatCompletionToolUnionParam {
	var tools []openai.ChatCompletionToolUnionParam
	for _, def := range defs {
		tools = append(tools, openai.ChatCompletionFunctionTool(openai.FunctionDefinitionParam{
			Name:        def.Name,
			Description: openai.String(def.Description),
			Parameters:  openai.FunctionParameters(def.Parameters),
		}))
	}
	return tools
}
