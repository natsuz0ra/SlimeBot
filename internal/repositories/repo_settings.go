package repositories

import (
	"context"
	"errors"
	"slimebot/internal/domain"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

func (r *Repository) GetSetting(ctx context.Context, key string) (string, error) {
	if r.configStore != nil && !strings.HasPrefix(key, "auth.") {
		return r.configStore.GetSetting(ctx, key)
	}
	var item domain.AppSetting
	err := r.dbWithContext(ctx).First(&item, "key = ?", key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return item.Value, err
}

func (r *Repository) SetSetting(ctx context.Context, key, value string) error {
	if r.configStore != nil && !strings.HasPrefix(key, "auth.") {
		return r.configStore.SetSetting(ctx, key, value)
	}
	setting := domain.AppSetting{Key: key, Value: value}
	return r.dbWithContext(ctx).
		Where(domain.AppSetting{Key: key}).
		Assign(domain.AppSetting{Value: value, UpdatedAt: time.Now()}).
		FirstOrCreate(&setting).Error
}

func (r *Repository) GetSettingBool(ctx context.Context, key string, fallback bool) (bool, error) {
	if r.configStore != nil && !strings.HasPrefix(key, "auth.") {
		return r.configStore.GetSettingBool(ctx, key, fallback)
	}
	raw, err := r.GetSetting(ctx, key)
	if err != nil {
		return fallback, err
	}
	if raw == "" {
		return fallback, nil
	}
	parsed, parseErr := strconv.ParseBool(raw)
	if parseErr != nil {
		return fallback, nil
	}
	return parsed, nil
}
