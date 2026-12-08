package configstore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
)

type platformEntry struct {
	DisplayName string `json:"displayName,omitempty"`
	Enabled     *bool  `json:"enabled,omitempty"`
	Auth        object `json:"auth"`
}

func platformFromDomain(item domain.MessagePlatformConfig) (platformEntry, error) {
	entry := platformEntry{
		DisplayName: item.DisplayName, Enabled: &item.IsEnabled,
	}
	if item.AuthConfigJSON != "" {
		if err := json.Unmarshal([]byte(item.AuthConfigJSON), &entry.Auth); err != nil {
			return platformEntry{}, fmt.Errorf("parse %s platform auth: %w", item.Platform, err)
		}
	}
	return entry, nil
}

func (p platformEntry) value(platform string) domain.MessagePlatformConfig {
	auth := p.Auth
	initMap(&auth)
	return domain.MessagePlatformConfig{
		ID: platform, Platform: platform, DisplayName: fallback(p.DisplayName, platform),
		IsEnabled: enabled(p.Enabled), AuthConfigJSON: string(jsonValue(auth)),
	}
}

func (s *Store) ListMessagePlatformConfigs(ctx context.Context) ([]domain.MessagePlatformConfig, error) {
	items := make([]domain.MessagePlatformConfig, 0)
	err := s.read(ctx, func(d *document) error {
		for key, entry := range d.MessagePlatforms {
			items = append(items, entry.value(key))
		}
		return nil
	})
	slices.SortFunc(items, func(a, b domain.MessagePlatformConfig) int { return compareNamed(a.Platform, a.ID, b.Platform, b.ID) })
	return items, err
}

func (s *Store) GetMessagePlatformConfigByID(ctx context.Context, id string) (*domain.MessagePlatformConfig, error) {
	var item *domain.MessagePlatformConfig
	err := s.read(ctx, func(d *document) error {
		entry, ok := d.MessagePlatforms[id]
		if !ok {
			return apperrors.ErrNotFound
		}
		value := entry.value(id)
		item = &value
		return nil
	})
	return item, err
}

func (s *Store) GetMessagePlatformConfigByPlatform(ctx context.Context, platform string) (*domain.MessagePlatformConfig, error) {
	var item *domain.MessagePlatformConfig
	err := s.read(ctx, func(d *document) error {
		if entry, ok := d.MessagePlatforms[platform]; ok {
			value := entry.value(platform)
			item = &value
		}
		return nil
	})
	return item, err
}

func (s *Store) CreateMessagePlatformConfig(ctx context.Context, item domain.MessagePlatformConfig) (*domain.MessagePlatformConfig, error) {
	item.ID = item.Platform
	entry, err := platformFromDomain(item)
	if err != nil {
		return nil, err
	}
	err = s.write(ctx, func(d *document) error {
		if _, exists := d.MessagePlatforms[item.Platform]; exists {
			return fmt.Errorf("platform %s already exists", item.Platform)
		}
		d.MessagePlatforms[item.Platform] = entry
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) UpdateMessagePlatformConfig(ctx context.Context, id string, item domain.MessagePlatformConfig) error {
	return s.write(ctx, func(d *document) error {
		if _, ok := d.MessagePlatforms[id]; !ok {
			return apperrors.ErrNotFound
		}
		item.ID, item.Platform = id, id
		next, err := platformFromDomain(item)
		if err == nil {
			d.MessagePlatforms[id] = next
		}
		return err
	})
}

func (s *Store) SetMessagePlatformHomeChannel(ctx context.Context, id, platform, chatID string) error {
	return s.write(ctx, func(d *document) error {
		entry, ok := d.MessagePlatforms[id]
		if !ok || id != platform || !enabled(entry.Enabled) {
			return apperrors.ErrNotFound
		}
		initMap(&entry.Auth)
		entry.Auth["homeChannel"] = jsonValue(chatID)
		d.MessagePlatforms[id] = entry
		return nil
	})
}

func (s *Store) DeleteMessagePlatformConfig(ctx context.Context, id string) error {
	return s.write(ctx, func(d *document) error {
		delete(d.MessagePlatforms, id)
		return nil
	})
}
