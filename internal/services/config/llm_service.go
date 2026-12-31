package config

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
)

type LLMConfigInput struct {
	Name              string
	ProviderID        string
	Provider          string
	BaseURL           string
	APIKey            string
	Model             string
	ContextSize       int
	ContextSizeSource string
	// SupportsVision is nil to keep the default (images inline) and false to send images as text.
	SupportsVision *bool
}

type LLMConfigCreateInput = LLMConfigInput

type LLMConfigService struct {
	store              domain.LLMConfigStore
	providers          domain.LLMProviderStore
	defaultContextSize int
}

func NewLLMConfigService(store domain.LLMConfigStore, defaultContextSize ...int) *LLMConfigService {
	size := constants.DefaultContextSize
	if len(defaultContextSize) > 0 && defaultContextSize[0] > 0 {
		size = defaultContextSize[0]
	}
	providers, _ := store.(domain.LLMProviderStore)
	return &LLMConfigService{store: store, providers: providers, defaultContextSize: size}
}

func (s *LLMConfigService) List(ctx context.Context) ([]domain.LLMConfig, error) {
	items, err := s.store.ListLLMConfigs(ctx)
	for i := range items {
		hydrateThinking(&items[i])
	}
	return items, err
}

func (s *LLMConfigService) Create(ctx context.Context, input LLMConfigCreateInput) (*domain.LLMConfig, error) {
	config, err := s.buildConfig(ctx, input)
	if err != nil {
		return nil, err
	}
	created, err := s.store.CreateLLMConfig(ctx, config)
	if err == nil {
		hydrateThinking(created)
	}
	return created, err
}

func (s *LLMConfigService) Get(ctx context.Context, id string) (*domain.LLMConfig, error) {
	model, err := s.store.GetLLMConfigByID(ctx, id)
	if err == nil {
		hydrateThinking(model)
	}
	return model, err
}

func hydrateThinking(model *domain.LLMConfig) {
	model.Thinking = llm.ResolveThinkingCapability(llm.ModelRuntimeConfig{
		Provider: model.Provider, PresetID: model.ProviderPresetID, RegionID: model.ProviderRegionID, BaseURL: model.BaseURL, Model: model.Model,
	})
}

func (s *LLMConfigService) Update(ctx context.Context, id string, input LLMConfigInput) error {
	config, err := s.buildConfig(ctx, input)
	if err != nil {
		return err
	}
	return s.store.UpdateLLMConfig(ctx, id, config)
}

func (s *LLMConfigService) buildConfig(ctx context.Context, input LLMConfigInput) (domain.LLMConfig, error) {
	input.ProviderID = strings.TrimSpace(input.ProviderID)
	input.Model = strings.TrimSpace(input.Model)
	config := domain.LLMConfig{
		Name: strings.TrimSpace(input.Name), ProviderID: input.ProviderID, Model: input.Model,
	}
	if input.ProviderID != "" {
		provider, err := s.providers.GetLLMProvider(ctx, input.ProviderID)
		if err != nil {
			return domain.LLMConfig{}, err
		}
		config.Provider, config.BaseURL, config.APIKey = provider.Protocol, provider.BaseURL, providerRuntimeKey(*provider)
		config.ProviderName, config.ProviderIcon = provider.Name, provider.Icon
		config.ProviderPresetID, config.ProviderRegionID = provider.PresetID, provider.RegionID
		config.ProviderAuthHeader, config.ProviderHeaders = provider.AuthHeader, provider.Headers
	} else {
		protocol, err := llm.ParseProviderName(input.Provider)
		if err != nil {
			return domain.LLMConfig{}, err
		}
		config.Provider = protocol
		baseURL := strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
		endpoint, err := providerEndpoint(baseURL, protocol, "")
		if err != nil {
			return domain.LLMConfig{}, err
		}
		config.BaseURL = endpoint.String()
		config.APIKey = strings.TrimSpace(input.APIKey)
	}
	config.ContextSize, config.ContextSizeSource = s.contextSizeForInput(ctx, input)
	config.SupportsVision = input.SupportsVision
	return config, nil
}

type LLMProviderInput struct {
	Name        string            `json:"name"`
	Protocol    string            `json:"protocol"`
	BaseURL     string            `json:"baseUrl"`
	APIKey      string            `json:"apiKey"`
	ClearAPIKey bool              `json:"clearApiKey"`
	PresetID    string            `json:"presetId"`
	Icon        string            `json:"icon"`
	RegionID    string            `json:"regionId"`
	AuthHeader  string            `json:"authHeader"`
	Headers     map[string]string `json:"headers"`
}

func (s *LLMConfigService) ListProviders(ctx context.Context) ([]domain.LLMProvider, error) {
	return s.providers.ListLLMProviders(ctx)
}

func (s *LLMConfigService) CreateProvider(ctx context.Context, input LLMProviderInput) (*domain.LLMProvider, error) {
	provider, err := PrepareProvider(input)
	if err != nil {
		return nil, err
	}
	return s.providers.CreateLLMProvider(ctx, provider)
}

func (s *LLMConfigService) UpdateProvider(ctx context.Context, id string, input LLMProviderInput) error {
	input.APIKey = strings.TrimSpace(input.APIKey)
	return s.providers.UpdateLLMProvider(ctx, id, func(current domain.LLMProvider) (domain.LLMProvider, error) {
		if input.ClearAPIKey {
			input.APIKey = ""
		} else if input.APIKey == "" {
			input.APIKey = current.APIKey
		}
		return buildProvider(input)
	})
}

func (s *LLMConfigService) DeleteProvider(ctx context.Context, id string) error {
	return s.providers.DeleteLLMProvider(ctx, id)
}

func buildProvider(input LLMProviderInput) (domain.LLMProvider, error) {
	item := domain.LLMProvider{
		Name: strings.TrimSpace(input.Name), APIKey: input.APIKey,
		PresetID: strings.TrimSpace(input.PresetID), Icon: strings.TrimSpace(input.Icon),
		RegionID: strings.TrimSpace(input.RegionID), AuthHeader: strings.TrimSpace(input.AuthHeader),
	}
	preset := providerPreset(item.PresetID)
	if item.PresetID != "" && preset.ID == "" {
		return item, fmt.Errorf("unknown provider preset %q", item.PresetID)
	}
	protocol := input.Protocol
	if protocol == "" {
		protocol = preset.Protocol
	}
	protocol, err := llm.ParseProviderName(protocol)
	if err != nil {
		return item, err
	}
	item.Protocol = protocol
	baseURL := strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	region := preset.region(item.RegionID, protocol, baseURL)
	if item.RegionID != "" && region.ID == "" {
		return item, fmt.Errorf("unknown provider region %q", item.RegionID)
	}
	item.RegionID = region.ID
	if baseURL == "" {
		if region.ID != "" {
			baseURL = region.Endpoints[protocol]
		} else {
			baseURL = preset.Endpoints[protocol]
		}
	}
	if item.Name == "" || baseURL == "" {
		return item, errors.New("provider name and baseUrl are required")
	}
	if item.Icon == "" {
		item.Icon = preset.Icon
	} else if !knownProviderIcon(item.Icon) {
		return item, fmt.Errorf("unknown provider icon %q", item.Icon)
	}
	if item.AuthHeader != "" && item.AuthHeader != "x-api-key" && item.AuthHeader != "bearer" {
		return item, errors.New("invalid provider authHeader")
	}
	endpoint, err := providerEndpoint(baseURL, protocol, item.PresetID)
	if err != nil {
		return item, err
	}
	item.BaseURL = endpoint.String()
	host := endpoint.Hostname()
	if protocol == llm.ProviderAnthropic && item.APIKey == "" && !preset.NoKey && !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback() {
		return item, errors.New("Anthropic API key is required")
	}
	item.Headers, err = normalizeProviderHeaders(input.Headers)
	return item, err
}

func providerEndpoint(baseURL, protocol, presetID string) (*url.URL, error) {
	if presetID == "azure" && !strings.Contains(baseURL, "://") {
		baseURL = "https://" + baseURL
	}
	endpoint, err := url.Parse(baseURL)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" {
		return nil, errors.New("invalid provider baseUrl")
	}
	host := strings.ToLower(endpoint.Hostname())
	if presetID == "azure" && !strings.ContainsAny(host, ".:") && host != "localhost" {
		endpoint.Host = host + ".openai.azure.com"
		host = endpoint.Host
	}
	if domain.IsAzureHost(host) && protocol == llm.ProviderOpenAI {
		llm.SetAzureOpenAIBase(endpoint)
	}
	if endpoint.RawQuery != "" || endpoint.ForceQuery {
		return nil, errors.New("invalid provider baseUrl")
	}
	if protocol == llm.ProviderGemini && (endpoint.Path == "" || endpoint.Path == "/") {
		endpoint.Path = "/v1beta"
	}
	return endpoint, nil
}

func normalizeProviderHeaders(input map[string]string) (map[string]string, error) {
	headers := make(map[string]string, len(input))
	for name, value := range input {
		if strings.ContainsAny(name, "\r\n") || strings.IndexFunc(value, func(r rune) bool { return r < ' ' && r != '\t' || r == 127 }) >= 0 {
			return nil, errors.New("invalid provider header")
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		for _, r := range name {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_\x60|~", r)) {
				return nil, fmt.Errorf("invalid provider header name %q", name)
			}
		}
		name = http.CanonicalHeaderKey(name)
		if _, duplicate := headers[name]; duplicate {
			return nil, fmt.Errorf("duplicate provider header %q", name)
		}
		headers[name] = value
	}
	return headers, nil
}

func providerRuntimeKey(provider domain.LLMProvider) string {
	if provider.APIKey != "" {
		return provider.APIKey
	}
	return llm.NoAPIKey
}

func (s *LLMConfigService) Delete(ctx context.Context, id string) error {
	return s.store.DeleteLLMConfig(ctx, id)
}

func (s *LLMConfigService) contextSizeForInput(ctx context.Context, input LLMConfigInput) (int, string) {
	switch input.ContextSizeSource {
	case "detected":
		if input.ContextSize > 0 {
			return input.ContextSize, "detected"
		}
	case "fallback":
		return s.defaultContextSize, "fallback"
	case "auto":
		if input.ProviderID != "" && input.Model != "" {
			models, err := s.DiscoverModels(ctx, input.ProviderID)
			if err == nil {
				for _, model := range models {
					if model.ID == input.Model && model.ContextSize > 0 {
						return model.ContextSize, "detected"
					}
				}
			}
		}
		return s.defaultContextSize, "fallback"
	}
	if input.ContextSize > 0 {
		return input.ContextSize, "manual"
	}
	return s.defaultContextSize, "fallback"
}

// PrepareProvider validates a named provider before an explicit-key import.
func PrepareProvider(input LLMProviderInput) (domain.LLMProvider, error) {
	input.APIKey = strings.TrimSpace(input.APIKey)
	return buildProvider(input)
}
