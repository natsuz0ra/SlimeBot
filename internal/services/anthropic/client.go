package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"slimebot/internal/logging"
	llmsvc "slimebot/internal/services/llm"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
)

// AnthropicClient wraps the Anthropic HTTP API and implements llmsvc.Provider.
type AnthropicClient struct {
	Client *http.Client
}

// NewAnthropicClient constructs a client with phase-scoped HTTP timeouts.
func NewAnthropicClient() *AnthropicClient {
	return &AnthropicClient{Client: llmsvc.NewStreamingHTTPClient()}
}

// StreamChatWithTools starts a streaming chat request with tool use; implements llmsvc.Provider.
func (c *AnthropicClient) StreamChatWithTools(
	ctx context.Context,
	modelConfig llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	toolDefs []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	modelConfig.Provider = llmsvc.ProviderAnthropic
	var configErr error
	modelConfig, configErr = llmsvc.ResolveRequestConfig(modelConfig)
	if configErr != nil {
		return nil, configErr
	}
	model := modelConfig.Model
	cache := &llmsvc.ThinkingRefusals
	var promptCache llmsvc.PromptCachePlan
	var cacheNative string
	cachePlanned := false
	var authProbes []string
	activeAuthProbe := ""
	for retries := 0; ; {
		attemptCfg := modelConfig
		if activeAuthProbe != "" {
			attemptCfg.AuthHeader = activeAuthProbe
		} else if attemptCfg.AuthHeader == "" {
			if learned := cache.LearnedAnthropicAuth(modelConfig); learned != "" {
				attemptCfg.AuthHeader = learned
			}
		}
		attemptTarget := llmsvc.ResolveInferenceEndpoint(ctx, attemptCfg)
		attemptOpts := []option.RequestOption{
			option.WithoutEnvironmentDefaults(),
			option.WithBaseURL(strings.TrimSuffix(attemptTarget.BaseURL, "/v1")),
			option.WithHTTPClient(c.Client),
			option.WithHeaderDel("X-Api-Key"),
			option.WithHeaderDel("Authorization"),
		}
		if callbacks.DisableSDKRetries {
			attemptOpts = append(attemptOpts, option.WithMaxRetries(0))
		}
		for name, value := range attemptTarget.Headers {
			attemptOpts = append(attemptOpts, option.WithHeader(name, value))
		}
		client := anthropic.NewClient(attemptOpts...)
		plan := llmsvc.ResolveThinkingPlan(modelConfig, cache)
		maxTokens := max(modelConfig.MaxOutputTokens, plan.BudgetTokens+1)
		if modelConfig.UnboundedOutput {
			maxTokens = llmsvc.DefaultOutputLimit(modelConfig)
			if plan.BudgetTokens > 0 {
				maxTokens = max(maxTokens, modelConfig.MaxOutputTokens, plan.BudgetTokens+8192)
			}
			maxTokens = min(maxTokens, modelConfig.ContextSize-1)
		}
		if maxTokens >= modelConfig.ContextSize {
			return nil, fmt.Errorf("Anthropic output budget %d exceeds context window %d", maxTokens, modelConfig.ContextSize)
		}
		native := llmsvc.ResolveWebSearchPlan(modelConfig, cache)
		attemptDefs := llmsvc.WebSearchAttemptDefs(ctx, modelConfig, native, toolDefs)
		if !cachePlanned || cacheNative != native {
			promptCache = llmsvc.PlanPromptCache(ctx, modelConfig, messages, attemptDefs)
			cacheNative, cachePlanned = native, true
		}
		system, apiMessages := buildCachedAnthropicMessages(messages, plan.ReplayDeepSeek, promptCache, len(attemptDefs) > 0)
		params := anthropic.MessageNewParams{
			MaxTokens: int64(maxTokens), Model: anthropic.Model(model), Messages: apiMessages, System: system,
		}
		if len(attemptDefs) > 0 {
			params.Tools = buildAnthropicTools(attemptDefs)
			if promptCache.Explicit {
				params.Tools[len(params.Tools)-1].OfTool.CacheControl = cacheMarker(promptCache.TTL)
			}
		}
		for _, tool := range llmsvc.NativeWebSearchTools(native) {
			params.Tools = append(params.Tools, param.Override[anthropic.ToolUnionParam](tool))
		}
		applyThinkingPlan(&params, plan)
		sawStreamEvent := false
		var response *http.Response
		result, err := streamMessages(ctx, client, params, callbacks, native, &sawStreamEvent, option.WithResponseInto(&response))
		if err == nil {
			if activeAuthProbe != "" {
				cache.RecordAnthropicAuth(modelConfig, activeAuthProbe)
			}
			result.PromptCacheTTL = promptCache.TTL
			return result, nil
		}
		err = llmsvc.WithRetryStatus(err, response)
		var upstream *anthropic.Error
		if sawStreamEvent || !errors.As(err, &upstream) {
			return nil, attemptTarget.ClassifyError(err)
		}
		if activeAuthProbe != "" {
			if upstream.StatusCode == http.StatusUnauthorized || upstream.StatusCode == http.StatusForbidden {
				if len(authProbes) > 0 {
					activeAuthProbe, authProbes = authProbes[0], authProbes[1:]
					continue
				}
				return nil, attemptTarget.ClassifyError(err)
			}
			// Authentication succeeded; keep the working header and continue handling the non-auth error.
			cache.RecordAnthropicAuth(modelConfig, activeAuthProbe)
			activeAuthProbe = ""
			authProbes = nil
		} else if modelConfig.AuthHeader == "" && cache.LearnedAnthropicAuth(modelConfig) == "" && llmsvc.BothAuthRefused(upstream.StatusCode, upstream.RawJSON()) {
			activeAuthProbe = "x-api-key"
			authProbes = []string{"bearer"}
			continue
		}
		if cache.LearnWebSearch(modelConfig, native, upstream.StatusCode, upstream.RawJSON()) {
			continue
		}
		if promptCache.Downgrade(upstream.StatusCode, upstream.RawJSON()) {
			continue
		}
		if retries >= llmsvc.MaxThinkingRetries ||
			!cache.Learn(modelConfig, plan, upstream.StatusCode, upstream.RawJSON()) {
			return nil, attemptTarget.ClassifyError(err)
		}
		retries++
	}
}

func applyThinkingPlan(params *anthropic.MessageNewParams, plan llmsvc.ThinkingPlan) {
	fields := map[string]any{}
	if plan.AnthropicMode != "" {
		thinking := map[string]any{"type": plan.AnthropicMode}
		if plan.BudgetTokens > 0 {
			thinking["budget_tokens"] = plan.BudgetTokens
		}
		if plan.AnthropicDisplay != "" {
			thinking["display"] = plan.AnthropicDisplay
		}
		fields["thinking"] = thinking
	}
	if plan.OutputEffort != "" {
		fields["output_config"] = map[string]string{"effort": plan.OutputEffort}
	}
	if len(fields) > 0 {
		params.SetExtraFields(fields)
	}
}

func streamMessages(ctx context.Context, client anthropic.Client, params anthropic.MessageNewParams, callbacks llmsvc.StreamCallbacks, native string, sawStreamEvent *bool, opts ...option.RequestOption) (*llmsvc.StreamResult, error) {
	stream := client.Messages.NewStreaming(ctx, params, opts...)
	defer stream.Close()

	activity := llmsvc.WebSearchActivity{Provider: native}
	if activity.Provider == "" {
		activity.Provider = "anthropic"
	}
	var serverSearch *pendingServerSearch

	// Streaming accumulation state
	var (
		textBuilder         strings.Builder
		thinkingBlocks      []llmsvc.ThinkingBlockInfo
		thinkingBuilder     strings.Builder
		thinkingSignature   strings.Builder
		redactedThinking    string
		toolUseBlocks       []pendingToolUse
		currentToolUseIdx   = -1
		inThinkingBlock     = false
		finishReason        string
		messageStopped      bool
		deltaHasOutputUsage bool
		tokenUsage          llmsvc.TokenUsage
		eventCount          int
	)

	finishThinkingBlock := func() {
		if !inThinkingBlock {
			return
		}
		thinking := thinkingBuilder.String()
		signature := thinkingSignature.String()
		if redactedThinking != "" || thinking != "" || signature != "" {
			thinkingBlocks = append(thinkingBlocks, llmsvc.ThinkingBlockInfo{
				Thinking:     thinking,
				Signature:    signature,
				RedactedData: redactedThinking,
			})
		}
		thinkingBuilder.Reset()
		thinkingSignature.Reset()
		redactedThinking = ""
		inThinkingBlock = false
	}

	for stream.Next() {
		eventCount++
		*sawStreamEvent = true
		event := stream.Current()

		switch event.Type {
		case "content_block_start":
			finishThinkingBlock()
			if serverSearch != nil {
				serverSearch.finish(&activity)
			}
			var serverBlock bool
			serverSearch, serverBlock = readAnthropicSearchBlock(event.ContentBlock.RawJSON(), &activity)
			if serverBlock {
				currentToolUseIdx = -1
				continue
			}
			if event.ContentBlock.Type == "thinking" || event.ContentBlock.Type == "redacted_thinking" {
				inThinkingBlock = true
				currentToolUseIdx = -1
				if event.ContentBlock.Type == "thinking" {
					initial := firstNonEmpty(event.ContentBlock.Thinking,
						extractRawStringField(event.ContentBlock.RawJSON(), "reasoning_content", "reasoning", "reasoning_text"))
					thinkingBuilder.WriteString(initial)
					if initial != "" && callbacks.OnThinkingChunk != nil {
						if err := callbacks.OnThinkingChunk(initial); err != nil {
							return nil, err
						}
					}
					thinkingSignature.WriteString(event.ContentBlock.Signature)
				} else {
					redactedThinking = event.ContentBlock.Data
				}
			} else if event.ContentBlock.Type == "tool_use" {
				if callbacks.OnToolCallDelta != nil {
					callbacks.OnToolCallDelta()
				}
				toolUseBlocks = append(toolUseBlocks, pendingToolUse{
					ID:          event.ContentBlock.ID,
					Name:        event.ContentBlock.Name,
					InitialJSON: initialToolInputJSON(event.RawJSON()),
				})
				currentToolUseIdx = len(toolUseBlocks) - 1
				inThinkingBlock = false
			} else {
				currentToolUseIdx = -1
				inThinkingBlock = false
				if event.ContentBlock.Type == "text" && event.ContentBlock.Text != "" {
					textBuilder.WriteString(event.ContentBlock.Text)
					if callbacks.OnChunk != nil {
						if err := callbacks.OnChunk(event.ContentBlock.Text); err != nil {
							return nil, err
						}
					}
				}
			}

		case "content_block_delta":
			if event.Delta.Type == "citations_delta" {
				readAnthropicCitationDelta(event.RawJSON(), &activity)
			}
			if event.Delta.Type == "input_json_delta" && serverSearch != nil {
				serverSearch.deltas.WriteString(event.Delta.PartialJSON)
			}
			if inThinkingBlock && event.Delta.Type == "thinking_delta" {
				thinkingDelta := firstNonEmpty(
					event.Delta.Thinking,
					extractNestedRawStringField(event.RawJSON(), "delta", "reasoning_content", "reasoning", "reasoning_text"),
				)
				if thinkingDelta != "" {
					thinkingBuilder.WriteString(thinkingDelta)
					if callbacks.OnThinkingChunk != nil {
						if err := callbacks.OnThinkingChunk(thinkingDelta); err != nil {
							return nil, err
						}
					}
				}
			}
			if inThinkingBlock && event.Delta.Type == "signature_delta" && event.Delta.Signature != "" {
				thinkingSignature.WriteString(event.Delta.Signature)
			}
			if !inThinkingBlock && event.Delta.Type == "text_delta" && event.Delta.Text != "" {
				textBuilder.WriteString(event.Delta.Text)
				if callbacks.OnChunk != nil {
					if err := callbacks.OnChunk(event.Delta.Text); err != nil {
						return nil, err
					}
				}
			}
			if event.Delta.Type == "input_json_delta" && currentToolUseIdx >= 0 {
				toolUseBlocks[currentToolUseIdx].InputJSON += event.Delta.PartialJSON
			}

		case "content_block_stop":
			finishThinkingBlock()
			currentToolUseIdx = -1
			if serverSearch != nil {
				serverSearch.finish(&activity)
				serverSearch = nil
			}
		case "message_start":
			mergeAnthropicUsage(&tokenUsage, event.Message.Usage.InputTokens, event.Message.Usage.OutputTokens, event.Message.Usage.CacheCreationInputTokens, event.Message.Usage.CacheReadInputTokens)
		case "message_stop":
			messageStopped = true
		case "message_delta":
			if reason := strings.TrimSpace(string(event.Delta.StopReason)); reason != "" {
				finishReason = reason
			}
			deltaHasOutputUsage = deltaHasOutputUsage || event.Usage.OutputTokens > 0
			mergeAnthropicUsage(&tokenUsage, event.Usage.InputTokens, event.Usage.OutputTokens, event.Usage.CacheCreationInputTokens, event.Usage.CacheReadInputTokens)
		}
	}
	finishThinkingBlock()
	if serverSearch != nil {
		serverSearch.finish(&activity)
	}
	if err := stream.Err(); err != nil {
		return nil, fmt.Errorf("Model request failed: %w", err)
	}

	var calls []llmsvc.ToolCallInfo
	toolCallsComplete := true
	for _, tu := range toolUseBlocks {
		args := firstNonEmpty(tu.InputJSON, tu.InitialJSON)
		if strings.TrimSpace(tu.Name) == "" || (args != "" && !json.Valid([]byte(args))) {
			toolCallsComplete = false
			break
		}
		calls = append(calls, llmsvc.ToolCallInfo{
			ID:        tu.ID,
			Name:      tu.Name,
			Arguments: firstNonEmpty(strings.TrimSpace(args), "{}"),
		})
	}

	hasOutput := textBuilder.Len() > 0 || len(thinkingBlocks) > 0 || len(calls) > 0
	// Output tokens in message_start can precede generation of the content blocks.
	canInferFinish := (messageStopped || deltaHasOutputUsage) && hasOutput
	if !toolCallsComplete || (finishReason == "" && !canInferFinish) {
		logging.Warn("anthropic_stream_incomplete", "model", params.Model, "events", eventCount,
			"message_stopped", messageStopped, "finish_reason", finishReason, "text_bytes", textBuilder.Len(),
			"thinking_blocks", len(thinkingBlocks), "tool_calls", len(toolUseBlocks), "output_tokens", tokenUsage.OutputTokens)
		return nil, fmt.Errorf("Model stream ended before message completion")
	}
	if finishReason == "" {
		finishReason = "end_turn"
		if len(calls) > 0 {
			finishReason = "tool_use"
		}
		logging.Warn("anthropic_stream_inferred_finish", "model", params.Model, "events", eventCount,
			"inferred", finishReason, "message_stopped", messageStopped, "output_tokens", tokenUsage.OutputTokens)
	} else if !messageStopped {
		logging.Warn("anthropic_stream_missing_message_stop", "model", params.Model, "events", eventCount, "finish_reason", finishReason)
	}

	message := llmsvc.ChatMessage{
		Role: "assistant", Content: textBuilder.String(), ThinkingBlocks: thinkingBlocks, ToolCalls: calls,
	}
	result := &llmsvc.StreamResult{FinishReason: finishReason, TokenUsage: nonZeroUsage(tokenUsage), ToolCalls: calls, AssistantMessage: message}
	if len(calls) > 0 {
		result.Type = llmsvc.StreamResultToolCalls
		result.AssistantMessage.Content = strings.TrimSpace(message.Content)
	}
	if err := activity.Attach(result, callbacks); err != nil {
		return nil, err
	}
	return result, nil
}

func mergeAnthropicUsage(target *llmsvc.TokenUsage, inputTokens, outputTokens, cacheCreationInputTokens, cacheReadInputTokens int64) {
	if inputTokens > 0 {
		target.InputTokens = int(inputTokens)
	}
	if outputTokens > 0 {
		target.OutputTokens = int(outputTokens)
	}
	if cacheCreationInputTokens > 0 {
		target.CacheCreationInputTokens = int(cacheCreationInputTokens)
	}
	if cacheReadInputTokens > 0 {
		target.CacheReadInputTokens = int(cacheReadInputTokens)
	}
	target.TotalTokens = target.InputContextTokens(llmsvc.ProviderAnthropic) + target.OutputTokens
}

func nonZeroUsage(usage llmsvc.TokenUsage) *llmsvc.TokenUsage {
	if usage.IsZero() {
		return nil
	}
	return &usage
}

// pendingToolUse accumulates parameters from streaming tool_use events.
type pendingToolUse struct {
	ID          string
	Name        string
	InputJSON   string
	InitialJSON string
}

// Keep raw JSON from the start event to preserve integers and strings exactly.
func initialToolInputJSON(raw string) string {
	var event struct {
		ContentBlock struct {
			Input json.RawMessage `json:"input"`
		} `json:"content_block"`
	}
	if json.Unmarshal([]byte(raw), &event) != nil {
		return ""
	}
	return string(event.ContentBlock.Input)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func extractRawStringField(raw string, keys ...string) string {
	if raw == "" {
		return ""
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return ""
	}
	for _, key := range keys {
		if value, ok := data[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

func extractNestedRawStringField(raw string, objectKey string, keys ...string) string {
	if raw == "" {
		return ""
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return ""
	}
	nested, ok := data[objectKey]
	if !ok {
		return ""
	}
	return extractRawStringField(string(nested), keys...)
}
