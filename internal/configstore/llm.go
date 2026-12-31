package configstore

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
)

type providerEntry struct {
	Name       string            `json:"name,omitempty"`
	Protocol   string            `json:"protocol,omitempty"`
	BaseURL    string            `json:"baseUrl,omitempty"`
	APIKey     string            `json:"apiKey,omitempty"`
	PresetID   string            `json:"presetId,omitempty"`
	Icon       string            `json:"icon,omitempty"`
	RegionID   string            `json:"regionId,omitempty"`
	AuthHeader string            `json:"authHeader,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
}

func providerFromDomain(item domain.LLMProvider) providerEntry {
	return providerEntry{
		Name: item.Name, Protocol: item.Protocol, BaseURL: item.BaseURL, APIKey: item.APIKey,
		PresetID: item.PresetID, Icon: item.Icon, RegionID: item.RegionID, AuthHeader: item.AuthHeader,
		Headers: item.Headers,
	}
}

func (p providerEntry) value(id string) domain.LLMProvider {
	headers := maps.Clone(p.Headers)
	if headers == nil {
		headers = map[string]string{}
	}
	return domain.LLMProvider{
		ID: id, Name: fallback(p.Name, id), Protocol: fallback(p.Protocol, llm.ProviderOpenAI),
		BaseURL: p.BaseURL, APIKey: p.APIKey, HasAPIKey: p.APIKey != "",
		PresetID: p.PresetID, Icon: p.Icon, RegionID: p.RegionID, AuthHeader: p.AuthHeader,
		Headers: headers, HeadersJSON: string(jsonValue(headers)),
	}
}

type modelEntry struct {
	ProviderID        string `json:"providerId,omitempty"`
	Name              string `json:"name,omitempty"`
	Model             string `json:"model,omitempty"`
	ContextSize       int    `json:"contextSize,omitempty"`
	ContextSizeSource string `json:"contextSizeSource,omitempty"`
	Provider          string `json:"provider,omitempty"`
	BaseURL           string `json:"baseUrl,omitempty"`
	APIKey            string `json:"apiKey,omitempty"`
}

func modelFromDomain(item domain.LLMConfig) modelEntry {
	m := modelEntry{
		ProviderID: item.ProviderID, Name: item.Name, Model: item.Model,
		ContextSize: item.ContextSize, ContextSizeSource: item.ContextSizeSource,
	}
	if item.ProviderID == "" {
		m.Provider, m.BaseURL, m.APIKey = item.Provider, item.BaseURL, item.APIKey
	}
	return m
}

func (m modelEntry) value(id string, providers map[string]providerEntry) domain.LLMConfig {
	model := fallback(m.Model, id)
	size := m.ContextSize
	if size <= 0 {
		size = constants.DefaultContextSize
	}
	item := domain.LLMConfig{
		ID: id, ProviderID: m.ProviderID, Model: model, Name: fallback(m.Name, model),
		ContextSize: size, ContextSizeSource: fallback(m.ContextSizeSource, "manual"),
		Provider: fallback(m.Provider, llm.ProviderOpenAI), BaseURL: m.BaseURL, APIKey: m.APIKey,
	}
	if p, ok := providers[m.ProviderID]; m.ProviderID != "" && ok {
		item.Provider, item.BaseURL, item.APIKey = fallback(p.Protocol, llm.ProviderOpenAI), p.BaseURL, fallback(p.APIKey, llm.NoAPIKey)
		item.ProviderName, item.ProviderIcon = fallback(p.Name, m.ProviderID), p.Icon
		item.ProviderPresetID, item.ProviderRegionID = p.PresetID, p.RegionID
		item.ProviderAuthHeader, item.ProviderHeaders = p.AuthHeader, maps.Clone(p.Headers)
	}
	return item
}

func compareNamed(aName, aID, bName, bID string) int {
	return cmp.Or(cmp.Compare(aName, bName), cmp.Compare(aID, bID))
}

func (s *Store) ListLLMProviders(ctx context.Context) ([]domain.LLMProvider, error) {
	items := []domain.LLMProvider{}
	err := s.read(ctx, func(d *document) error {
		for id, provider := range d.Providers {
			items = append(items, provider.value(id))
		}
		return nil
	})
	slices.SortFunc(items, func(a, b domain.LLMProvider) int { return compareNamed(a.Name, a.ID, b.Name, b.ID) })
	return items, err
}

func (s *Store) GetLLMProvider(ctx context.Context, id string) (*domain.LLMProvider, error) {
	var item *domain.LLMProvider
	err := s.read(ctx, func(d *document) error {
		entry, ok := d.Providers[id]
		if !ok {
			return fmt.Errorf("LLM provider %s: %w", id, apperrors.ErrNotFound)
		}
		value := entry.value(id)
		item = &value
		return nil
	})
	return item, err
}

func (d *document) providerKey(item domain.LLMProvider) string {
	base := slugify(item.PresetID)
	if base == "" {
		base = slugify(item.Name)
	}
	if base == "" {
		base = slugify(item.Protocol)
	}
	if base == "" {
		base = "provider"
	}
	return uniqueKey(d.Providers, base, "presets")
}

func (d *document) modelKey(item domain.LLMConfig) string {
	modelSlug := slugify(item.Model)
	if modelSlug == "" {
		modelSlug = slugify(item.Name)
	}
	if modelSlug == "" {
		modelSlug = "model"
	}
	prefix := item.ProviderID
	if prefix == "" {
		prefix = slugify(item.Provider)
	}
	base := modelSlug
	if prefix != "" {
		base = prefix + ":" + modelSlug
	}
	return uniqueKey(d.Models, base)
}

func (s *Store) CreateLLMProvider(ctx context.Context, item domain.LLMProvider) (*domain.LLMProvider, error) {
	entry := providerFromDomain(item)
	var id string
	err := s.write(ctx, func(d *document) error {
		id = d.providerKey(item)
		d.Providers[id] = entry
		return nil
	})
	if err != nil {
		return nil, err
	}
	value := entry.value(id)
	return &value, nil
}

func (s *Store) UpdateLLMProvider(ctx context.Context, id string, update func(domain.LLMProvider) (domain.LLMProvider, error)) error {
	return s.write(ctx, func(d *document) error {
		entry, ok := d.Providers[id]
		if !ok {
			return fmt.Errorf("LLM provider %s: %w", id, apperrors.ErrNotFound)
		}
		value, err := update(entry.value(id))
		if err != nil {
			return err
		}
		d.Providers[id] = providerFromDomain(value)
		return nil
	})
}

func (s *Store) DeleteLLMProvider(ctx context.Context, id string) error {
	return s.write(ctx, func(d *document) error {
		for modelID, model := range d.Models {
			if model.ProviderID == id {
				if err := d.deleteModel(modelID); err != nil {
					return err
				}
			}
		}
		delete(d.Providers, id)
		return nil
	})
}

func (s *Store) ListLLMConfigs(ctx context.Context) ([]domain.LLMConfig, error) {
	items := []domain.LLMConfig{}
	err := s.read(ctx, func(d *document) error {
		for id, model := range d.Models {
			items = append(items, model.value(id, d.Providers))
		}
		return nil
	})
	slices.SortFunc(items, func(a, b domain.LLMConfig) int { return compareNamed(a.Name, a.ID, b.Name, b.ID) })
	return items, err
}

func (s *Store) GetLLMConfigByID(ctx context.Context, id string) (*domain.LLMConfig, error) {
	var item *domain.LLMConfig
	err := s.read(ctx, func(d *document) error {
		model, ok := d.Models[id]
		if !ok {
			return fmt.Errorf("llm config %s: %w", id, apperrors.ErrNotFound)
		}
		if _, ok := d.Providers[model.ProviderID]; model.ProviderID != "" && !ok {
			return fmt.Errorf("LLM provider %s: %w", model.ProviderID, apperrors.ErrNotFound)
		}
		value := model.value(id, d.Providers)
		item = &value
		return nil
	})
	return item, err
}

func (s *Store) CreateLLMConfig(ctx context.Context, item domain.LLMConfig) (*domain.LLMConfig, error) {
	entry := modelFromDomain(item)
	var value domain.LLMConfig
	err := s.write(ctx, func(d *document) error {
		id := d.modelKey(item)
		d.Models[id] = entry
		value = entry.value(id, d.Providers)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func (s *Store) UpdateLLMConfig(ctx context.Context, id string, item domain.LLMConfig) error {
	return s.write(ctx, func(d *document) error {
		if _, ok := d.Models[id]; ok {
			d.Models[id] = modelFromDomain(item)
		}
		return nil
	})
}

func (s *Store) DeleteLLMConfig(ctx context.Context, id string) error {
	return s.write(ctx, func(d *document) error { return d.deleteModel(id) })
}

func (d *document) deleteModel(id string) error {
	for _, key := range []string{constants.SettingMessagePlatformDefaultModel, constants.SettingScheduledTaskDefaultModel} {
		value, err := d.getSetting(key)
		if err != nil {
			return err
		}
		if value == id {
			if err := d.setSetting(key, ""); err != nil {
				return err
			}
		}
	}
	if d.DefaultModel == id {
		d.DefaultModel = ""
	}
	delete(d.Models, id)
	return nil
}

// AddNamedProvider keeps the CLI's stable ID separate from the display name.
func (s *Store) AddNamedProvider(ctx context.Context, id string, item domain.LLMProvider) error {
	return s.write(ctx, func(d *document) error {
		if id == "" || id == "presets" || sanitizeKey(id) != id {
			return fmt.Errorf("%w: invalid provider ID", apperrors.ErrInvalidInput)
		}
		if _, ok := d.Providers[id]; ok {
			return fmt.Errorf("%w: provider %q already exists", apperrors.ErrInvalidInput, id)
		}
		d.Providers[id] = providerFromDomain(item)
		return nil
	})
}

// ImportModels merges discovery results once, preserving existing user edits.
func (s *Store) ImportModels(ctx context.Context, providerID string, models []domain.LLMConfig) error {
	return s.write(ctx, func(d *document) error {
		if _, ok := d.Providers[providerID]; !ok {
			return apperrors.ErrNotFound
		}
		seen := map[string]bool{}
		for id, m := range d.Models {
			if m.ProviderID == providerID {
				seen[fallback(m.Model, id)] = true
			}
		}
		for _, m := range models {
			if seen[m.Model] || m.Model == "" {
				continue
			}
			m.ProviderID = providerID
			d.Models[d.modelKey(m)] = modelFromDomain(m)
			seen[m.Model] = true
		}
		return nil
	})
}
