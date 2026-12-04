package llm

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"testing"
)

func TestPromptCacheRoutesAndBoundaries(t *testing.T) {
	messages := []ChatMessage{
		{Role: "system", Content: "fallback"}, {Role: "system", Content: "base", ContextLayer: "system"},
		{Role: "developer", Content: "work"}, {Role: "user", Content: "question"},
		{Role: "assistant", Content: "calling"}, {Role: "tool", Content: "result"},
		{Role: "user", Content: "transient", ContextLayer: "runtime_state"},
	}
	first, last, rolling := PromptCacheBreakpoints(messages, func(_ int, m ChatMessage) bool { return m.Content != "" })
	if first != 1 || last != 2 || !reflect.DeepEqual(rolling, []int{4, 5}) {
		t.Fatalf("breakpoints = %d %d %v", first, last, rolling)
	}
	ctx := WithPromptCacheScope(t.Context(), PromptCacheScope{ScopeID: "session", IsInteractive: true, TTL: "1h"})
	tools := []ToolDef{{Name: "read"}}
	for _, test := range []struct{ provider, base, model, ttl string }{
		{ProviderAnthropic, "https://api.anthropic.com/v1", "claude", "1h"},
		{ProviderAnthropic, "https://dashscope.aliyuncs.com/api/v2/apps/anthropic", "qwen3", "5m"},
		{ProviderAnthropic, "https://api.minimax.io/anthropic", "MiniMax-M3", ""},
		{ProviderOpenAI, "https://openrouter.ai/api/v1", "anthropic/claude-sonnet", "1h"},
		{ProviderOpenAI, "https://openrouter.ai/api/v1", "moonshotai/kimi-k2", "5m"},
		{ProviderOpenAI, "https://openrouter.ai/api/v1", "qwen/qwen3", "5m"},
		{ProviderOpenAI, "https://openrouter.ai/api/v1", "openai/gpt-5", ""},
		{ProviderOpenAI, "https://coding.qwencloudapi.com/v1", "model-alias", "5m"},
		{ProviderDeepSeek, "https://api.deepseek.com/v1", "deepseek-reasoner", ""},
		{ProviderOpenAI, "https://generic.invalid/v1", "claude", ""},
	} {
		c := ModelRuntimeConfig{Provider: test.provider, BaseURL: test.base, Model: test.model}
		if p := PlanPromptCache(ctx, c, messages, tools); p.TTL != test.ttl || p.Explicit != (test.ttl != "") {
			t.Errorf("%s %s = %+v, want TTL %q", test.base, test.model, p, test.ttl)
		}
	}
	cfg := ModelRuntimeConfig{Provider: ProviderAnthropic}
	for _, purpose := range []string{"title", "prompt_suggestion", "compaction", "memory", "skill_learning"} {
		cfg.Purpose = purpose
		if plan := PlanPromptCache(ctx, cfg, messages, tools); plan != (PromptCachePlan{}) {
			t.Errorf("%s enabled cache: %+v", purpose, plan)
		}
	}
	cfg.Purpose = "chat"
	if plan := PlanPromptCache(ctx, cfg, messages, nil); plan.Explicit {
		t.Fatalf("one user turn and runtime state led to an explicit cache write: %+v", plan)
	}
	machine := WithPromptCacheScope(ctx, PromptCacheScope{ScopeID: "session", IsInteractive: true, IsMachinePaced: true, TTL: "1h"})
	if plan := PlanPromptCache(machine, cfg, messages, tools); plan.TTL != "5m" {
		t.Fatalf("machine-paced cache = %+v", plan)
	}
}

func TestPromptCacheKeyIsContentAddressedAndScoped(t *testing.T) {
	messages := []ChatMessage{{Role: "system", Content: "system"}, {Role: "user", Content: "question"}}
	tools := []ToolDef{{Name: "read", Parameters: map[string]any{"z": 2, "a": 1}}}
	cfg := ModelRuntimeConfig{Provider: ProviderOpenAI, BaseURL: "https://api.openai.com/v1"}
	key := func(scope, root string) string {
		ctx := WithPromptCacheScope(t.Context(), PromptCacheScope{ScopeID: scope, RootScopeID: root})
		return PlanPromptCache(ctx, cfg, messages, tools).Key
	}
	hash := sha256.Sum256([]byte("root\x00system\x00" + `[{"Name":"read","Description":"","Parameters":{"a":1,"z":2}}]`))
	if got := key("root", "root"); got != fmt.Sprintf("pck_%x", hash[:12]) {
		t.Fatalf("unexpected key %q", got)
	}
	if key("child-a", "root") != key("child-b", "root") || key("root", "root") == key("other", "other") {
		t.Fatal("wrong OpenAI session/sibling scoping")
	}
	cfg.BaseURL = "https://example.openai.azure.com/openai/v1"
	if key("root", "root") == "" {
		t.Fatal("Azure cache key missing")
	}
	cfg.BaseURL = "https://api.x.ai/v1"
	if key("child-a", "root") == key("child-b", "root") {
		t.Fatal("xAI siblings shared a slot")
	}
}
