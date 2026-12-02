package catalog

import (
	"slices"
	"testing"
)

func TestNormalizeID(t *testing.T) {
	for input, want := range map[string]string{
		"  models/Gemini-3.1-Pro@default ":                   "gemini-3.1-pro",
		"publishers/google/models/gemini-3.5-flash@20261020": "gemini-3.5-flash",
		"us.anthropic.claude-sonnet-4-5-20250929-v1:0":       "claude-sonnet-4-5",
		"opencode/GLM-5-3-Flash:free [1M]（WB）":               "glm-5.3-flash",
		"accounts/fireworks/models/glm-5p3-flash":            "glm-5.3-flash",
		"moonshot/kimi-k3p1-pro-high-260828":                 "kimi-k3.1-pro",
		"openai/GPT-5.4-high-2026-03-05:exacto":              "gpt-5.4",
	} {
		if got := NormalizeID(input); got != want {
			t.Errorf("NormalizeID(%q)=%q, want %q", input, got, want)
		}
	}
	if spellingKey(NormalizeID("gemini-3-1-pro")) != spellingKey(NormalizeID("gemini-3.1-pro")) || versionless("claude-opus-5-6") != "claude-opus-#-#" {
		t.Fatal("numeric spellings or versionless shape do not match")
	}
}

func TestResolveModelSpecChecksProviderMakerAndKin(t *testing.T) {
	cases := []struct {
		catalogs             []string
		id, provider, option string
		inherited            bool
	}{
		{[]string{"openai"}, "openai/gpt-5.4-high", "openai", "effort", false},
		{[]string{"unlisted-relay"}, "xiaomi/mimo-v2.6-flash", "xiaomi", "toggle", false},
		{nil, "glm-5p3-flash", "zhipuai", "effort", false},
		{nil, "gpt-6.2-sol", "openai", "effort", true},
		{[]string{"google-vertex", "google"}, "gemini-4-argon", "google-vertex", "effort", false},
		{[]string{"amazon-bedrock"}, "global.anthropic.claude-sonnet-4-5-20250929-v1:0", "amazon-bedrock", "budget_tokens", false},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			got := ResolveModelSpec(tc.catalogs, tc.id)
			if got.Provider != tc.provider || got.Option(tc.option).Type == "" || got.Inherited != tc.inherited || got.Context <= 0 {
				t.Fatalf("unexpected specification: %+v", got)
			}
		})
	}
	for _, router := range []string{"unlisted/auto", "default", "free"} {
		if got := ResolveModelSpec(nil, router); got.ID != "" {
			t.Fatalf("router %s borrowed %+v", router, got)
		}
	}
	if got := ResolveModelSpec([]string{"deepseek"}, "deepseek-v4-pro"); !got.ToggleOff || slices.Contains(got.Option("effort").Values, "none") {
		t.Fatalf("DeepSeek switch leaked into raw effort values: %+v", got)
	}
}

func TestProviderCatalogRegions(t *testing.T) {
	for key, want := range map[[2]string][]string{
		{"zhipu", "coding"}:     {"zhipuai-coding-plan", "zhipuai"},
		{"zai", "api"}:          {"zai", "zhipuai"},
		{"volcengine", "agent"}: {"volcengine-coding-plan", "volcengine"},
		{"volcengine", "api"}:   {"volcengine"},
		{"xiaomi", "plan-sgp"}:  {"xiaomi-token-plan-sgp", "xiaomi"},
		{"qwen-token-plan", ""}: {"alibaba-token-plan-cn", "alibaba-cn", "alibaba"},
		{"azure", ""}:           {"azure", "openai"},
		{"aihubmix", ""}:        nil,
	} {
		if got := PresetCatalogIDs(key[0], key[1]); !slices.Equal(got, want) {
			t.Errorf("%q=%v, want %v", key, got, want)
		}
	}
}
