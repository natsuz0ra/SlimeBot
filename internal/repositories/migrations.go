package repositories

import (
	"fmt"
	"net/url"
	"strings"

	"slimebot/internal/services/llm"
	"time"

	"slimebot/internal/domain"

	"gorm.io/gorm"
)

// SchemaMigration records one applied, forward-only data migration.
type SchemaMigration struct {
	Version   int       `gorm:"primaryKey"`
	Name      string    `gorm:"size:128;not null"`
	AppliedAt time.Time `gorm:"not null"`
}

// AllModels is the single schema manifest shared by production and tests.
func AllModels() []any {
	return []any{
		&domain.Session{},
		&domain.Message{},
		&domain.ToolCallRecord{},
		&domain.ThinkingRecord{},
		&domain.TeamRun{},
		&domain.TeamMemberRun{},
		&domain.AgentDescriptor{}, &domain.AgentTurn{}, &domain.AgentInbox{}, &domain.AgentRootRequest{},
		&domain.AgentEvent{}, &domain.AgentTask{}, &domain.AgentArtifact{},
		&domain.AgentApproval{},
		&domain.AppSetting{},
		&domain.LLMProvider{},
		&domain.LLMConfig{},
		&domain.SessionContextSummary{},
		&domain.ContextEntry{},
		&domain.ContextHead{},
		&domain.ContextCheckpoint{},
		&domain.ContextCalibration{},
		&domain.MCPConfig{},
		&domain.ACPConfig{},
		&domain.MessagePlatformConfig{},
		&domain.PlatformSession{},
		&domain.ScheduledTask{},
		&domain.ScheduledTaskRun{},
		&domain.BackgroundTask{},
		&domain.UsageRecord{},
	}
}

type schemaMigrationStep struct {
	version int
	name    string
	apply   func(*gorm.DB) error
}

var schemaMigrationSteps = []schemaMigrationStep{
	{version: 1, name: "interrupt_pending_checkpoints", apply: recoverPendingContextCheckpoints},
	// NewSQLite also invokes checkpoint recovery on every startup. Version 1
	// upgrades legacy databases; it is not a substitute for crash recovery.
	{version: 2, name: "migrate_scheduled_run_contexts", apply: migrateScheduledRunContexts},
	{version: 3, name: "migrate_legacy_llm_providers", apply: migrateLegacyLLMProviders},
	{version: 4, name: "backfill_llm_provider_presets_and_icons", apply: backfillLLMProviderPresetsAndIcons},
}

// RunMigrations synchronizes the current schema and applies each unrecorded
// data migration in version order. Applied migrations are never run backwards.
func RunMigrations(db *gorm.DB) error {
	models := append(AllModels(), &SchemaMigration{})
	if err := db.AutoMigrate(models...); err != nil {
		return fmt.Errorf("auto migration failed: %w", err)
	}
	applied := make(map[int]struct{})
	var records []SchemaMigration
	if err := db.Find(&records).Error; err != nil {
		return fmt.Errorf("load schema migrations: %w", err)
	}
	for _, record := range records {
		applied[record.Version] = struct{}{}
	}
	for _, step := range schemaMigrationSteps {
		if _, ok := applied[step.version]; ok {
			continue
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := step.apply(tx); err != nil {
				return err
			}
			return tx.Create(&SchemaMigration{Version: step.version, Name: step.name, AppliedAt: time.Now().UTC()}).Error
		}); err != nil {
			return fmt.Errorf("schema migration %d (%s) failed: %w", step.version, step.name, err)
		}
	}
	return nil
}

func recoverPendingContextCheckpoints(db *gorm.DB) error {
	return db.Model(&domain.ContextCheckpoint{}).Where("status = ?", "pending").Update("status", "interrupted").Error
}

func backfillLLMProviderPresetsAndIcons(db *gorm.DB) error {
	var providers []domain.LLMProvider
	if err := db.Where("preset_id = '' AND icon = ''").Find(&providers).Error; err != nil {
		return err
	}
	for _, provider := range providers {
		preset, icon := legacyProviderBrand(provider.BaseURL, provider.Protocol)
		if icon != "" {
			if err := db.Model(&provider).UpdateColumns(map[string]any{"preset_id": preset, "icon": icon}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func legacyProviderBrand(baseURL, protocol string) (preset, icon string) {
	if endpoint, err := url.Parse(baseURL); err == nil {
		host := strings.ToLower(endpoint.Hostname())
		switch {
		case host == "api.openai.com":
			return "openai", "openai"
		case host == "api.anthropic.com":
			return "anthropic", "claude-color"
		case host == "api.deepseek.com":
			return "deepseek", "deepseek-color"
		case host == "generativelanguage.googleapis.com":
			return "google", "gemini-color"
		case host == "aiplatform.googleapis.com":
			return "google-vertex", "vertexai-color"
		case host == "openrouter.ai":
			return "openrouter", "openrouter"
		case host == "dashscope.aliyuncs.com":
			return "qwen-cn", "qwen-color"
		case strings.HasPrefix(host, "dashscope") && strings.HasSuffix(host, ".aliyuncs.com"):
			return "qwen", "qwen-color"
		case host == "open.bigmodel.cn":
			return "zhipu", "zhipu-color"
		case host == "api.moonshot.cn":
			return "moonshot-cn", "kimi"
		case host == "api.moonshot.ai":
			return "moonshot", "kimi"
		case strings.HasPrefix(host, "ark.") && strings.HasSuffix(host, ".volces.com"):
			return "volcengine", "volcengine-color"
		case llm.IsAzureHost(host):
			return "azure", "azure-color"
		case (host == "localhost" || host == "127.0.0.1" || host == "::1") && endpoint.Port() == "11434":
			return "ollama", "ollama"
		}
	}
	switch protocol {
	case "anthropic":
		return "", "claude-color"
	case "deepseek":
		return "", "deepseek-color"
	case "gemini":
		return "", "gemini-color"
	}
	return "", ""
}
