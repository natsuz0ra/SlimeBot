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
