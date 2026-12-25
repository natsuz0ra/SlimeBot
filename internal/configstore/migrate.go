package configstore

import (
	"encoding/json"
	"fmt"
	"strings"

	"slimebot/internal/constants"
	"slimebot/internal/domain"

	"gorm.io/gorm"
)

type migrationRemaps struct {
	providers map[string]string
	models    map[string]string
	acps      map[string]string
	platforms map[string]string
}

func migrate(d *document, db *gorm.DB) (migrationRemaps, error) {
	remaps := migrationRemaps{
		providers: map[string]string{},
		models:    map[string]string{},
		acps:      map[string]string{},
		platforms: map[string]string{},
	}
	if db == nil {
		return remaps, nil
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := migrateRows(tx.Order("created_at asc, id asc"), func(item domain.LLMProvider) error {
			if item.HeadersJSON != "" {
				if err := json.Unmarshal([]byte(item.HeadersJSON), &item.Headers); err != nil {
					return fmt.Errorf("parse LLM provider %s headers: %w", item.ID, err)
				}
			}
			key := d.providerKey(item)
			remaps.providers[item.ID] = key
			d.Providers[key] = providerFromDomain(item)
			return nil
		}); err != nil {
			return err
		}
		if err := migrateRows(tx.Order("created_at asc, id asc"), func(item domain.LLMConfig) error {
			oldID := item.ID
			if mapped, ok := remaps.providers[item.ProviderID]; ok {
				item.ProviderID = mapped
			}
			model := modelFromDomain(item)
			if _, ok := d.Providers[item.ProviderID]; !ok {
				model.Provider, model.BaseURL, model.APIKey = item.Provider, item.BaseURL, item.APIKey
			}
			key := d.modelKey(item)
			remaps.models[oldID] = key
			d.Models[key] = model
			return nil
		}); err != nil {
			return err
		}
		if err := migrateRows(tx.Order("created_at asc, id asc"), func(item domain.MCPConfig) error {
			key := d.mcpKey(strings.TrimSpace(item.Name))
			entry, err := mcpFromDomain(key, item)
			if err == nil {
				d.MCPServers[key] = entry
			}
			return err
		}); err != nil {
			return err
		}
		if err := migrateRows(tx.Order("created_at asc, id asc"), func(item domain.ACPConfig) error {
			key := d.acpKey(item.Name, item.Command)
			remaps.acps[item.ID] = key
			entry, err := acpFromDomain(item)
			if err == nil {
				d.ACPAgents[key] = entry
			}
			return err
		}); err != nil {
			return err
		}
		if err := migrateRows(tx.Order("created_at asc, id asc"), func(item domain.MessagePlatformConfig) error {
			remaps.platforms[item.ID] = item.Platform
			entry, err := platformFromDomain(item)
			if err == nil {
				d.MessagePlatforms[item.Platform] = entry
			}
			return err
		}); err != nil {
			return err
		}
		return migrateRows(tx.Order("key asc"), func(item domain.AppSetting) error {
			if strings.HasPrefix(item.Key, "auth.") {
				return nil
			}
			value := item.Value
			if item.Key == constants.SettingDefaultModel || item.Key == constants.SettingMessagePlatformDefaultModel || item.Key == constants.SettingScheduledTaskDefaultModel {
				if mapped, ok := remaps.models[value]; ok {
					value = mapped
				}
			} else if settingKey(item.Key) == "privacy.config" {
				value = remapPrivacyBypassProviders(value, remaps.providers)
			}
			return d.setSetting(item.Key, value)
		})
	})
	return remaps, err
}

func remapPrivacyBypassProviders(raw string, providers map[string]string) string {
	if len(providers) == 0 || strings.TrimSpace(raw) == "" {
		return raw
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return raw
	}
	ids, ok := payload["bypassProviderIds"].([]any)
	if !ok || len(ids) == 0 {
		return raw
	}
	changed := false
	for i, item := range ids {
		if id, ok := item.(string); ok {
			if mapped, exists := providers[id]; exists && mapped != id {
				ids[i] = mapped
				changed = true
			}
		}
	}
	if !changed {
		return raw
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return raw
	}
	return string(encoded)
}

func (m migrationRemaps) applySQLite(db *gorm.DB) error {
	if db == nil || (len(m.models) == 0 && len(m.acps) == 0 && len(m.platforms) == 0) {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for oldID, newID := range m.models {
			if oldID == newID {
				continue
			}
			for _, target := range []struct {
				model  any
				column string
			}{
				{&domain.Session{}, "model_config_id"},
				{&domain.ScheduledTask{}, "model_config_id"},
				{&domain.PlatformSession{}, "model_id"},
				{&domain.SessionContextSummary{}, "model_config_id"},
				{&domain.ContextHead{}, "last_config_id"},
				{&domain.TeamMemberRun{}, "model_config_id"},
				{&domain.UsageRecord{}, "model_config_id"},
			} {
				if err := tx.Model(target.model).Where(target.column+" = ?", oldID).Update(target.column, newID).Error; err != nil {
					return err
				}
			}
		}
		for oldID, newID := range m.acps {
			if oldID == newID {
				continue
			}
			if err := tx.Model(&domain.Session{}).Where("acp_agent_id = ?", oldID).Update("acp_agent_id", newID).Error; err != nil {
				return err
			}
		}
		for oldID, newID := range m.platforms {
			if oldID == newID {
				continue
			}
			if err := tx.Model(&domain.PlatformSession{}).Where("config_id = ?", oldID).Update("config_id", newID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func migrateRows[T any](db *gorm.DB, copyRow func(T) error) error {
	var rows []T
	if err := db.Find(&rows).Error; err != nil {
		return err
	}
	for _, item := range rows {
		if err := copyRow(item); err != nil {
			return err
		}
	}
	return nil
}
