package llm

import (
	"context"
	"fmt"
	"strings"

	"slimebot/internal/apperrors"
)

// Provider abstracts streaming chat with optional tools.
type Provider interface {
	StreamChatWithTools(
		ctx context.Context,
		modelConfig ModelRuntimeConfig,
		messages []ChatMessage,
		toolDefs []ToolDef,
		callbacks StreamCallbacks,
	) (*StreamResult, error)
}

// Factory resolves Provider implementations by name.
// Implementations are registered to avoid import cycles.
type Factory struct {
	providers        map[string]Provider
	beginPrivacyTurn func(string) func()
	textProtector    func(context.Context, ModelRuntimeConfig, string) (string, error)
	observer         RequestObserver
}

func (f *Factory) SetRequestObserver(observer RequestObserver) { f.observer = observer }

func (f *Factory) SetPrivacyTurnHook(begin func(string) func()) { f.beginPrivacyTurn = begin }
func (f *Factory) BeginPrivacyTurn(id string) func() {
	if f != nil && f.beginPrivacyTurn != nil {
		return f.beginPrivacyTurn(id)
	}
	return func() {}
}

// SetTextProtector protects complete auxiliary input before callers shorten it.
// Configure it during application wiring, before the factory is shared.
func (f *Factory) SetTextProtector(protect func(context.Context, ModelRuntimeConfig, string) (string, error)) {
	f.textProtector = protect
}
func (f *Factory) ProtectText(ctx context.Context, cfg ModelRuntimeConfig, text string) (string, error) {
	if f.textProtector != nil {
		return f.textProtector(ctx, cfg, text)
	}
	return text, nil
}

// NewFactory builds a factory with OpenAI as the legacy default provider.
func NewFactory(openai Provider) *Factory {
	return &Factory{
		providers: map[string]Provider{
			ProviderOpenAI:   openai,
			ProviderDeepSeek: openai,
		},
	}
}

// Register adds a named provider implementation.
func (f *Factory) Register(name string, p Provider) {
	f.providers[NormalizeProviderName(name)] = p
}

// NormalizeProviderName canonicalizes protocol names for configuration and
// runtime lookup. An empty name retains the historical OpenAI default.
func NormalizeProviderName(provider string) string {
	normalized := strings.ToLower(strings.TrimSpace(provider))
	if normalized == "" {
		return ProviderOpenAI
	}
	return normalized
}

func ParseProviderName(provider string) (string, error) {
	name := NormalizeProviderName(provider)
	switch name {
	case ProviderOpenAI, ProviderDeepSeek, ProviderAnthropic, ProviderGemini:
		return name, nil
	default:
		return "", fmt.Errorf("%w: unsupported LLM provider %q (supported: %s, %s, %s, %s)", apperrors.ErrInvalidInput, name, ProviderOpenAI, ProviderDeepSeek, ProviderAnthropic, ProviderGemini)
	}
}

// ResolveProvider returns the implementation for a supported provider string.
// Unknown protocols and known protocols without an implementation are errors;
// neither case silently falls back to OpenAI.
func (f *Factory) ResolveProvider(provider string) (Provider, error) {
	name, err := ParseProviderName(provider)
	if err != nil {
		return nil, err
	}
	p, ok := f.providers[name]
	if !ok || p == nil {
		return nil, fmt.Errorf("%w: LLM provider %q is not initialized", apperrors.ErrInvalidInput, name)
	}
	return observedProvider{Provider: p, factory: f}, nil
}

// GetProvider retains the legacy no-error API for tests and compatibility
// callers. Known protocols may still use the historical OpenAI implementation
// fallback when their own implementation was not registered. Unknown protocol
// names return nil; production code must use ResolveProvider.
func (f *Factory) GetProvider(provider string) Provider {
	p, err := f.ResolveProvider(provider)
	if err == nil {
		return p
	}
	name, err := ParseProviderName(provider)
	if err != nil || name == ProviderGemini {
		return nil
	}
	fallback := f.providers[ProviderOpenAI]
	if fallback == nil {
		return nil
	}
	return observedProvider{Provider: fallback, factory: f}
}
