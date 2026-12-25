package repositories

import (
	"context"
	"errors"
	"fmt"
	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (r *Repository) ListLLMConfigs(ctx context.Context) ([]domain.LLMConfig, error) {
	if r.configStore != nil {
		return r.configStore.ListLLMConfigs(ctx)
	}
	items := make([]domain.LLMConfig, 0)
	err := r.dbWithContext(ctx).Order("name asc").Order("created_at asc").Find(&items).Error
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}
	var providers []domain.LLMProvider
	if err := r.dbWithContext(ctx).Select("id", "name", "icon", "preset_id", "region_id", "auth_header", "headers_json").Find(&providers).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]domain.LLMProvider, len(providers))
	for _, provider := range providers {
		if err := hydrateLLMProvider(&provider); err != nil {
			return nil, err
		}
		byID[provider.ID] = provider
	}
	for i := range items {
		setLLMProviderMetadata(&items[i], byID[items[i].ProviderID])
	}

	normalizeLLMConfigs(items)
	return items, nil
}

func (r *Repository) GetLLMConfigByID(ctx context.Context, id string) (*domain.LLMConfig, error) {
	if r.configStore != nil {
		return r.configStore.GetLLMConfigByID(ctx, id)
	}
	var item domain.LLMConfig
	err := r.dbWithContext(ctx).First(&item, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("llm config %s: %w", id, apperrors.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	if item.ProviderID != "" {
		provider, err := r.GetLLMProvider(ctx, item.ProviderID)
		if err != nil {
			return nil, err
		}
		setLLMProviderMetadata(&item, *provider)
		item.Provider, item.BaseURL, item.APIKey = provider.Protocol, provider.BaseURL, providerRuntimeKey(*provider)
	}
	normalizeLLMConfig(&item)
	return &item, nil
}

func (r *Repository) CreateLLMConfig(ctx context.Context, item domain.LLMConfig) (*domain.LLMConfig, error) {
	if r.configStore != nil {
		return r.configStore.CreateLLMConfig(ctx, item)
	}
	item.ID = uuid.NewString()
	if err := r.dbWithContext(ctx).Create(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *Repository) UpdateLLMConfig(ctx context.Context, id string, item domain.LLMConfig) error {
	if r.configStore != nil {
		return r.configStore.UpdateLLMConfig(ctx, id, item)
	}
	return r.dbWithContext(ctx).Model(&domain.LLMConfig{}).Where("id = ?", id).Updates(domain.LLMConfig{
		Name:              item.Name,
		ProviderID:        item.ProviderID,
		Provider:          item.Provider,
		BaseURL:           item.BaseURL,
		APIKey:            item.APIKey,
		Model:             item.Model,
		ContextSize:       item.ContextSize,
		ContextSizeSource: item.ContextSizeSource,
	}).Error
}

func (r *Repository) DeleteLLMConfig(ctx context.Context, id string) error {
	if r.configStore != nil {
		return r.configStore.DeleteLLMConfig(ctx, id)
	}
	return r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&domain.AppSetting{}).Where("key IN ? AND value = ?", []string{constants.SettingMessagePlatformDefaultModel, constants.SettingScheduledTaskDefaultModel}, id).Update("value", "").Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&domain.LLMConfig{}).Error
	})
}

func normalizeLLMConfigs(items []domain.LLMConfig) {
	for idx := range items {
		normalizeLLMConfig(&items[idx])
	}
}

func normalizeLLMConfig(item *domain.LLMConfig) {
	if item.ContextSize <= 0 {
		item.ContextSize = constants.DefaultContextSize
	}
	if item.ContextSizeSource == "" {
		item.ContextSizeSource = "manual"
	}
}

func setLLMProviderMetadata(item *domain.LLMConfig, provider domain.LLMProvider) {
	item.ProviderName = provider.Name
	item.ProviderIcon = provider.Icon
	item.ProviderPresetID = provider.PresetID
	item.ProviderRegionID = provider.RegionID
	item.ProviderAuthHeader = provider.AuthHeader
	item.ProviderHeaders = provider.Headers
}
