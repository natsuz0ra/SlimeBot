package repositories

import (
	"context"
	"errors"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (r *Repository) ListMessagePlatformConfigs(ctx context.Context) ([]domain.MessagePlatformConfig, error) {
	if r.configStore != nil {
		return r.configStore.ListMessagePlatformConfigs(ctx)
	}
	var items []domain.MessagePlatformConfig
	err := r.dbWithContext(ctx).Order("created_at asc").Find(&items).Error
	return items, err
}

func (r *Repository) GetMessagePlatformConfigByID(ctx context.Context, id string) (*domain.MessagePlatformConfig, error) {
	if r.configStore != nil {
		return r.configStore.GetMessagePlatformConfigByID(ctx, id)
	}
	var item domain.MessagePlatformConfig
	if err := r.dbWithContext(ctx).First(&item, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrNotFound
		}
		return nil, err
	}
	return &item, nil
}

func (r *Repository) GetMessagePlatformConfigByPlatform(ctx context.Context, platform string) (*domain.MessagePlatformConfig, error) {
	if r.configStore != nil {
		return r.configStore.GetMessagePlatformConfigByPlatform(ctx, platform)
	}
	var item domain.MessagePlatformConfig
	err := r.dbWithContext(ctx).First(&item, "platform = ?", platform).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &item, nil
}

func (r *Repository) CreateMessagePlatformConfig(ctx context.Context, item domain.MessagePlatformConfig) (*domain.MessagePlatformConfig, error) {
	if r.configStore != nil {
		return r.configStore.CreateMessagePlatformConfig(ctx, item)
	}
	item.ID = uuid.NewString()
	now := time.Now()
	item.CreatedAt, item.UpdatedAt = now, now
	// Pass false explicitly instead of applying the model's database default.
	if err := r.dbWithContext(ctx).Model(&domain.MessagePlatformConfig{}).Create(map[string]any{
		"id": item.ID, "platform": item.Platform, "display_name": item.DisplayName,
		"auth_config_json": item.AuthConfigJSON, "is_enabled": item.IsEnabled,
		"created_at": item.CreatedAt, "updated_at": item.UpdatedAt,
	}).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *Repository) UpdateMessagePlatformConfig(ctx context.Context, id string, item domain.MessagePlatformConfig) error {
	if r.configStore != nil {
		return r.configStore.UpdateMessagePlatformConfig(ctx, id, item)
	}
	result := r.dbWithContext(ctx).Model(&domain.MessagePlatformConfig{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"display_name":     item.DisplayName,
			"auth_config_json": item.AuthConfigJSON,
			"is_enabled":       item.IsEnabled,
			"updated_at":       time.Now(),
		})
	if result.Error == nil && result.RowsAffected == 0 {
		return apperrors.ErrNotFound
	}
	return result.Error
}

func (r *Repository) SetMessagePlatformHomeChannel(ctx context.Context, id, platform, chatID string) error {
	if r.configStore != nil {
		return r.configStore.SetMessagePlatformHomeChannel(ctx, id, platform, chatID)
	}
	result := r.dbWithContext(ctx).Model(&domain.MessagePlatformConfig{}).
		Where("id = ? AND platform = ? AND is_enabled = ?", id, platform, true).
		Update("auth_config_json", gorm.Expr("json_set(auth_config_json, '$.homeChannel', ?)", chatID))
	if result.Error == nil && result.RowsAffected == 0 {
		return apperrors.ErrNotFound
	}
	return result.Error
}

func (r *Repository) DeleteMessagePlatformConfig(ctx context.Context, id string) error {
	if r.configStore != nil {
		return r.configStore.DeleteMessagePlatformConfig(ctx, id)
	}
	return r.dbWithContext(ctx).Where("id = ?", id).Delete(&domain.MessagePlatformConfig{}).Error
}
