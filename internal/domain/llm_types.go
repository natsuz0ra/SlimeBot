package domain

import "strings"

// IsAzureHost reports whether a lower-case hostname identifies an Azure model endpoint.
func IsAzureHost(host string) bool {
	for _, suffix := range []string{".openai.azure.com", ".cognitiveservices.azure.com", ".services.ai.azure.com"} {
		if len(host) > len(suffix) && strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// ModelRuntimeConfig is per-request LLM configuration.
type ModelRuntimeConfig struct {
	// ConfigID is the saved LLM config id when the model came from persisted settings.
	ConfigID string
	// ProviderID is the persisted provider used by request privacy policy.
	ProviderID string
	PresetID   string
	RegionID   string
	AuthHeader string
	Headers    map[string]string
	// Provider selects which backend implementation to use.
	Provider string
	// Base URL for OpenAI-compatible APIs (Anthropic may also use a custom base URL).
	BaseURL string
	// API key for authentication.
	APIKey string
	// Model identifier.
	Model string
	// ContextSize is the approximate token threshold for session context compaction.
	ContextSize int
	// Sampling temperature.
	Temperature float64
	// ThinkingLevel is a canonical effort preference. Empty uses off.
	ThinkingLevel string
	// MaxOutputTokens is an explicit limit or, with UnboundedOutput, a context reserve.
	MaxOutputTokens int
	UnboundedOutput bool
	// VisionDisabled turns image attachments into text metadata for models that cannot read images.
	// The zero value keeps images inline, so configs without an explicit choice still send them.
	VisionDisabled bool
	Purpose        string
	WebSearchMode  string
}

type WebSearchCitation struct {
	Title   string `json:"title,omitempty"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
	Source  string `json:"source,omitempty"`
}

type NativeWebSearchEvent struct {
	ID       string              `json:"id,omitempty"`
	Provider string              `json:"provider"`
	Queries  []string            `json:"queries,omitempty"`
	Results  []WebSearchCitation `json:"results,omitempty"`
}

// WebSearchCredential is runtime-only authentication for the local search tool.
type WebSearchCredential struct {
	Provider      string
	APIKey        string `json:"-"`
	Endpoint      string
	UsingModelKey bool
}

// SetOutputLimit replaces any default reserve inherited from a parent request.
func (c *ModelRuntimeConfig) SetOutputLimit(tokens int) {
	c.MaxOutputTokens = tokens
	c.UnboundedOutput = false
}

// ClearOutputLimit removes any explicit output token cap so provider adapters
// omit wire output limits (or use the native model default when required).
func (c *ModelRuntimeConfig) ClearOutputLimit() {
	c.MaxOutputTokens = 0
	c.UnboundedOutput = true
}

// ThinkingCapability describes the reasoning controls available for a saved model.
type ThinkingCapability struct {
	Supported    bool     `json:"supported"`
	Mode         string   `json:"mode"`
	CanDisable   bool     `json:"canDisable"`
	AlwaysOn     bool     `json:"alwaysOn,omitempty"`
	Levels       []string `json:"levels,omitempty"`
	DefaultLevel string   `json:"defaultLevel,omitempty"`
}

// ToolDef describes one callable tool schema passed to the LLM tools API.
type ToolDef struct {
	Name        string
	Description string
	Parameters  map[string]any
}

// ChatMessage is the provider-agnostic message shape shared by persistence,
// orchestration, and provider adapters.
type ChatMessage struct {
	// SourceInboxID ties host-delivered messages to their atomic durable receipt.
	SourceInboxID string `json:"sourceInboxId,omitempty"`
	// SourceMessageID links a live user input to its existing UI history row.
	SourceMessageID string `json:"-"`
	// SourceKind is host metadata. Provider adapters serialize explicit wire fields.
	SourceKind string `json:"sourceKind,omitempty"`
	// ContextLayer identifies prompt accounting metadata; it is never sent to providers.
	ContextLayer string                   `json:"-"`
	Role         string                   `json:"role"`
	Content      string                   `json:"content"`
	ContentParts []ChatMessageContentPart `json:"contentParts,omitempty"`
	ToolCallID   string                   `json:"toolCallId,omitempty"`
	// ToolCalls is set when role=assistant and the model requested tools.
	ToolCalls []ToolCallInfo `json:"toolCalls,omitempty"`
	// ThinkingBlocks carries Anthropic thinking blocks that must be passed back
	// when a thinking-enabled assistant turn requests tools.
	ThinkingBlocks []ThinkingBlockInfo `json:"thinkingBlocks,omitempty"`
	// ReasoningContent carries thinking/reasoning output from providers like DeepSeek.
	// Must be passed back in multi-turn agent loops to avoid API errors.
	ReasoningContent string `json:"reasoningContent,omitempty"`
}

// ThinkingBlockInfo describes one Anthropic thinking content block.
type ThinkingBlockInfo struct {
	Thinking     string `json:"thinking,omitempty"`
	Signature    string `json:"signature,omitempty"`
	RedactedData string `json:"redactedData,omitempty"`
}

// ChatMessageContentPartType enumerates multimodal part kinds.
type ChatMessageContentPartType string

const (
	ChatMessageContentPartTypeText  ChatMessageContentPartType = "text"
	ChatMessageContentPartTypeImage ChatMessageContentPartType = "image"
	ChatMessageContentPartTypeAudio ChatMessageContentPartType = "audio"
	ChatMessageContentPartTypeFile  ChatMessageContentPartType = "file"
)

// ChatMessageContentPart is one multimodal segment in a message.
type ChatMessageContentPart struct {
	Type             ChatMessageContentPartType `json:"type"`
	Text             string                     `json:"text,omitempty"`
	ImageURL         string                     `json:"imageUrl,omitempty"`
	ImageDetail      string                     `json:"imageDetail,omitempty"`
	InputAudioData   string                     `json:"inputAudioData,omitempty"`
	InputAudioFormat string                     `json:"inputAudioFormat,omitempty"`
	FileDataBase64   string                     `json:"fileDataBase64,omitempty"`
	Filename         string                     `json:"filename,omitempty"`
}

// TokenUsage is provider-reported token usage for one model response.
type TokenUsage struct {
	InputTokens              int `json:"inputTokens"`
	OutputTokens             int `json:"outputTokens"`
	CacheCreationInputTokens int `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int `json:"cacheReadInputTokens"`
	// TotalTokens is the provider-reported total for the request when available.
	// It is the best available snapshot of the context window used by that call.
	TotalTokens int `json:"totalTokens,omitempty"`
}

// InputContextTokens excludes output and counts provider caches exactly once.
func (u TokenUsage) InputContextTokens(provider string) int {
	if provider == "anthropic" {
		return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
	}
	return u.InputTokens
}

func (u TokenUsage) IsZero() bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheCreationInputTokens == 0 && u.CacheReadInputTokens == 0 && u.TotalTokens == 0
}

// ToolCallInfo describes one tool invocation from the model.
type ToolCallInfo struct {
	// Rejected arguments are removed before history is recorded. Only the live dispatcher needs this flag.
	PrivacyRejected  bool   `json:"-"`
	ID               string `json:"id"`
	Name             string `json:"name"`
	Arguments        string `json:"arguments"`
	ThoughtSignature string `json:"thoughtSignature,omitempty"`
	ProviderCallID   string `json:"providerCallId,omitempty"`
}
