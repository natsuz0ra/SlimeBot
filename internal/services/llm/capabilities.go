package llm

import (
	"strings"

	"slimebot/internal/domain"
	"slimebot/internal/services/llm/catalog"
)

// ProviderCapabilities controls the shared Chat Completions request shape.
type ProviderCapabilities struct {
	SupportsDeveloperRole   bool
	UsesMaxCompletionTokens bool
}

func ResolveCapabilities(cfg ModelRuntimeConfig) ProviderCapabilities {
	switch NormalizeProviderName(cfg.Provider) {
	case ProviderAnthropic, ProviderGemini:
		return ProviderCapabilities{}
	}
	host := endpointHost(cfg.BaseURL)
	official := host == "api.openai.com" || domain.IsAzureHost(host) || cfg.PresetID == "azure"
	developer := official || !isDashScope(cfg.PresetID, host)
	id := catalog.NormalizeID(cfg.Model)
	completion := official || strings.HasPrefix(id, "gpt-") || oSeries.MatchString(id)
	return ProviderCapabilities{SupportsDeveloperRole: developer, UsesMaxCompletionTokens: developer && completion}
}
