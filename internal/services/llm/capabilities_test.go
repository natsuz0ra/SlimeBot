package llm

import "testing"

func TestResolveCapabilitiesContracts(t *testing.T) {
	tests := []struct {
		name             string
		cfg              ModelRuntimeConfig
		developerRole    bool
		completionTokens bool
	}{
		{
			name:             "official OpenAI retains completion token budget",
			cfg:              ModelRuntimeConfig{Provider: ProviderOpenAI, BaseURL: "https://api.openai.com/v1", Model: "deployment-alias"},
			developerRole:    true,
			completionTokens: true,
		},
		{
			name:             "DeepSeek protocol uses the legacy token limit",
			cfg:              ModelRuntimeConfig{Provider: ProviderDeepSeek, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-chat"},
			developerRole:    true,
			completionTokens: false,
		},
		{
			name:             "DeepSeek host on OpenAI protocol uses the legacy token limit",
			cfg:              ModelRuntimeConfig{Provider: ProviderOpenAI, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-chat"},
			developerRole:    true,
			completionTokens: false,
		},
		{
			name:             "DeepSeek model on OpenAI compatible endpoint",
			cfg:              ModelRuntimeConfig{Provider: ProviderOpenAI, BaseURL: "https://example.com/v1", Model: "deepseek-v4-pro"},
			developerRole:    true,
			completionTokens: false,
		},
		{
			name:             "Anthropic uses Messages",
			cfg:              ModelRuntimeConfig{Provider: ProviderAnthropic, BaseURL: "https://api.anthropic.com", Model: "claude"},
			developerRole:    false,
			completionTokens: false,
		},
		{
			name:             "custom compatible endpoint retains legacy defaults",
			cfg:              ModelRuntimeConfig{Provider: ProviderOpenAI, BaseURL: "https://example.com/v1", Model: "custom-model"},
			developerRole:    true,
			completionTokens: false,
		},
		{
			name:             "custom compatible reasoning model",
			cfg:              ModelRuntimeConfig{Provider: ProviderOpenAI, BaseURL: "https://example.com/v1", Model: "gpt-5-mini"},
			developerRole:    true,
			completionTokens: true,
		},
		{
			name:             "Alibaba compatible mode disables developer role and completion budget",
			cfg:              ModelRuntimeConfig{Provider: ProviderOpenAI, BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Model: "gpt-5-alias"},
			developerRole:    false,
			completionTokens: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ResolveCapabilities(tt.cfg)
			if got.SupportsDeveloperRole != tt.developerRole || got.UsesMaxCompletionTokens != tt.completionTokens {
				t.Fatalf("ResolveCapabilities() = %+v, want developer=%v completion=%v", got, tt.developerRole, tt.completionTokens)
			}
		})
	}
}
