package llm

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"slimebot/internal/domain"
	"slimebot/internal/services/llm/catalog"
)

const (
	AnthropicThinkingEnabled      = "enabled"
	AnthropicThinkingDisabled     = "disabled"
	AnthropicThinkingAdaptive     = "adaptive"
	AnthropicThinkingBetweenTools = "between_tools"
)

type ThinkingPlan struct {
	ReasoningEffort        string
	ChatThinking           string
	EnableThinking         *bool
	ChatBudget             *int
	AnthropicMode          string
	AnthropicDisplay       string
	OutputEffort           string
	BudgetTokens           int
	GeminiLevel            string
	GeminiBudget           *int
	IncludeThoughts        *bool
	GeminiExtraBody        bool
	ReplayDeepSeek         bool
	ReplayMiniMax          bool
	StepFunReasoningFormat string
}

type thinkingModel struct {
	id, protocol, host, preset         string
	spec                               catalog.Spec
	family                             string
	major, minor                       int
	levels                             []string
	toggle, budget, off, known, thinks bool
	budgetMin, budgetMax               int
}

var (
	geminiVersion    = regexp.MustCompile(`^gemini-(\d+)(?:[.-](\d+))?(?:-|$)`)
	claudeVersion    = regexp.MustCompile(`^(?:claude-(?:(opus|sonnet|haiku|fable|mythos)-)?|(opus|sonnet|haiku|fable|mythos)-)(\d+)(?:[.-](\d+))?(?:-|$)`)
	gptVersion       = regexp.MustCompile(`^gpt-(\d+)(?:[.-](\d+))?(?:-|$)`)
	oSeries          = regexp.MustCompile(`^o[134](?:-|$)`)
	qwenVersion      = regexp.MustCompile(`^qwen-?(\d+)(?:[.-](\d+))?(?:-|$)`)
	doubao16         = regexp.MustCompile(`^doubao-seed-1[.-]6(?:-|$)`)
	claudeLegacyTier = regexp.MustCompile(`^claude-\d+(?:[.-]\d+)?-(opus|sonnet|haiku)(?:-|$)`)
)

var (
	threeLevels   = []string{"low", "medium", "high"}
	fourLevels    = []string{"low", "medium", "high", "max"}
	fiveLevels    = []string{"low", "medium", "high", "xhigh", "max"}
	sparseLevels  = []string{"low", "high", "max"}
	unknownLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
)

func ModelCatalogSpec(cfg ModelRuntimeConfig) catalog.Spec {
	ids := catalog.PresetCatalogIDs(cfg.PresetID, cfg.RegionID)
	if cfg.PresetID == "" {
		host := endpointHost(cfg.BaseURL)
		switch {
		case host == "api.openai.com":
			ids = []string{"openai"}
		case domain.IsAzureHost(host):
			ids = []string{"azure", "openai"}
		case host == "api.anthropic.com":
			ids = []string{"anthropic"}
		case host == "generativelanguage.googleapis.com":
			ids = []string{"google"}
		case strings.HasSuffix(host, "aiplatform.googleapis.com"):
			ids = []string{"google-vertex", "google"}
		case host == "api.deepseek.com" || cfg.Provider == ProviderDeepSeek:
			ids = []string{"deepseek"}
		}
	}
	return catalog.ResolveModelSpec(ids, cfg.Model)
}

func isDashScope(preset, host string) bool {
	return strings.HasPrefix(preset, "qwen") || strings.HasPrefix(preset, "alibaba") || strings.HasPrefix(preset, "bailian") ||
		strings.HasSuffix(host, ".aliyuncs.com") || strings.HasSuffix(host, ".qianwenaiapi.com") ||
		strings.HasSuffix(host, ".qwencloudapi.com") || strings.HasSuffix(host, ".qianwen.ai")
}

func modelVersion(major, minor string) (int, int) {
	a, _ := strconv.Atoi(major)
	b, _ := strconv.Atoi(minor)
	return a, b
}

func canonicalLevels(levels []string) []string {
	found := make(map[string]bool, len(levels))
	for _, l := range levels {
		found[NormalizeThinkingLevel(l)] = true
	}
	var ordered []string
	for _, l := range EffortRank {
		if found[l] {
			ordered = append(ordered, l)
		}
	}
	return ordered
}

func resolveThinkingModel(cfg ModelRuntimeConfig) thinkingModel {
	id := catalog.NormalizeID(cfg.Model)
	spec := ModelCatalogSpec(cfg)
	m := thinkingModel{id: id, protocol: NormalizeProviderName(cfg.Provider), host: endpointHost(cfg.BaseURL), preset: cfg.PresetID, spec: spec, known: spec.ID != "", thinks: spec.Thinks}
	m.levels = canonicalLevels(spec.Option("effort").Values)
	m.toggle = spec.Option("toggle").Type != ""
	b := spec.Option("budget_tokens")
	m.budget = b.Type != ""
	if b.Min != nil {
		m.budgetMin = *b.Min
	}
	if b.Max != nil {
		m.budgetMax = *b.Max
	}
	m.off = slices.Contains(m.levels, "off") || spec.ToggleOff
	// Family restrictions describe the actual wire protocol and take priority
	// over incomplete or overly broad catalogs from relay providers.
	switch {
	case strings.HasPrefix(id, "deepseek-r1") || id == "deepseek-reasoner" && cfg.Provider != ProviderDeepSeek && m.preset != "deepseek" && m.host != "api.deepseek.com":
		m.set("always", nil, false, false, false)
	case (m.protocol == ProviderDeepSeek || m.preset == "deepseek" || m.host == "api.deepseek.com") && (strings.HasPrefix(id, "deepseek-") || !m.known),
		strings.HasPrefix(id, "deepseek-v4"), id == "deepseek-flash":
		m.set("deepseek", fourLevels, true, false, true)
	case geminiVersion.MatchString(id):
		parts := geminiVersion.FindStringSubmatch(id)
		m.major, m.minor = modelVersion(parts[1], parts[2])
		if m.major < 2 || m.major == 2 && m.minor < 5 || m.known && !m.thinks && (strings.Contains(id, "tts") || strings.Contains(id, "-image")) {
			m.known, m.thinks = true, false
			break
		}
		if m.major == 2 {
			m.set("gemini", nil, true, true, true)
			switch {
			case strings.Contains(id, "flash-lite"):
				m.budgetMin, m.budgetMax = 512, 24576
			case strings.Contains(id, "flash"):
				m.budgetMin, m.budgetMax = 1, 24576
			default:
				m.budgetMin, m.budgetMax = 128, 32768
			}
			break
		}
		m.set("gemini", geminiLevels(m), true, false, true)
	case claudeVersion.MatchString(id):
		parts := claudeVersion.FindStringSubmatch(id)
		m.major, m.minor = modelVersion(parts[3], parts[4])
		tier := parts[1] + parts[2]
		if tier == "" {
			if legacy := claudeLegacyTier.FindStringSubmatch(id); legacy != nil {
				tier = legacy[1]
			}
		}
		if m.major < 3 || m.major == 3 && m.minor < 7 {
			m.known, m.thinks = true, false
			break
		}
		switch {
		case tier == "fable" || tier == "mythos" || tier == "opus" && m.major >= 5 && (m.major > 5 || m.minor >= 5):
			m.set("claude-required", fiveLevels, false, false, false)
		case tier == "sonnet" && m.major == 5 && m.minor == 5:
			m.set("claude-between", fiveLevels, false, false, true)
		case m.major == 4 && m.minor == 6:
			m.set("claude-adaptive", []string{"low", "medium", "high", "max"}, false, false, true)
		case m.major >= 5 || m.major == 4 && m.minor >= 7:
			m.set("claude-adaptive", fiveLevels, false, false, true)
		case tier == "opus" && m.major == 4 && m.minor == 5:
			m.set("claude-budget-effort", nil, false, true, true)
		default:
			m.set("claude-budget", nil, false, true, true)
		}
	case strings.HasPrefix(id, "glm-5.4"):
		m.set("glm-required", sparseLevels, false, false, false)
	case strings.HasPrefix(id, "glm-5.3"):
		m.set("glm-required", fourLevels, false, false, false)
	case strings.HasPrefix(id, "glm-5.2"):
		m.set("glm-levels", []string{"high", "max"}, true, false, true)
	case strings.HasPrefix(id, "glm-") && (m.thinks || strings.HasPrefix(id, "glm-4.5") || strings.HasPrefix(id, "glm-4.6") || strings.HasPrefix(id, "glm-4.7") || strings.HasPrefix(id, "glm-5")):
		m.set("glm-toggle", nil, true, false, true)
	case strings.HasPrefix(id, "mimo-"):
		m.set("mimo", nil, true, false, true)
	case strings.HasPrefix(id, "kimi-k3.1-pro") || strings.HasPrefix(id, "k3.1-pro"):
		m.set("kimi-required", sparseLevels, false, false, false)
	case id == "kimi-for-coding" || id == "k3" || strings.HasPrefix(id, "kimi-k3"):
		m.set("kimi-levels", sparseLevels, true, false, true)
	case strings.HasPrefix(id, "kimi-k2.6") || m.toggle && strings.HasPrefix(id, "kimi-"):
		m.set("kimi-toggle", nil, true, false, true)
	case strings.HasPrefix(id, "minimax-m4"):
		if !m.known {
			m.set("minimax-levels", fiveLevels, false, false, false)
		}
	case strings.HasPrefix(id, "minimax-m3.1-flash"):
		m.set("minimax-levels", fiveLevels, false, false, false)
	case id == "minimax-m3":
		m.set("minimax-toggle", nil, true, false, true)
	case strings.HasPrefix(id, "minimax-m2"):
		m.set("always", nil, false, false, false)
	case doubao16.MatchString(id):
		if !m.toggle && len(m.levels) == 0 || m.spec.Provider != "volcengine" && m.spec.Provider != "volcengine-coding-plan" {
			m.toggle = true
			if !strings.Contains(id, "vision") && !strings.Contains(id, "flash") {
				m.levels = []string{"minimal", "low", "medium", "high"}
			}
		}
		m.set("doubao", m.levels, m.toggle, false, true)
	case strings.HasPrefix(id, "doubao-seed-") && (m.thinks || !m.known):
		if !m.known && !m.toggle && len(m.levels) == 0 {
			m.levels = slices.Clone(EffortRank)
		}
		m.set("doubao", m.levels, m.toggle, false, true)
	case strings.HasPrefix(id, "qwen") && isDashScope(m.preset, m.host) && m.host != "api.openai.com" && !domain.IsAzureHost(m.host):
		qwen := qwenVersion.FindStringSubmatch(id)
		if m.thinks || !m.known && qwen != nil {
			if len(m.levels) == 0 && len(qwen) > 0 && qwen[1] == "3" && qwen[2] == "8" {
				m.levels = []string{"low", "medium", "xhigh"}
			}
			m.set("dashscope", m.levels, true, m.budget || len(m.levels) == 0, true)
		}
	case oSeries.MatchString(id) || gptVersion.MatchString(id):
		m.family = "openai"
		if !m.known {
			if levels := openAIFallback(id); len(levels) > 0 {
				m.set("openai", levels, false, false, slices.Contains(levels, "off"))
			} else {
				m.known = true
			}
		}
	}
	if !m.known {
		switch m.protocol {
		case ProviderAnthropic:
			m.budget, m.off = true, true
		case ProviderGemini:
			m.family, m.major, m.budget, m.off = "gemini", 2, true, true
		}
	}
	return m
}

func (m *thinkingModel) set(family string, levels []string, toggle, budget, off bool) {
	m.family, m.levels, m.toggle, m.budget, m.off = family, levels, toggle, budget, off
	m.known, m.thinks = true, true
}

func openAIFallback(id string) []string {
	if oSeries.MatchString(id) {
		return threeLevels
	}
	p := gptVersion.FindStringSubmatch(id)
	major, minor := modelVersion(p[1], p[2])
	switch {
	case major < 5:
		return nil
	case major == 5 && minor == 0 && strings.Contains(id, "-pro"):
		return []string{"high"}
	case major == 5 && minor == 0:
		return []string{"minimal", "low", "medium", "high"}
	case major == 5 && minor == 1:
		return []string{"off", "low", "medium", "high"}
	case major == 5 && minor < 6:
		return []string{"off", "low", "medium", "high", "xhigh"}
	default:
		return append([]string{"off"}, fiveLevels...)
	}
}

func geminiLevels(m thinkingModel) []string {
	switch {
	case m.major == 3 && m.minor == 0 && strings.Contains(m.id, "pro"):
		return []string{"low", "high"}
	case m.major == 3 && m.minor >= 7 || strings.Contains(m.id, "-argon"):
		return threeLevels
	}
	var supported []string
	for _, level := range m.levels {
		if level != "off" && level != "max" && (m.major >= 4 || level != "xhigh") {
			supported = append(supported, level)
		}
	}
	if len(supported) > 0 && (m.major < 4 || !m.spec.Inherited) {
		return supported
	}
	switch {
	case m.major >= 4:
		return []string{"minimal", "low", "medium", "high", "xhigh"}
	case strings.Contains(m.id, "flash"):
		return []string{"minimal", "low", "medium", "high"}
	default:
		return threeLevels
	}
}

func ResolveThinkingCapability(cfg ModelRuntimeConfig) *domain.ThinkingCapability {
	m := resolveThinkingModel(cfg)
	c := &domain.ThinkingCapability{DefaultLevel: "off"}
	switch {
	case !m.known:
		c.Supported, c.Mode, c.CanDisable, c.Levels = true, "unknown", true, slices.Clone(unknownLevels)
	case !m.thinks:
		c.Mode = "none"
	case len(activeLevels(m.levels)) > 0:
		c.Supported, c.Mode, c.CanDisable = true, "levels", m.off
		c.Levels = addOff(m.levels, m.off)
	case m.budget:
		c.Supported, c.Mode, c.CanDisable = true, "budget", m.off
		c.Levels = addOff(EffortRank, m.off)
	case m.toggle:
		c.Supported, c.Mode, c.CanDisable = true, "toggle", true
		c.Levels = []string{"off", "high"}
	default:
		c.Supported, c.Mode = true, "always"
	}
	c.AlwaysOn = c.Supported && !c.CanDisable
	if c.AlwaysOn {
		c.DefaultLevel = NearestEffort("off", c.Levels)
	}
	return c
}

func addOff(levels []string, off bool) []string {
	out := slices.Clone(activeLevels(levels))
	if off {
		return append([]string{"off"}, out...)
	}
	return out
}

func activeLevels(levels []string) []string {
	if len(levels) > 0 && levels[0] == "off" {
		return levels[1:]
	}
	return levels
}

func (m thinkingModel) clampedBudget(want string) int {
	budget := max(m.budgetMin, BudgetForEffort(want))
	if m.budgetMax > 0 {
		budget = min(budget, m.budgetMax)
	}
	return budget
}

func ptr[T any](value T) *T { return &value }

// ResolveThinkingPlan projects a canonical preference onto the selected
// provider's wire format, taking learned parameter refusals into account.
func ResolveThinkingPlan(cfg ModelRuntimeConfig, refusals *RefusalCache) ThinkingPlan {
	m := resolveThinkingModel(cfg)
	if m.known && !m.thinks {
		return ThinkingPlan{}
	}
	asked := NormalizeThinkingLevel(cfg.ThinkingLevel)
	if asked == "" {
		asked = "off"
	}
	want := asked
	has := func(kind string) bool { return refusals.Has(cfg, kind) }
	if asked == "off" && has("off_refused") {
		want = NearestEffort("off", activeLevels(m.levels))
		if want == "off" {
			want = "minimal"
		}
	}
	p := ThinkingPlan{ReplayMiniMax: m.protocol == ProviderOpenAI && strings.HasPrefix(m.id, "minimax-") &&
		(strings.HasPrefix(m.preset, "minimax") || strings.HasSuffix(m.host, ".minimax.io") ||
			strings.HasSuffix(m.host, ".minimaxi.com") || strings.HasSuffix(m.host, ".minimax.chat"))}
	if has("thinking_needed") && m.protocol == ProviderAnthropic {
		p.AnthropicMode, p.BudgetTokens = AnthropicThinkingEnabled, BudgetForEffort("minimal")
		p.ReplayDeepSeek = m.family == "deepseek" || has("thinking_back")
		return p
	}
	switch {
	case m.family == "gemini":
		return m.geminiPlan(want, has)
	case m.protocol == ProviderAnthropic:
		p = m.anthropicPlan(want)
		if has("adaptive_needed") && p.AnthropicMode == AnthropicThinkingEnabled {
			p.AnthropicMode, p.BudgetTokens = AnthropicThinkingAdaptive, 0
			if p.OutputEffort == "" && want != "off" {
				p.OutputEffort = NearestEffort(want, activeLevels(m.levels))
				if p.OutputEffort == "" || p.OutputEffort == "off" {
					p.OutputEffort = want
				}
			}
		}
		if asked == "off" && has("between_tools") {
			p.AnthropicMode, p.AnthropicDisplay, p.BudgetTokens, p.OutputEffort = AnthropicThinkingBetweenTools, "", 0, ""
		}
		if has("no_display") {
			p.AnthropicDisplay = ""
		}
		if has("thinking_back") {
			p.ReplayDeepSeek = true
		}
	case m.protocol == ProviderGemini:
		return ThinkingPlan{}
	default:
		p = m.chatPlan(want, p)
		if has("thinking_back") {
			p.ReplayDeepSeek = true
		}
		if !has("no_extra_field:reasoning_format") && isStepFunOfficialChat(m) && (m.id == "step-5" || m.id == "step-5-preview") {
			p.StepFunReasoningFormat = "deepseek-style"
		}
	}
	if has("no_extra_field:thinking") {
		p.ChatThinking = ""
		if !has("thinking_back") {
			p.ReplayDeepSeek = false
		}
	}
	if has("no_extra_field:reasoning_effort") {
		p.ReasoningEffort = ""
	}
	if has("no_extra_field:enable_thinking") {
		p.EnableThinking = nil
	}
	if has("no_extra_field:thinking_budget") {
		p.ChatBudget = nil
	}
	return p
}

func isStepFunOfficialChat(m thinkingModel) bool {
	return m.preset == "stepfun" || m.preset == "stepfun-cn" || m.host == "api.stepfun.ai" || m.host == "api.stepfun.com"
}

func (m thinkingModel) geminiPlan(want string, has func(string) bool) ThinkingPlan {
	on := want != "off"
	aiStudio := m.protocol == ProviderOpenAI && (m.preset == "google" || m.host == "generativelanguage.googleapis.com")
	extra := aiStudio && !has("no_gemini_thinking_config")
	p := ThinkingPlan{}
	if m.major == 2 {
		switch {
		case m.protocol == ProviderGemini || extra:
			if !on {
				budget := 0
				if !strings.Contains(m.id, "flash") {
					budget = m.budgetMin
				}
				if !m.known {
					return p
				}
				p.GeminiBudget = ptr(budget)
			} else {
				budget := m.clampedBudget(want)
				if extra {
					switch want {
					case "minimal", "low":
						budget = 1024
					case "medium":
						budget = 8192
					default:
						budget = 24576
					}
					budget = max(m.budgetMin, min(m.budgetMax, budget))
				}
				p.GeminiBudget, p.IncludeThoughts = ptr(budget), ptr(true)
			}
			p.GeminiExtraBody = extra
		case aiStudio && on && !has("no_extra_field:reasoning_effort"):
			p.ReasoningEffort = NearestEffort(want, threeLevels)
		}
		return p
	}
	var options []string
	for _, level := range activeLevels(m.levels) {
		if !has("gemini_level:" + level) {
			options = append(options, level)
		}
	}
	if len(options) == 0 {
		return p
	}
	fitted := NearestEffort(want, options)
	switch {
	case m.protocol == ProviderGemini:
		p.GeminiLevel, p.IncludeThoughts = fitted, ptr(on)
	case m.protocol == ProviderAnthropic && on:
		p.AnthropicMode, p.OutputEffort = AnthropicThinkingAdaptive, fitted
	case extra && on:
		p.GeminiLevel, p.IncludeThoughts, p.GeminiExtraBody = fitted, ptr(true), true
	case m.protocol == ProviderOpenAI && !has("no_extra_field:reasoning_effort"):
		switch {
		case on || aiStudio:
			p.ReasoningEffort = fitted
		case slices.Contains(canonicalLevels(m.spec.Option("effort").Values), "off"):
			p.ReasoningEffort = "none"
		}
	}
	return p
}

func (m thinkingModel) anthropicPlan(want string) ThinkingPlan {
	p := ThinkingPlan{}
	if m.family == "always" {
		return p
	}
	enabled := func() {
		p.AnthropicMode, p.BudgetTokens = AnthropicThinkingEnabled, max(1024, m.clampedBudget(want))
	}
	if want == "off" {
		switch m.family {
		case "claude-required":
			p.OutputEffort = "low"
		case "claude-between":
			p.AnthropicMode = AnthropicThinkingBetweenTools
		case "glm-required", "minimax-levels":
			p.AnthropicMode, p.OutputEffort = AnthropicThinkingAdaptive, "low"
		case "kimi-required": // The model is already thinking.
		case "openai", "claude-adaptive", "claude-budget", "claude-budget-effort", "deepseek", "glm-levels", "glm-toggle", "mimo", "kimi-levels", "kimi-toggle", "minimax-toggle", "dashscope", "doubao", "":
			if !m.known || m.off || m.family == "openai" {
				p.AnthropicMode = AnthropicThinkingDisabled
			}
		}
		return p
	}
	switch m.family {
	case "claude-adaptive", "claude-between", "claude-required":
		p.AnthropicMode, p.AnthropicDisplay, p.OutputEffort = AnthropicThinkingAdaptive, "summarized", NearestEffort(want, activeLevels(m.levels))
	case "glm-levels", "glm-required":
		p.AnthropicMode, p.OutputEffort = AnthropicThinkingAdaptive, NearestEffort(want, activeLevels(m.levels))
	case "deepseek":
		enabled()
		p.OutputEffort, p.ReplayDeepSeek = deepseekEffort(want), true
	case "claude-budget-effort":
		enabled()
		p.OutputEffort = NearestEffort(want, threeLevels)
	case "kimi-required", "kimi-levels", "minimax-levels", "openai":
		enabled()
		if len(activeLevels(m.levels)) > 0 {
			p.OutputEffort = NearestEffort(want, activeLevels(m.levels))
		}
	default:
		if m.budget || m.toggle {
			enabled()
		} else if len(activeLevels(m.levels)) > 0 {
			p.AnthropicMode, p.OutputEffort = AnthropicThinkingAdaptive, NearestEffort(want, activeLevels(m.levels))
		}
	}
	return p
}

func deepseekEffort(want string) string {
	switch want {
	case "minimal", "low":
		return "low"
	case "medium":
		return "medium"
	case "xhigh", "max":
		return "max"
	default:
		return "high"
	}
}

func (m thinkingModel) chatPlan(want string, p ThinkingPlan) ThinkingPlan {
	on := want != "off"
	toggle := "disabled"
	if on {
		toggle = "enabled"
	}
	levels := activeLevels(m.levels)
	switch m.family {
	case "deepseek":
		p.ChatThinking, p.ReplayDeepSeek = toggle, on
		if on {
			p.ReasoningEffort = deepseekEffort(want)
		}
	case "dashscope":
		p.EnableThinking = ptr(on)
		if on && len(levels) > 0 {
			p.ReasoningEffort = NearestEffort(want, levels)
		} else if on && m.budget {
			p.ChatBudget = ptr(m.clampedBudget(want))
		}
	case "glm-required":
		p.ChatThinking, p.ReasoningEffort = "enabled", NearestEffort(want, levels)
	case "glm-levels", "kimi-levels":
		if !on || m.family == "glm-levels" {
			p.ChatThinking = toggle
		}
		if on {
			p.ReasoningEffort = NearestEffort(want, levels)
		}
	case "glm-toggle", "mimo", "kimi-toggle", "minimax-toggle":
		p.ChatThinking = toggle
	case "doubao":
		if on && len(levels) > 0 {
			p.ReasoningEffort = NearestEffort(want, levels)
		}
		switch {
		case !on && slices.Contains(m.levels, "off"):
			p.ReasoningEffort = "none"
		case !on || m.toggle:
			p.ChatThinking = toggle
		}
	case "kimi-required", "minimax-levels":
		if on {
			p.ReasoningEffort = NearestEffort(want, levels)
		}
	case "always":
	default:
		switch {
		case !on && slices.Contains(m.levels, "off"):
			p.ReasoningEffort = "none"
		case on && len(levels) > 0:
			p.ReasoningEffort = NearestEffort(want, levels)
		case on && !m.known:
			p.ReasoningEffort = NearestEffort(want, []string{"minimal", "low", "medium", "high", "xhigh", "max"})
		}
	}
	return p
}
