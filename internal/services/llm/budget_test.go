package llm

import (
	"errors"
	"testing"
)

func TestDefaultOutputReserveSurvivesResolution(t *testing.T) {
	for _, tc := range []struct {
		model        string
		window, want int
	}{
		{"unknown", 8192, 2048},
		{"unknown", 128000, 16384},
		{"gpt-5-mini", 400000, min(100000, ModelCatalogSpec(ModelRuntimeConfig{Model: "gpt-5-mini"}).Output)},
	} {
		c := ModelRuntimeConfig{Provider: ProviderOpenAI, Model: tc.model, ContextSize: tc.window}
		for range 3 {
			got, err := ResolveRequestConfig(c)
			if err != nil || !got.UnboundedOutput || got.MaxOutputTokens != tc.want {
				t.Fatalf("default reserve for %s: %+v, %v", tc.model, got, err)
			}
			c = got
		}
		c.SetOutputLimit(160)
		got, err := ResolveRequestConfig(c)
		if err != nil || got.UnboundedOutput || got.MaxOutputTokens != 160 {
			t.Fatalf("explicit cap lost: %+v, %v", got, err)
		}
	}
}

func TestRequestOutputAndThinkingBudget(t *testing.T) {
	c, err := ResolveRequestConfig(ModelRuntimeConfig{Provider: ProviderAnthropic, ContextSize: 32768, ThinkingLevel: "medium", MaxOutputTokens: 4096})
	if err != nil || c.MaxOutputTokens != 10001 {
		t.Fatalf("thinking/output mismatch: %+v %v", c, err)
	}
	if _, err := ResolveRequestConfig(ModelRuntimeConfig{Provider: ProviderAnthropic, ContextSize: 32000, ThinkingLevel: "max"}); err == nil {
		t.Fatal("incompatible thinking window accepted")
	}
}
func TestInputUsageDoesNotDoubleCountCachesOrIncludeOutput(t *testing.T) {
	openai := TokenUsage{InputTokens: 100, OutputTokens: 50, CacheReadInputTokens: 80, TotalTokens: 150}
	if openai.InputContextTokens(ProviderOpenAI) != 100 {
		t.Fatal("cached input/output counted twice")
	}
	anthropic := TokenUsage{InputTokens: 10, CacheReadInputTokens: 80, CacheCreationInputTokens: 20, OutputTokens: 50, TotalTokens: 160}
	if anthropic.InputContextTokens(ProviderAnthropic) != 110 {
		t.Fatal("anthropic cached input omitted")
	}
}
func TestOverflowClassificationRequiresSpecificContextSemantics(t *testing.T) {
	for _, s := range []string{"400 bad request", "401 unauthorized", "429 rate limit", "invalid tool_call_id"} {
		if IsContextWindowExceeded(ClassifyContextError(errors.New(s))) {
			t.Fatalf("misclassified %s", s)
		}
	}
	for _, s := range []string{"context_length_exceeded", "maximum context length is 4096", "prompt is too long"} {
		if !IsContextWindowExceeded(ClassifyContextError(errors.New(s))) {
			t.Fatalf("missing overflow %s", s)
		}
	}
}
