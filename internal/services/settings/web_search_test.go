package settings

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
)

type savedSearchProviders struct {
	*memorySettingsStore
	providers []domain.LLMProvider
}

func (s savedSearchProviders) ListLLMProviders(context.Context) ([]domain.LLMProvider, error) {
	return s.providers, nil
}

func TestWebSearchCredentialPrecedence(t *testing.T) {
	store := savedSearchProviders{providers: []domain.LLMProvider{
		{BaseURL: "https://api.moonshot.cn/v1", APIKey: "saved-kimi"},
		{BaseURL: "https://open.bigmodel.cn/api/paas/v4", APIKey: "saved-glm"},
		{BaseURL: "https://api.deepseek.com/v1", APIKey: "saved-deepseek"},
	}}
	current := llm.ModelRuntimeConfig{PresetID: "moonshot", BaseURL: "https://api.moonshot.ai/anthropic", APIKey: "current-kimi"}
	for _, tc := range []struct {
		name, selection, key, wantProvider, wantKey string
		current                                     llm.ModelRuntimeConfig
		reuse                                       bool
	}{
		{"dedicated auto", "auto", "tvly-secret", "tavily", "tvly-secret", llm.ModelRuntimeConfig{}, false},
		{"generic dedicated", "auto", "old-key", "tavily", "old-key", llm.ModelRuntimeConfig{}, false},
		{"current route beats tavily", "auto", "tvly-secret", "kimi", "current-kimi", current, true},
		{"current route", "auto", "", "kimi", "current-kimi", current, true},
		{"saved order", "auto", "", "deepseek", "saved-deepseek", llm.ModelRuntimeConfig{}, true},
		{"explicit key", "zhipu", "dedicated-glm", "zhipu", "dedicated-glm", current, false},
		{"explicit reuse", "zhipu", "", "zhipu", "saved-glm", current, true},
		{"explicit missing key", "tavily", "", "tavily", "", current, false},
		{"relay preset", "auto", "", "deepseek", "saved-deepseek", llm.ModelRuntimeConfig{PresetID: "moonshot", BaseURL: "https://openrouter.ai/api/v1", APIKey: "relay-key"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credential, status, err := ResolveWebSearch(t.Context(), WebSearchSettings{Provider: tc.selection, APIKey: tc.key}, tc.current, store)
			if err != nil || credential.Provider != tc.wantProvider || credential.APIKey != tc.wantKey || credential.UsingModelKey != tc.reuse {
				t.Fatalf("credential = %+v, %v", credential, err)
			}
			if tc.wantKey == "" && status.ResolvedProvider != "" || tc.wantKey != "" && status.ResolvedProvider != tc.wantProvider || len(status.AvailableProviders) != 4 {
				t.Fatalf("status = %+v", status)
			}
			if tc.name == "current route" && credential.Endpoint != "https://api.moonshot.ai/v1/tools/search" {
				t.Fatalf("Kimi used the wrong region: %s", credential.Endpoint)
			}
		})
	}
}

func TestWebSearchSettingsClearKeyAndExposeOnlyAvailability(t *testing.T) {
	t.Setenv("SLIMEBOT_HOME", t.TempDir())
	t.Setenv(constants.SettingWebSearchAPIKey, "legacy-tavily")
	store := savedSearchProviders{
		memorySettingsStore: &memorySettingsStore{values: map[string]string{}},
		providers:           []domain.LLMProvider{{BaseURL: "https://api.deepseek.com/v1", APIKey: "model-secret"}},
	}
	service := NewSettingsService(store)
	got, err := service.Get(t.Context())
	if err != nil || got.WebSearchMode != "auto" || got.WebSearchProvider != "auto" || got.WebSearchAPIKey != "legacy-tavily" {
		t.Fatalf("legacy defaults = %+v, %v", got, err)
	}
	if err := service.Update(t.Context(), UpdateSettingsInput{
		WebSearchMode: stringPtr("tool_only"), WebSearchProvider: stringPtr("deepseek"), WebSearchAPIKey: stringPtr(""),
	}); err != nil {
		t.Fatal(err)
	}
	got, err = service.Get(t.Context())
	if err != nil || got.WebSearchMode != "tool_only" || got.WebSearchProvider != "deepseek" || got.WebSearchAPIKey != "" ||
		got.WebSearchStatus.ResolvedProvider != "deepseek" || !got.WebSearchStatus.UsingModelKey || os.Getenv(constants.SettingWebSearchAPIKey) != "" {
		t.Fatalf("updated settings = %+v, %v", got, err)
	}
	body, err := json.Marshal(got.WebSearchStatus)
	if err != nil || strings.Contains(string(body), "model-secret") {
		t.Fatalf("status disclosed the model key: %s, %v", body, err)
	}
	err = service.Update(t.Context(), UpdateSettingsInput{WebSearchMode: stringPtr("off"), WebSearchProvider: stringPtr("unknown")})
	if !errors.Is(err, apperrors.ErrInvalidInput) || store.values[constants.SettingWebSearchMode] != "tool_only" {
		t.Fatalf("invalid request modified settings: %v, %+v", err, store.values)
	}
}

func TestWebSearchMultiKeysAndActiveModelVendorPriority(t *testing.T) {
	t.Setenv("SLIMEBOT_HOME", t.TempDir())
	for _, env := range []string{
		constants.SettingWebSearchAPIKey,
		constants.SettingWebSearchDeepSeekAPIKey,
		constants.SettingWebSearchZhipuAPIKey,
		constants.SettingWebSearchKimiAPIKey,
	} {
		t.Setenv(env, "")
	}
	store := savedSearchProviders{
		memorySettingsStore: &memorySettingsStore{values: map[string]string{}},
		providers: []domain.LLMProvider{
			{BaseURL: "https://api.deepseek.com/v1", APIKey: "ds-model-key"},
			{BaseURL: "https://open.bigmodel.cn/api/paas/v4", APIKey: "zp-model-key"},
		},
	}
	service := NewSettingsService(store)
	keys := map[string]string{
		"tavily":   "tvly-dedicated",
		"deepseek": "ds-dedicated",
		"zhipu":    "",
		"kimi":     "kimi-dedicated",
	}
	if err := service.Update(t.Context(), UpdateSettingsInput{
		WebSearchMode:     stringPtr("auto"),
		WebSearchProvider: stringPtr("auto"),
		WebSearchAPIKeys:  &keys,
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadWebSearchSettings(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIKeys["tavily"] != "tvly-dedicated" || cfg.APIKeys["deepseek"] != "ds-dedicated" || cfg.APIKeys["kimi"] != "kimi-dedicated" {
		t.Fatalf("unexpected multi keys: %+v", cfg.APIKeys)
	}
	// Active DeepSeek model prefers DeepSeek search over Tavily.
	cred, _, err := ResolveWebSearch(t.Context(), cfg, llm.ModelRuntimeConfig{BaseURL: "https://api.deepseek.com/v1", APIKey: "ds-model-key"}, store)
	if err != nil || cred.Provider != "deepseek" || cred.APIKey != "ds-dedicated" || cred.UsingModelKey {
		t.Fatalf("deepseek model should prefer deepseek dedicated search key, got %+v err=%v", cred, err)
	}
	// Active Zhipu model reuses Zhipu model key over Tavily.
	cred, _, err = ResolveWebSearch(t.Context(), cfg, llm.ModelRuntimeConfig{BaseURL: "https://open.bigmodel.cn/api/paas/v4", APIKey: "zp-model-key"}, store)
	if err != nil || cred.Provider != "zhipu" || cred.APIKey != "zp-model-key" || !cred.UsingModelKey {
		t.Fatalf("zhipu model should prefer zhipu model key over tavily, got %+v err=%v", cred, err)
	}
	// Active non-search-vendor model (e.g. Anthropic) falls back to Tavily.
	cred, _, err = ResolveWebSearch(t.Context(), cfg, llm.ModelRuntimeConfig{BaseURL: "https://api.anthropic.com", APIKey: "ant-key"}, store)
	if err != nil || cred.Provider != "tavily" || cred.APIKey != "tvly-dedicated" {
		t.Fatalf("other model should fall back to tavily, got %+v err=%v", cred, err)
	}
}
