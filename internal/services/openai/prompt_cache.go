package openai

import (
	"encoding/json"
	"strings"

	llm "slimebot/internal/services/llm"

	"github.com/openai/openai-go/v3"
)

func cacheMessageIndices(messages []llm.ChatMessage, plan llm.PromptCachePlan) map[int]bool {
	first, last, rolling := llm.PromptCacheBreakpoints(messages, func(_ int, m llm.ChatMessage) bool {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		// Some OpenAI-wire gateways validate tool results as plain strings.
		if role == "tool" {
			return plan.ToolResultMarkers && m.Content != ""
		}
		if role == "user" && len(m.ContentParts) > 0 {
			for _, part := range m.ContentParts {
				if part.Type == llm.ChatMessageContentPartTypeText && part.Text != "" {
					return true
				}
			}
			return false
		}
		return m.Content != ""
	})
	indices := map[int]bool{first: true, last: true}
	for _, i := range rolling {
		indices[i] = true
	}
	return indices
}

// Every parameter edited here was just allocated by buildRequestMessages.
func markCachedMessage(msg *openai.ChatCompletionMessageParamUnion, ttl string) {
	control := map[string]string{"type": "ephemeral"}
	if ttl == "1h" {
		control["ttl"] = ttl
	}
	mark := func(text *openai.ChatCompletionContentPartTextParam) {
		text.SetExtraFields(map[string]any{"cache_control": control})
	}
	switch {
	case msg.OfSystem != nil:
		content := &msg.OfSystem.Content
		part := openai.TextContentPart(content.OfString.Value)
		mark(part.OfText)
		*content = openai.ChatCompletionSystemMessageParamContentUnion{OfArrayOfContentParts: []openai.ChatCompletionContentPartTextParam{*part.OfText}}
	case msg.OfDeveloper != nil:
		content := &msg.OfDeveloper.Content
		part := openai.TextContentPart(content.OfString.Value)
		mark(part.OfText)
		*content = openai.ChatCompletionDeveloperMessageParamContentUnion{OfArrayOfContentParts: []openai.ChatCompletionContentPartTextParam{*part.OfText}}
	case msg.OfAssistant != nil:
		content := &msg.OfAssistant.Content
		part := openai.TextContentPart(content.OfString.Value)
		mark(part.OfText)
		*content = openai.ChatCompletionAssistantMessageParamContentUnion{
			OfArrayOfContentParts: []openai.ChatCompletionAssistantMessageParamContentArrayOfContentPartUnion{{OfText: part.OfText}},
		}
	case msg.OfTool != nil:
		content := &msg.OfTool.Content
		part := openai.TextContentPart(content.OfString.Value)
		mark(part.OfText)
		*content = openai.ChatCompletionToolMessageParamContentUnion{OfArrayOfContentParts: []openai.ChatCompletionContentPartTextParam{*part.OfText}}
	case msg.OfUser != nil:
		content := &msg.OfUser.Content
		if content.OfString.Valid() {
			part := openai.TextContentPart(content.OfString.Value)
			*content = openai.ChatCompletionUserMessageParamContentUnion{OfArrayOfContentParts: []openai.ChatCompletionContentPartUnionParam{part}}
		}
		for i := len(content.OfArrayOfContentParts) - 1; i >= 0; i-- {
			if part := content.OfArrayOfContentParts[i].OfText; part != nil {
				mark(part)
				break
			}
		}
	}
}

func compatibleUsage(usage openai.CompletionUsage) llm.TokenUsage {
	cached := usage.PromptTokensDetails.CachedTokens
	var extras struct {
		Hit      int64 `json:"prompt_cache_hit_tokens"`
		Miss     int64 `json:"prompt_cache_miss_tokens"`
		Read     int64 `json:"cache_read_input_tokens"`
		Creation int64 `json:"cache_creation_input_tokens"`
	}
	if raw := usage.RawJSON(); raw != "" {
		_ = json.Unmarshal([]byte(raw), &extras)
	}
	if cached == 0 {
		cached = max(extras.Hit, extras.Read)
	}
	prompt := usage.PromptTokens
	if prompt == 0 {
		prompt = max(usage.TotalTokens-usage.CompletionTokens, cached+max(extras.Miss, extras.Creation))
	}
	result := tokenUsageFromOpenAIChunkUsage(prompt, cached, usage.CompletionTokens, usage.TotalTokens)
	result.CacheCreationInputTokens = int(extras.Creation)
	return result
}
