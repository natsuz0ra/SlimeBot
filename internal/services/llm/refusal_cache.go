package llm

import (
	"regexp"
	"strconv"
	"strings"
	"sync"

	"slimebot/internal/services/llm/catalog"
)

const MaxThinkingRetries = 2

var ThinkingRefusals RefusalCache

type refusalKey struct {
	provider, protocol, model, kind string
}

// RefusalCache learns request constraints for a configured provider in memory.
type RefusalCache struct {
	mu      sync.RWMutex
	entries map[refusalKey]struct{}
}

func thinkingRefusalKey(cfg ModelRuntimeConfig, kind string) refusalKey {
	provider := cfg.ProviderID
	if provider == "" {
		provider = cfg.PresetID + "\x00" + cfg.BaseURL
	} else if kind == NativeWebSearchUnsupported {
		provider += "\x00" + cfg.PresetID + "\x00" + cfg.BaseURL
	}
	// Keep relay routes and names distinct even when they share catalog entries.
	return refusalKey{provider, NormalizeProviderName(cfg.Provider), strings.ToLower(strings.TrimSpace(cfg.Model)), kind}
}

func (r *RefusalCache) Has(cfg ModelRuntimeConfig, kind string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, found := r.entries[thinkingRefusalKey(cfg, kind)]
	return found
}

func (r *RefusalCache) Record(cfg ModelRuntimeConfig, kind string) bool {
	key := thinkingRefusalKey(cfg, kind)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.entries[key]; exists {
		return false
	}
	if r.entries == nil {
		r.entries = make(map[refusalKey]struct{})
	}
	r.entries[key] = struct{}{}
	return true
}

var (
	unicodeEscape        = regexp.MustCompile(`\\u[0-9a-fA-F]{4}(?:\\u[0-9a-fA-F]{4})?`)
	betweenToolsError    = regexp.MustCompile(`between_tools.*instead of|use.*thinking[._ ]type.{0,20}between_tools|use.{0,20}between_tools`)
	thinkingNeededError  = regexp.MustCompile(`thinking[._ ]type.{0,35}(?:must|should|has to) be.{0,16}enabled`)
	adaptiveNeededError  = regexp.MustCompile(`thinking\.type\.enabled.{0,30}is not supported|requires adaptive thinking.{0,30}omit thinking|use.{0,20}thinking\.type\W?[=.:]\W?adaptive\b`)
	thinkingBackError    = regexp.MustCompile(`(?:content\[\]\.thinking|reasoning_content).{0,35}in the thinking mode must be passed back|\breasoning_content\b.{0,40}\b(?:is (?:missing|required)|must be (?:passed|provided|included))|\b(?:missing|required)\b.{0,80}\breasoning_content\b`)
	noDisplayError       = regexp.MustCompile(`thinking.{0,30}display.{0,100}(?:extra inputs are not permitted|input should be|unknown|unexpected|not supported|unrecognized)`)
	offError             = regexp.MustCompile(`always engages in thinking|thinking (?:can ?not|can't) be (?:disabled|turned off)|enable_thinking.{0,50}restricted to true|始终.{0,30}思考|思考.{0,30}(?:不可|无法|不能)关闭|thinking.{0,15}type.{0,30}disabled.{0,25}(?:not supported|not allowed)|does not support disabled thinking mode|reasoning is mandatory|requires adaptive thinking`)
	levelError           = regexp.MustCompile(`thinking[ _]?level.{0,80}?(minimal|low|medium|high|xhigh).{0,50}(?:not supported|unsupported|not valid|not allowed)|(?:unsupported|not supported).{0,60}thinking[ _]level[_ ](minimal|low|medium|high|xhigh)`)
	maxCompletionError   = regexp.MustCompile(`max_tokens.{0,80}max_completion_tokens|use.{0,15}max_completion_tokens`)
	maxTokensFallbackErr = regexp.MustCompile(`max_completion_tokens.{0,80}(?:not supported|unsupported|unknown|unexpected|unrecognized|not permitted|extra)`)
	fieldError           = regexp.MustCompile(`unknown|unexpected|unrecognized|unsupported|not supported|not permitted|not allowed|extra inputs|extra fields|invalid argument|additional propert`)
)

func refusalWords(body string) string {
	body = unicodeEscape.ReplaceAllStringFunc(body, func(escaped string) string {
		if decoded, err := strconv.Unquote("\"" + escaped + "\""); err == nil {
			return decoded
		}
		return escaped
	})
	return strings.ToLower(strings.Join(strings.Fields(body), " "))
}

func containsAny(text string, words ...string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

func (r *RefusalCache) LearnedAnthropicAuth(cfg ModelRuntimeConfig) string {
	scoped := cfg
	scoped.Model = ""
	if r.Has(scoped, "anthropic_auth:bearer") {
		return "bearer"
	}
	if r.Has(scoped, "anthropic_auth:x-api-key") {
		return "x-api-key"
	}
	return ""
}

func (r *RefusalCache) RecordAnthropicAuth(cfg ModelRuntimeConfig, mode string) bool {
	if mode != "x-api-key" && mode != "bearer" {
		return false
	}
	scoped := cfg
	scoped.Model = ""
	return r.Record(scoped, "anthropic_auth:"+mode)
}

// LearnWebSearch only handles refusals of an attempted native search request.
func (r *RefusalCache) LearnWebSearch(cfg ModelRuntimeConfig, native string, status int, body string) bool {
	if native == "" || (status != 400 && status != 422) {
		return false
	}
	words := refusalWords(body)
	searchField := containsAny(words, "deepseek_web_search", "deepseek_read_url", "web_search_20250305", "web_search", "web search", "google_search", "googlesearch", "enable_search", "search grounding")
	combinedTools := containsAny(words, "function calling", "function declarations", "function_declarations", "functiondeclarations", "custom tools", "tool use", "tool types", "tool_type", "multiple tools") &&
		containsAny(words, "cannot be combined", "cannot be used together", "multiple tools", "at the same time", "only one tool", "supported tool", "only 'function'", "only \"function\"", "tool use with function calling", "not supported together")
	invalidToolType := containsAny(words, "tools.", "tools[", "tool type", "tool_type") &&
		containsAny(words, "literal_error", "input should be", "invalid value", "invalid type", "supported types", "invalid union")
	if !(searchField || combinedTools || invalidToolType) {
		return false
	}
	r.Record(cfg, NativeWebSearchUnsupported)
	return true
}

// Learn only considers rejected parameters that the current plan actually sent.
func (r *RefusalCache) Learn(cfg ModelRuntimeConfig, plan ThinkingPlan, status int, body string) bool {
	if status != 400 && status != 422 {
		return false
	}
	words := refusalWords(body)
	off := NormalizeThinkingLevel(cfg.ThinkingLevel) == "off" &&
		plan.ChatThinking != "enabled" && (plan.EnableThinking == nil || !*plan.EnableThinking) &&
		plan.OutputEffort == "" && plan.AnthropicMode != AnthropicThinkingEnabled && plan.AnthropicMode != AnthropicThinkingAdaptive &&
		(plan.IncludeThoughts == nil || !*plan.IncludeThoughts)
	var kind string
	switch {
	case plan.AnthropicMode == AnthropicThinkingDisabled && betweenToolsError.MatchString(words):
		kind = "between_tools"
	case NormalizeProviderName(cfg.Provider) == ProviderAnthropic && plan.AnthropicMode == AnthropicThinkingEnabled && adaptiveNeededError.MatchString(words):
		kind = "adaptive_needed"
	case NormalizeProviderName(cfg.Provider) == ProviderAnthropic && plan.AnthropicMode != AnthropicThinkingEnabled && thinkingNeededError.MatchString(words):
		kind = "thinking_needed"
	case !plan.ReplayDeepSeek && thinkingBackError.MatchString(words):
		kind = "thinking_back"
	case plan.AnthropicDisplay != "" && noDisplayError.MatchString(words):
		kind = "no_display"
	case NormalizeProviderName(cfg.Provider) != ProviderAnthropic && NormalizeProviderName(cfg.Provider) != ProviderGemini && maxCompletionError.MatchString(words):
		kind = "use_max_completion_tokens"
	case NormalizeProviderName(cfg.Provider) != ProviderAnthropic && NormalizeProviderName(cfg.Provider) != ProviderGemini && maxTokensFallbackErr.MatchString(words):
		kind = "use_max_tokens"
	case off && (offError.MatchString(words) ||
		plan.ReasoningEffort == "none" && containsAny(words, "'none'", "\"none\"", "\\\"none\\\"") && containsAny(words, "'low'", "\"low\"", "\\\"low\\\"", "supported values")):
		kind = "off_refused"
	default:
		level := plan.GeminiLevel
		if level == "" && strings.HasPrefix(catalog.NormalizeID(cfg.Model), "gemini-") {
			level = plan.ReasoningEffort
			if level == "" {
				level = plan.OutputEffort
			}
		}
		if match := levelError.FindStringSubmatch(words); level != "" && match != nil && (match[1] == level || match[2] == level) {
			kind = "gemini_level:" + level
		} else if plan.GeminiExtraBody && containsAny(words, "extra_body", "thinking_config", "include_thoughts", "google") && fieldError.MatchString(words) {
			kind = "no_gemini_thinking_config"
		} else if fieldError.MatchString(words) {
			for _, field := range []struct {
				name string
				sent bool
			}{
				{"enable_thinking", plan.EnableThinking != nil},
				{"thinking_budget", plan.ChatBudget != nil},
				{"reasoning_effort", plan.ReasoningEffort != ""},
				{"reasoning_format", plan.StepFunReasoningFormat != ""},
				{"thinking", plan.ChatThinking != ""},
			} {
				if field.sent && regexp.MustCompile(`\b`+field.name+`\b`).MatchString(words) {
					kind = "no_extra_field:" + field.name
					break
				}
			}
		}
	}
	return kind != "" && r.Record(cfg, kind)
}
