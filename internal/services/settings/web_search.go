package settings

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/runtime"
	"slimebot/internal/services/llm"
)

var searchProviders = [...]string{"tavily", "deepseek", "zhipu", "kimi"}

var searchProviderEnvKeys = map[string]string{
	"tavily":   constants.SettingWebSearchAPIKey,
	"deepseek": constants.SettingWebSearchDeepSeekAPIKey,
	"zhipu":    constants.SettingWebSearchZhipuAPIKey,
	"kimi":     constants.SettingWebSearchKimiAPIKey,
}

type WebSearchSettings struct {
	Mode, Provider, APIKey string
	APIKeys                map[string]string
}

type WebSearchBackendStatus struct {
	Provider      string `json:"provider"`
	Ready         bool   `json:"ready"`
	UsingModelKey bool   `json:"usingModelKey"`
	HasModelKey   bool   `json:"hasModelKey"`
}

type WebSearchStatus struct {
	ResolvedProvider   string                   `json:"resolvedProvider"`
	UsingModelKey      bool                     `json:"usingModelKey"`
	AvailableProviders []WebSearchBackendStatus `json:"availableProviders"`
}

func LoadWebSearchSettings(ctx context.Context, store domain.SettingsStore) (WebSearchSettings, error) {
	cfg := WebSearchSettings{Mode: llm.WebSearchAuto, Provider: llm.WebSearchAuto}
	if store != nil {
		mode, err := store.GetSetting(ctx, constants.SettingWebSearchMode)
		if err != nil {
			return cfg, err
		}
		switch mode {
		case llm.WebSearchAuto, llm.WebSearchToolOnly, llm.WebSearchOff:
			cfg.Mode = mode
		}
		provider, err := store.GetSetting(ctx, constants.SettingWebSearchProvider)
		if err != nil {
			return cfg, err
		}
		if validWebSearchProvider(provider) {
			cfg.Provider = provider
		}
	}
	cfg.APIKeys = make(map[string]string, len(searchProviders))
	for _, provider := range searchProviders {
		envKey := searchProviderEnvKeys[provider]
		key, found, err := runtime.ReadOptionalEnvValue(envKey)
		if err != nil {
			return cfg, err
		}
		normalized := normalizeWebSearchKey(key)
		if !found || strings.TrimSpace(key) == constants.WebSearchAPIKeyPlaceholder {
			normalized = normalizeWebSearchKey(os.Getenv(envKey))
		}
		cfg.APIKeys[provider] = normalized
	}
	cfg.APIKey = cfg.APIKeys["tavily"]
	return cfg, nil
}

func normalizeWebSearchKey(key string) string {
	key = strings.TrimSpace(key)
	if key == constants.WebSearchAPIKeyPlaceholder {
		return ""
	}
	return key
}

func validWebSearchProvider(provider string) bool {
	if provider == llm.WebSearchAuto {
		return true
	}
	for _, supported := range searchProviders {
		if provider == supported {
			return true
		}
	}
	return false
}

func (s *SettingsService) updateWebSearch(ctx context.Context, input UpdateSettingsInput) error {
	if input.WebSearchMode != nil {
		switch *input.WebSearchMode {
		case llm.WebSearchAuto, llm.WebSearchToolOnly, llm.WebSearchOff:
		default:
			return fmt.Errorf("%w: invalid web search mode", apperrors.ErrInvalidInput)
		}
	}
	if input.WebSearchProvider != nil && !validWebSearchProvider(*input.WebSearchProvider) {
		return fmt.Errorf("%w: invalid web search provider", apperrors.ErrInvalidInput)
	}
	if input.WebSearchAPIKey != nil && strings.ContainsAny(*input.WebSearchAPIKey, "\r\n\x00") {
		return fmt.Errorf("%w: invalid web search API key", apperrors.ErrInvalidInput)
	}
	if input.WebSearchAPIKeys != nil {
		for provider, key := range *input.WebSearchAPIKeys {
			if _, ok := searchProviderEnvKeys[provider]; !ok {
				return fmt.Errorf("%w: invalid web search provider %q", apperrors.ErrInvalidInput, provider)
			}
			if strings.ContainsAny(key, "\r\n\x00") {
				return fmt.Errorf("%w: invalid web search API key", apperrors.ErrInvalidInput)
			}
		}
	}
	for key, value := range map[string]*string{
		constants.SettingWebSearchMode:     input.WebSearchMode,
		constants.SettingWebSearchProvider: input.WebSearchProvider,
	} {
		if value != nil {
			if err := s.store.SetSetting(ctx, key, *value); err != nil {
				return err
			}
		}
	}
	if input.WebSearchAPIKey != nil {
		key := normalizeWebSearchKey(*input.WebSearchAPIKey)
		if err := runtime.UpsertEnvValue(constants.SettingWebSearchAPIKey, key); err != nil {
			return err
		}
		if err := os.Setenv(constants.SettingWebSearchAPIKey, key); err != nil {
			return err
		}
	}
	if input.WebSearchAPIKeys != nil {
		for provider, raw := range *input.WebSearchAPIKeys {
			envKey := searchProviderEnvKeys[provider]
			key := normalizeWebSearchKey(raw)
			if err := runtime.UpsertEnvValue(envKey, key); err != nil {
				return err
			}
			if err := os.Setenv(envKey, key); err != nil {
				return err
			}
		}
	}
	return nil
}

type webSearchProviderLister interface {
	ListLLMProviders(context.Context) ([]domain.LLMProvider, error)
}

type webSearchModelLister interface {
	ListLLMConfigs(context.Context) ([]domain.LLMConfig, error)
}

type webSearchModelReader interface {
	GetLLMConfigByID(context.Context, string) (*domain.LLMConfig, error)
}

func webSearchRoute(preset, baseURL string) (string, string) {
	u, _ := url.Parse(strings.TrimSpace(baseURL))
	host := ""
	if u != nil {
		host = strings.ToLower(u.Hostname())
	}
	switch host {
	case "api.deepseek.com":
		return "deepseek", ""
	case "open.bigmodel.cn":
		return "zhipu", ""
	case "api.moonshot.cn", "api.moonshot.ai":
		return "kimi", "https://" + host + "/v1/tools/search"
	}
	if strings.TrimSpace(baseURL) == "" {
		switch preset {
		case "deepseek", "zhipu":
			return preset, ""
		case "moonshot", "moonshot-cn", "kimi":
			return "kimi", ""
		}
	}
	return "", ""
}

func modelSearchCredential(preset, baseURL, key string) domain.WebSearchCredential {
	provider, endpoint := webSearchRoute(preset, baseURL)
	key = strings.TrimSpace(key)
	if key == llm.NoAPIKey {
		key = ""
	}
	return domain.WebSearchCredential{Provider: provider, APIKey: key, Endpoint: endpoint, UsingModelKey: true}
}

// ResolveWebSearch uses the current route before other stored model providers.
func ResolveWebSearch(ctx context.Context, cfg WebSearchSettings, current llm.ModelRuntimeConfig, store any) (domain.WebSearchCredential, WebSearchStatus, error) {
	currentKey := modelSearchCredential(current.PresetID, current.BaseURL, current.APIKey)
	keys := make(map[string]domain.WebSearchCredential)
	add := func(key domain.WebSearchCredential) {
		if key.Provider != "" && key.APIKey != "" && keys[key.Provider].APIKey == "" {
			keys[key.Provider] = key
		}
	}
	add(currentKey)
	if lister, ok := store.(webSearchProviderLister); ok {
		items, err := lister.ListLLMProviders(ctx)
		if err != nil {
			return domain.WebSearchCredential{}, WebSearchStatus{}, err
		}
		for _, item := range items {
			add(modelSearchCredential(item.PresetID, item.BaseURL, item.APIKey))
		}
	}
	if lister, ok := store.(webSearchModelLister); ok {
		items, err := lister.ListLLMConfigs(ctx)
		if err != nil {
			return domain.WebSearchCredential{}, WebSearchStatus{}, err
		}
		for _, item := range items {
			add(modelSearchCredential(item.ProviderPresetID, item.BaseURL, item.APIKey))
		}
	}

	dedicatedKeys := make(map[string]string, len(searchProviders))
	for provider, raw := range cfg.APIKeys {
		if normalized := normalizeWebSearchKey(raw); normalized != "" {
			dedicatedKeys[provider] = normalized
		}
	}
	if legacy := normalizeWebSearchKey(cfg.APIKey); legacy != "" && dedicatedKeys["tavily"] == "" {
		dedicatedProvider := cfg.Provider
		if dedicatedProvider == "" || dedicatedProvider == llm.WebSearchAuto {
			dedicatedProvider = "tavily"
			if !strings.HasPrefix(legacy, "tvly-") {
				for _, provider := range searchProviders[1:] {
					if keys[provider].APIKey == legacy {
						dedicatedProvider = provider
						break
					}
				}
			}
		}
		if dedicatedKeys[dedicatedProvider] == "" {
			dedicatedKeys[dedicatedProvider] = legacy
		}
	}

	status := WebSearchStatus{}
	resolved := make(map[string]domain.WebSearchCredential)
	for _, provider := range searchProviders {
		key := keys[provider]
		hasModelKey := key.APIKey != ""
		if dedicated := dedicatedKeys[provider]; dedicated != "" {
			key.APIKey = dedicated
			key.UsingModelKey = false
		}
		key.Provider = provider
		resolved[provider] = key
		status.AvailableProviders = append(status.AvailableProviders, WebSearchBackendStatus{
			Provider: provider, Ready: key.APIKey != "", UsingModelKey: key.APIKey != "" && key.UsingModelKey, HasModelKey: hasModelKey,
		})
	}

	selected := resolved[cfg.Provider]
	if cfg.Provider == llm.WebSearchAuto {
		order := make([]string, 0, len(searchProviders)+1)
		if currentKey.Provider != "" {
			order = append(order, currentKey.Provider)
		}
		order = append(order, searchProviders[:]...)
		for _, provider := range order {
			if key := resolved[provider]; key.APIKey != "" {
				selected = key
				break
			}
		}
	}
	if selected.APIKey != "" {
		status.ResolvedProvider = selected.Provider
		status.UsingModelKey = selected.UsingModelKey
	}
	return selected, status, nil
}
