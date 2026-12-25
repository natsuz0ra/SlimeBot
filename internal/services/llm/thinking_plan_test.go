package llm

import (
	"reflect"
	"slices"
	"testing"
)

func TestCanonicalEffort(t *testing.T) {
	for input, want := range map[string]string{"": "off", " NONE ": "off", "light": "low", "default": "medium", "extra_high": "xhigh", "ULTRA": "max", "bogus": ""} {
		if got := NormalizeThinkingLevel(input); got != want {
			t.Errorf("normalize %q = %q, want %q", input, got, want)
		}
	}
	for _, tc := range []struct {
		input, want string
		options     []string
	}{
		{"medium", "high", []string{"off", "low", "high", "max"}},
		{"xhigh", "max", []string{"minImal", "high", "max"}},
		{"off", "low", []string{"high", "low", "max"}},
		{"off", "none", []string{"none", "high"}},
		{"minimal", "high", []string{"off", "high"}},
		{"high", "high", nil},
		{"bogus", "bogus", []string{"off", "low"}},
	} {
		if got := NearestEffort(tc.input, tc.options); got != tc.want {
			t.Errorf("nearest %q in %v = %q, want %q", tc.input, tc.options, got, tc.want)
		}
	}
	for i, want := range []int{0, 1024, 4096, 10000, 24000, 32000, 32000} {
		if got := BudgetForEffort(EffortRank[i]); got != want {
			t.Errorf("budget for %q = %d, want %d", EffortRank[i], got, want)
		}
	}
}

func TestChatThinkingPlan(t *testing.T) {
	for _, tc := range []struct {
		model, preset, level string
		plan                 ThinkingPlan
	}{
		{"gpt-5", "", "off", ThinkingPlan{}},
		{"gpt-5-mini", "", "minimal", ThinkingPlan{ReasoningEffort: "minimal"}},
		{"o3", "", "xhigh", ThinkingPlan{ReasoningEffort: "high"}},
		{"gpt-5.1", "azure", "off", ThinkingPlan{ReasoningEffort: "none"}},
		{"gpt-5.1", "", "max", ThinkingPlan{ReasoningEffort: "high"}},
		{"gpt-5.4", "", "max", ThinkingPlan{ReasoningEffort: "xhigh"}},
		{"gpt-6-sol", "", "max", ThinkingPlan{ReasoningEffort: "max"}},
		{"gpt-6.1-sol", "", "off", ThinkingPlan{}},
		{"gpt-4o", "", "max", ThinkingPlan{}},
		{"deepseek-v4-pro", "deepseek", "off", ThinkingPlan{ChatThinking: "disabled"}},
		{"deepseek-v4-pro", "deepseek", "medium", ThinkingPlan{ChatThinking: "enabled", ReasoningEffort: "medium", ReplayDeepSeek: true}},
		{"deepseek-v4-pro", "deepseek", "xhigh", ThinkingPlan{ChatThinking: "enabled", ReasoningEffort: "max", ReplayDeepSeek: true}},
		{"deepseek-v4-pro", "deepseek", "minimal", ThinkingPlan{ChatThinking: "enabled", ReasoningEffort: "low", ReplayDeepSeek: true}},
		{"deepseek-r1", "together", "high", ThinkingPlan{}},
		{"qwen3.7-max", "qwen", "high", ThinkingPlan{EnableThinking: new(true), ChatBudget: new(24000)}},
		{"qwen3.8-max", "qwen", "off", ThinkingPlan{EnableThinking: new(false)}},
		{"qwen3.8-flash", "bailian-token-plan", "high", ThinkingPlan{EnableThinking: new(true), ReasoningEffort: "xhigh"}},
		{"glm-4.7", "zhipu", "high", ThinkingPlan{ChatThinking: "enabled"}},
		{"glm-5.2", "zai", "low", ThinkingPlan{ChatThinking: "enabled", ReasoningEffort: "high"}},
		{"glm-5p3-flash", "volcengine", "off", ThinkingPlan{ChatThinking: "enabled", ReasoningEffort: "low"}},
		{"glm-5.3", "zai", "xhigh", ThinkingPlan{ChatThinking: "enabled", ReasoningEffort: "max"}},
		{"glm-5.4", "zhipu", "medium", ThinkingPlan{ChatThinking: "enabled", ReasoningEffort: "high"}},
		{"doubao-seed-1.6", "volcengine", "minimal", ThinkingPlan{ChatThinking: "enabled", ReasoningEffort: "minimal"}},
		{"doubao-seed-1.6-vision", "volcengine", "high", ThinkingPlan{ChatThinking: "enabled"}},
		{"doubao-seed-2.1-pro", "volcengine", "xhigh", ThinkingPlan{ReasoningEffort: "high"}},
		{"kimi-k2.6", "moonshot", "max", ThinkingPlan{ChatThinking: "enabled"}},
		{"kimi-for-coding", "kimi-code", "off", ThinkingPlan{ChatThinking: "disabled"}},
		{"kimi-k3", "kimi-code", "medium", ThinkingPlan{ReasoningEffort: "high"}},
		{"kimi-k3.1-pro", "moonshot", "off", ThinkingPlan{}},
		{"kimi-k3.1-pro", "moonshot", "max", ThinkingPlan{ReasoningEffort: "max"}},
		{"xiaomi/mimo-v2.6-flash", "openrouter", "max", ThinkingPlan{ChatThinking: "enabled"}},
		{"MiniMax-M2.7", "minimax", "off", ThinkingPlan{ReplayMiniMax: true}},
		{"MiniMax-M3", "minimax", "medium", ThinkingPlan{ChatThinking: "enabled", ReplayMiniMax: true}},
		{"MiniMax-M3.1-Flash", "minimax", "xhigh", ThinkingPlan{ReasoningEffort: "xhigh", ReplayMiniMax: true}},
		{"grok-4.7", "xai", "max", ThinkingPlan{ReasoningEffort: "xhigh"}},
		{"step-3.5-flash", "stepfun", "medium", ThinkingPlan{ReasoningEffort: "high"}},
		{"step-5", "stepfun", "high", ThinkingPlan{ReasoningEffort: "high", StepFunReasoningFormat: "deepseek-style"}},
		{"mistral-medium-latest", "mistral", "off", ThinkingPlan{ReasoningEffort: "none"}},
		{"unlisted-model", "ollama", "max", ThinkingPlan{ReasoningEffort: "max"}},
		{"gemini-3-pro-preview", "openrouter", "medium", ThinkingPlan{ReasoningEffort: "high"}},
		{"gemini-4-neon", "google", "max", ThinkingPlan{GeminiLevel: "xhigh", IncludeThoughts: new(true), GeminiExtraBody: true}},
		{"gemini-2.5-pro", "google", "off", ThinkingPlan{GeminiBudget: new(128), GeminiExtraBody: true}},
	} {
		t.Run(tc.preset+"/"+tc.model+"/"+tc.level, func(t *testing.T) {
			got := ResolveThinkingPlan(ModelRuntimeConfig{Provider: ProviderOpenAI, Model: tc.model, PresetID: tc.preset, ThinkingLevel: tc.level}, nil)
			if !reflect.DeepEqual(got, tc.plan) {
				t.Fatalf("plan = %+v, want %+v", got, tc.plan)
			}
		})
	}
}

func TestAnthropicThinkingPlanAndBudget(t *testing.T) {
	for _, tc := range []struct {
		model, level string
		plan         ThinkingPlan
	}{
		{"claude-3-7-sonnet", "minimal", ThinkingPlan{AnthropicMode: "enabled", BudgetTokens: 1024}},
		{"claude-haiku-4-5", "off", ThinkingPlan{AnthropicMode: "disabled"}},
		{"claude-opus-4-5", "medium", ThinkingPlan{AnthropicMode: "enabled", BudgetTokens: 10000, OutputEffort: "medium"}},
		{"claude-sonnet-4-6", "xhigh", ThinkingPlan{AnthropicMode: "adaptive", AnthropicDisplay: "summarized", OutputEffort: "max"}},
		{"claude-opus-4-7", "xhigh", ThinkingPlan{AnthropicMode: "adaptive", AnthropicDisplay: "summarized", OutputEffort: "xhigh"}},
		{"claude-sonnet-5-5", "off", ThinkingPlan{AnthropicMode: "between_tools"}},
		{"claude-opus-5-5", "off", ThinkingPlan{OutputEffort: "low"}},
		{"claude-haiku-5-5", "off", ThinkingPlan{AnthropicMode: "disabled"}},
		{"fable-5.1", "off", ThinkingPlan{OutputEffort: "low"}},
		{"claude-mythos-5", "max", ThinkingPlan{AnthropicMode: "adaptive", AnthropicDisplay: "summarized", OutputEffort: "max"}},
		{"deepseek-v4-flash", "xhigh", ThinkingPlan{AnthropicMode: "enabled", BudgetTokens: 32000, OutputEffort: "max", ReplayDeepSeek: true}},
		{"glm-5.2", "off", ThinkingPlan{AnthropicMode: "disabled"}},
		{"glm-5.3", "off", ThinkingPlan{AnthropicMode: "adaptive", OutputEffort: "low"}},
		{"MiniMax-M3.1-Flash", "off", ThinkingPlan{AnthropicMode: "adaptive", OutputEffort: "low"}},
		{"MiniMax-M3.1-Flash", "high", ThinkingPlan{AnthropicMode: "enabled", BudgetTokens: 24000, OutputEffort: "high"}},
		{"kimi-k3.1-pro", "off", ThinkingPlan{}},
		{"gpt-5.4", "max", ThinkingPlan{AnthropicMode: "enabled", BudgetTokens: 32000, OutputEffort: "xhigh"}},
		{"gemini-3-pro-preview", "high", ThinkingPlan{AnthropicMode: "adaptive", OutputEffort: "high"}},
		{"gpt-4o", "high", ThinkingPlan{}},
	} {
		t.Run(tc.model+"/"+tc.level, func(t *testing.T) {
			cfg := ModelRuntimeConfig{Provider: ProviderAnthropic, Model: tc.model, ThinkingLevel: tc.level, ContextSize: 100000, MaxOutputTokens: 512}
			if got := ResolveThinkingPlan(cfg, nil); !reflect.DeepEqual(got, tc.plan) {
				t.Fatalf("plan = %+v, want %+v", got, tc.plan)
			}
			resolved, err := ResolveRequestConfig(cfg)
			if want := max(512, tc.plan.BudgetTokens+1); err != nil || resolved.MaxOutputTokens != want {
				t.Fatalf("resolved output = %d, want %d, error %v", resolved.MaxOutputTokens, want, err)
			}
		})
	}
}

func TestThinkingCapabilityControls(t *testing.T) {
	for _, tc := range []struct {
		model, provider, mode string
		disable               bool
		levels                []string
	}{
		{"gpt-4o", ProviderOpenAI, "none", false, nil},
		{"deepseek-r1", ProviderOpenAI, "always", false, nil},
		{"xiaomi/mimo-v2.6-flash", ProviderOpenAI, "toggle", true, []string{"off", "high"}},
		{"deepseek-v4-pro", ProviderDeepSeek, "levels", true, []string{"off", "low", "medium", "high", "max"}},
		{"glm-5.3", ProviderAnthropic, "levels", false, []string{"low", "medium", "high", "max"}},
		{"gemini-3.8-flash", ProviderGemini, "levels", true, []string{"off", "low", "medium", "high"}},
		{"claude-3-7-sonnet", ProviderAnthropic, "budget", true, EffortRank},
		{"slimebot-test-opaque-alias", ProviderOpenAI, "unknown", true, unknownLevels},
	} {
		t.Run(tc.model, func(t *testing.T) {
			got := ResolveThinkingCapability(ModelRuntimeConfig{Provider: tc.provider, Model: tc.model})
			if got.Mode != tc.mode || got.CanDisable != tc.disable || !slices.Equal(got.Levels, tc.levels) || got.Supported != (tc.mode != "none") {
				t.Fatalf("capability = %+v, want mode %q, canDisable=%v and %v", got, tc.mode, tc.disable, tc.levels)
			}
		})
	}
}
