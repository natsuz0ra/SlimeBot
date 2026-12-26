package llm

import "slimebot/internal/domain"

// Provider name constants.
const (
	ProviderOpenAI    = "openai"
	ProviderAnthropic = "anthropic"
	ProviderDeepSeek  = "deepseek"
	ProviderGemini    = "gemini"
)

// Provider-neutral value types live in domain so persistence does not depend
// on the LLM service layer. These aliases preserve the existing llm API.
type ModelRuntimeConfig = domain.ModelRuntimeConfig
type ChatMessage = domain.ChatMessage
type ThinkingBlockInfo = domain.ThinkingBlockInfo
type ChatMessageContentPartType = domain.ChatMessageContentPartType
type ChatMessageContentPart = domain.ChatMessageContentPart
type TokenUsage = domain.TokenUsage
type ToolCallInfo = domain.ToolCallInfo
type WebSearchCitation = domain.WebSearchCitation
type NativeWebSearchEvent = domain.NativeWebSearchEvent

const (
	ChatMessageContentPartTypeText  = domain.ChatMessageContentPartTypeText
	ChatMessageContentPartTypeImage = domain.ChatMessageContentPartTypeImage
	ChatMessageContentPartTypeAudio = domain.ChatMessageContentPartTypeAudio
	ChatMessageContentPartTypeFile  = domain.ChatMessageContentPartTypeFile
)

// StreamCallbacks groups streaming output callbacks for Provider implementations.
type StreamCallbacks struct {
	OnPrivacy         func(PrivacySummary) error
	OnChunk           func(string) error // text content chunks
	OnThinkingChunk   func(string) error // thinking content chunks (nil = skip)
	OnToolCallDelta   func()             // signals a streamed tool call before the final result
	OnWebSearch       func(NativeWebSearchEvent) error
	DisableSDKRetries bool // the caller handles transient failures and reports each retry
}

type ToolDef = domain.ToolDef

// StreamResultType classifies streaming outcomes.
type StreamResultType int

const (
	// StreamResultText means the model returned plain text.
	StreamResultText StreamResultType = 0
	// StreamResultToolCalls means the model requested tool calls.
	StreamResultToolCalls StreamResultType = 1
)

// StreamResult is one streaming completion outcome.
type StreamResult struct {
	// Result kind: text or tool calls.
	Type StreamResultType
	// FinishReason distinguishes complete summaries from truncated/refused output.
	FinishReason string
	// TokenUsage is provider-reported usage for this API response when available.
	TokenUsage *TokenUsage
	// PromptCacheTTL is the explicit tier accepted by the provider on this attempt.
	PromptCacheTTL string
	// Tool calls from the model (only when Type is StreamResultToolCalls).
	ToolCalls   []ToolCallInfo
	WebSearches []NativeWebSearchEvent
	Citations   []WebSearchCitation
	// AssistantMessage carries assistant role content including tool_calls for context replay.
	AssistantMessage ChatMessage
}
