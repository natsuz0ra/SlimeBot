package contextsvc

import (
	"encoding/json"
	"fmt"
	"unicode"

	llm "slimebot/internal/services/llm"
)

type Budget struct{ Window, Output, Safety, HardInput, Pressure, Target int }

const promptOverhead = 3

func RequestBudget(c llm.ModelRuntimeConfig) (Budget, error) {
	c, err := llm.ResolveRequestConfig(c)
	if err != nil {
		return Budget{}, err
	}
	safety, gap := llm.ContextMargins(c.ContextSize)
	b := Budget{Window: c.ContextSize, Output: c.MaxOutputTokens, Safety: safety}
	b.HardInput = b.Window - b.Output - b.Safety
	b.Pressure = min(b.Window*75/100, b.HardInput)
	b.Target = min(b.Window*55/100, b.Pressure-gap)
	if b.HardInput <= 0 || b.Target <= 0 {
		return b, fmt.Errorf("上下文窗口不足以预留输出与安全余量")
	}
	return b, nil
}

// EstimateText approximates text across tokenizers. Common Han characters
// average closer to one token, while supplementary characters can cost more.
func EstimateText(s string) int {
	ascii, han, other := 0, 0, 0
	for _, r := range s {
		if r < 128 {
			ascii++
		} else if r > 0xffff {
			other += 2
		} else if unicode.Is(unicode.Han, r) {
			han++
		} else {
			other++
		}
	}
	return (ascii+2)/3 + han + (han+3)/4 + other
}

// Estimate includes all stored message fields for callers without a wire protocol.
func Estimate(messages []llm.ChatMessage, tools []llm.ToolDef) int {
	text, media := estimateMessages(messages, "")
	return promptOverhead + text + media + estimateTools(tools)
}

func estimateMessages(messages []llm.ChatMessage, provider string) (text, media int) {
	for _, m := range messages {
		text += 8 + EstimateText(m.Role) + EstimateText(m.ToolCallID)
		if provider == "" {
			text += EstimateText(m.ReasoningContent) + estimateThinkingBlocks(m.ThinkingBlocks)
		} else if m.Role == "assistant" {
			// Anthropic replays thinking blocks, OpenAI-compatible requests
			// replay reasoning_content, and Gemini replays tool signatures.
			switch provider {
			case llm.ProviderAnthropic:
				text += estimateThinkingBlocks(m.ThinkingBlocks)
			case llm.ProviderOpenAI, llm.ProviderDeepSeek:
				text += EstimateText(m.ReasoningContent)
			}
		}
		if len(m.ContentParts) == 0 {
			text += EstimateText(m.Content)
		}
		for _, t := range m.ToolCalls {
			text += 12 + EstimateText(t.ID) + EstimateText(t.Name) + EstimateText(t.Arguments)
		}
		for _, p := range m.ContentParts {
			switch p.Type {
			case llm.ChatMessageContentPartTypeText:
				text += EstimateText(p.Text)
			case llm.ChatMessageContentPartTypeImage:
				if p.ImageDetail == "low" {
					media += 85
				} else {
					media += 8192
				}
			default:
				media += 1 + EstimateText(p.Text) + EstimateText(p.Filename) + len(p.FileDataBase64)/2 + len(p.InputAudioData)/100
			}
		}
	}
	return text, media
}

func estimateThinkingBlocks(blocks []llm.ThinkingBlockInfo) int {
	total := 0
	for _, t := range blocks {
		total += EstimateText(t.Thinking) + EstimateText(t.Signature) + EstimateText(t.RedactedData)
	}
	return total
}

func estimateTools(tools []llm.ToolDef) int {
	if len(tools) == 0 {
		return 0
	}
	b, _ := json.Marshal(tools)
	return 16 + EstimateText(string(b))
}
