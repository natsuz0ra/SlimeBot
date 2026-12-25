package llm

import "testing"

func TestRefusalCacheLearnsOnlyApplicableClientErrors(t *testing.T) {
	cases := []struct {
		model, protocol, preset, level, body, kind string
	}{
		{"glm-5.2", "openai", "zhipu", "off", `{"message":"\u8be5\u6a21\u578b\u59cb\u7ec8\u652f\u6301\u601d\u8003"}`, "off_refused"},
		{"claude-sonnet-5", "anthropic", "", "off", "Use thinking.type between_tools instead of disabled", "between_tools"},
		{"claude-sonnet-5", "anthropic", "", "off", "thinking.type must be set to enabled", "thinking_needed"},
		{"claude-sonnet-4-6", "anthropic", "", "high", "thinking.adaptive.display: Extra inputs are not permitted", "no_display"},
		{"gemini-3.5-flash", "gemini", "", "minimal", "Thinking level is unsupported: THINKING_LEVEL_MINIMAL", "gemini_level:minimal"},
		{"gemini-3.5-flash", "openai", "google", "high", "Unknown argument: extra_body.google.thinking_config", "no_gemini_thinking_config"},
		{"qwen3.8-max", "openai", "qwen", "high", "Unrecognized request argument supplied: enable_thinking", "no_extra_field:enable_thinking"},
		{"claude-opus-4-5", "anthropic", "", "high", `thinking.type.enabled is not supported for this model`, "adaptive_needed"},
		{"custom-reasoning", "openai", "openrouter", "high", `Missing required parameter: 'messages[1].reasoning_content'`, "thinking_back"},
		{"gpt-5-relay", "openai", "openrouter", "high", `Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead.`, "use_max_completion_tokens"},
		{"gpt-oss-20b", "openai", "ollama", "high", `Unknown field: max_completion_tokens is not supported`, "use_max_tokens"},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			cfg := ModelRuntimeConfig{ProviderID: "endpoint-a", Provider: tc.protocol, PresetID: tc.preset, Model: tc.model, ThinkingLevel: tc.level}
			var cache RefusalCache
			plan := ResolveThinkingPlan(cfg, &cache)
			if cache.Learn(cfg, plan, 429, tc.body) || cache.Learn(cfg, plan, 400, "invalid tool_call_id") || !cache.Learn(cfg, plan, 422, tc.body) || cache.Learn(cfg, plan, 400, tc.body) || !cache.Has(cfg, tc.kind) {
				t.Fatalf("refusal was not learned exactly once: %+v", plan)
			}
			cfg.ProviderID = "endpoint-b"
			if cache.Has(cfg, tc.kind) {
				t.Fatal("refusal leaked to another provider")
			}
		})
	}
}

func TestRefusalCacheStoresAnthropicAuthAcrossModels(t *testing.T) {
	cfgA := ModelRuntimeConfig{ProviderID: "relay-1", Provider: ProviderAnthropic, Model: "claude-sonnet-4-6"}
	cfgB := ModelRuntimeConfig{ProviderID: "relay-1", Provider: ProviderAnthropic, Model: "claude-opus-4-6"}
	other := ModelRuntimeConfig{ProviderID: "relay-2", Provider: ProviderAnthropic, Model: "claude-sonnet-4-6"}
	var cache RefusalCache
	if got := cache.LearnedAnthropicAuth(cfgA); got != "" {
		t.Fatalf("initial learned auth = %q, want empty", got)
	}
	if !cache.RecordAnthropicAuth(cfgA, "bearer") {
		t.Fatal("expected first RecordAnthropicAuth to return true")
	}
	if got := cache.LearnedAnthropicAuth(cfgB); got != "bearer" {
		t.Fatalf("expected provider-wide learned auth bearer across models, got %q", got)
	}
	if got := cache.LearnedAnthropicAuth(other); got != "" {
		t.Fatalf("learned auth leaked to other provider: %q", got)
	}
}
