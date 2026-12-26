package llm

import (
	"slices"
	"testing"
)

func TestWebSearchPlanOfficialRoutesAndPurposes(t *testing.T) {
	for _, tc := range []struct{ protocol, url, preset, want string }{
		{ProviderOpenAI, "https://api.deepseek.com/v1", "deepseek", "deepseek"},
		{ProviderAnthropic, "https://api.deepseek.com/anthropic", "", "deepseek"},
		{ProviderAnthropic, "https://api.anthropic.com", "anthropic", "anthropic"},
		{ProviderGemini, "https://generativelanguage.googleapis.com/v1beta", "", "google"},
		{ProviderGemini, "https://us-central1-aiplatform.googleapis.com/v1/publishers/google", "", "google"},
		{ProviderOpenAI, "https://dashscope-intl.aliyuncs.com/compatible-mode/v1", "", "qwen"},
		{ProviderDeepSeek, "", "deepseek", "deepseek"},
		{ProviderOpenAI, "https://openrouter.ai/api/v1", "deepseek", ""},
		{ProviderAnthropic, "https://api.deepseek.com.proxy.test", "anthropic", ""},
		{ProviderGemini, "https://opencode.ai/inference/go/google/v1beta", "google", ""},
		{ProviderOpenAI, "https://generativelanguage.googleapis.com/v1beta/openai", "google", ""},
		{ProviderAnthropic, "https://dashscope.aliyuncs.com/apps/anthropic", "", ""},
	} {
		cfg := ModelRuntimeConfig{Provider: tc.protocol, BaseURL: tc.url, PresetID: tc.preset, Purpose: "chat", WebSearchMode: WebSearchAuto}
		if got := ResolveWebSearchPlan(cfg, nil); got != tc.want {
			t.Errorf("%+v: got %q, want %q", cfg, got, tc.want)
		}
		for _, purpose := range []string{"", "title", "approval_review", "compaction", "memory", "prompt_suggestion", "skill_learning", "voice_cleanup"} {
			other := cfg
			other.Purpose = purpose
			if got := ResolveWebSearchPlan(other, nil); got != "" {
				t.Errorf("purpose %q unexpectedly enabled %q", purpose, got)
			}
		}
		for _, mode := range []string{"", WebSearchToolOnly, WebSearchOff} {
			other := cfg
			other.WebSearchMode = mode
			if got := ResolveWebSearchPlan(other, nil); got != "" {
				t.Errorf("mode %q unexpectedly enabled %q", mode, got)
			}
		}
	}
}

func TestWebSearchRefusalRestoresLocalTool(t *testing.T) {
	cfg := ModelRuntimeConfig{ProviderID: "test", Provider: ProviderGemini, BaseURL: "https://generativelanguage.googleapis.com/v1beta", Model: "flash", Purpose: "chat", WebSearchMode: WebSearchAuto}
	var cache RefusalCache
	defs := []ToolDef{{Name: "first"}, {Name: WebSearchFunction}, {Name: "web_extract__extract"}}
	ctx := WithWebSearchFallback(t.Context(), defs)
	native := ResolveWebSearchPlan(cfg, &cache)
	first := SearchToolDefs(cfg, native, defs)
	if len(first) != 2 || first[1].Name != "web_extract__extract" {
		t.Fatalf("unexpected native definitions: %+v", first)
	}
	if cache.LearnWebSearch(cfg, native, 429, "google_search is rate limited") ||
		cache.LearnWebSearch(cfg, native, 400, "invalid model name") ||
		!cache.LearnWebSearch(cfg, native, 422, "Tool use with function calling is unsupported") {
		t.Fatal("unexpected native refusal classification")
	}
	native = ResolveWebSearchPlan(cfg, &cache)
	retry := WebSearchAttemptDefs(ctx, cfg, native, first)
	if native != "" || !slices.EqualFunc(defs, retry, func(a, b ToolDef) bool { return a.Name == b.Name }) {
		t.Fatalf("fallback did not restore original functions: %+v %q", retry, native)
	}
	cfg.WebSearchMode = WebSearchOff
	if got := WebSearchAttemptDefs(ctx, cfg, "", defs); len(got) != 2 {
		t.Fatalf("off retained local search: %+v", got)
	}
	cfg.WebSearchMode, cfg.Model = WebSearchAuto, "pro"
	if ResolveWebSearchPlan(cfg, &cache) != "google" {
		t.Fatal("refusal leaked to another model")
	}
}
