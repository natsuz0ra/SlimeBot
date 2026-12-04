package configstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/repositories"
)

func TestMigrationUsesSemanticKeysAndRemapsSQLiteReferences(t *testing.T) {
	root := configTestDir(t)
	path := filepath.Join(root, "config.json")
	db, err := repositories.NewSQLite(filepath.Join(root, "data.db"))
	checkErr(t, err)
	legacy := repositories.New(db)
	defer legacy.Close()
	ctx := t.Context()

	modelID := "06d0c9a2-f2d2-4ae2-842f-e8759f7781ee"
	inlineID := "271d9489-9fe3-44b4-9906-33d4a566e69c"
	providerID := "4fc51a8d-faec-4a1c-9508-6b7400e1cd67"
	acpID := "d3dd6baf-55e0-4d0d-8afb-0eecd433de3b"
	platformID := "c292746f-3f6c-4ece-8784-e29d0a3f4de9"

	records := []any{
		&domain.LLMProvider{ID: providerID, Name: "Provider", Protocol: "openai", BaseURL: "https://example.com/v1",
			APIKey: "test-key", PresetID: "deepseek", Icon: "deepseek", RegionID: "us", AuthHeader: "bearer", HeadersJSON: `{"X-Region":"us"}`},
		&domain.LLMConfig{ID: modelID, ProviderID: providerID, Name: "deepseek-chat", Model: "deepseek-chat", ContextSize: 4096, ContextSizeSource: "detected"},
		&domain.LLMConfig{ID: inlineID, Name: "Inline", Model: "claude-sonnet", Provider: "anthropic", BaseURL: "https://example.net", APIKey: "inline-key"},
		&domain.MCPConfig{ID: "mcp-uuid-1", Name: "Docs", Config: `{"url":"https://example.com/mcp","headers":{"X-Region":"us"}}`},
		&domain.MCPConfig{ID: "mcp-uuid-2", Name: "Docs", Config: `{"command":"test","args":["one"],"env":{"MODE":"test"}}`},
		&domain.MCPConfig{ID: "mcp-uuid-3", Config: `{"command":"test"}`},
		&domain.ACPConfig{ID: acpID, Name: "Claude Code", Command: "claude", ArgsJSON: `["test"]`,
			EnvJSON: `{"MODE":"test"}`, DefaultCwd: root, TimeoutSec: 42, IsEnabled: true},
		&domain.MessagePlatformConfig{ID: platformID, Platform: "telegram", DisplayName: "Telegram",
			AuthConfigJSON: `{"token":"test-token","nested":{"value":true}}`},
	}
	for _, record := range records {
		checkErr(t, db.Create(record).Error)
	}
	checkErr(t, db.Model(&domain.MCPConfig{}).Where("id = ?", "mcp-uuid-2").Update("is_enabled", false).Error)
	checkErr(t, db.Model(&domain.MessagePlatformConfig{}).Where("id = ?", platformID).Update("is_enabled", false).Error)

	// Seed SQLite runtime tables referencing legacy UUIDs.
	checkErr(t, db.Create(&domain.Session{
		ID: "session-1", Kind: domain.SessionKindChat, Name: "Chat", ModelConfigID: &modelID, ACPAgentID: &acpID,
	}).Error)
	checkErr(t, db.Create(&domain.ScheduledTask{
		ID: "task-1", Name: "Daily", Prompt: "ping", ScheduleKind: "interval", IntervalMinutes: 60,
		ModelConfigID: modelID, Status: "scheduled",
	}).Error)
	checkErr(t, db.Create(&domain.PlatformSession{
		SessionID: "ps-1", Conversation: "telegram:1", Active: true, Platform: "telegram",
		ConfigID: platformID, ModelID: modelID,
	}).Error)
	checkErr(t, db.Create(&domain.UsageRecord{
		ID: "usage-1", RootSessionID: "session-1", SessionID: "session-1", RequestID: "req-1",
		ModelConfigID: modelID, Provider: "openai", Model: "deepseek-chat",
	}).Error)

	for key, value := range map[string]string{
		constants.SettingDefaultModel:                modelID,
		constants.SettingMessagePlatformDefaultModel: inlineID,
		constants.SettingAuthUsername:                "sqlite-user",
		constants.SettingAuthPasswordHash:            "sqlite-password-hash",
		constants.SettingAuthForcePasswordChange:     "true",
		"auth.additional":                            "sqlite-data",
		"privacy_config":                             `{"enabled":true,"bypassProviderIds":["` + providerID + `"]}`,
		"custom":                                     "value",
	} {
		checkErr(t, legacy.SetSetting(ctx, key, value))
	}

	store, err := Open(path, db)
	checkErr(t, err)

	model, err := store.GetLLMConfigByID(ctx, "deepseek:deepseek-chat")
	checkErr(t, err)
	checkEqual(t, "deepseek", model.ProviderID)
	checkEqual(t, "test-key", model.APIKey)
	checkEqual(t, "detected", model.ContextSizeSource)
	checkEqual(t, 4096, model.ContextSize)
	checkEqual(t, "us", model.ProviderHeaders["X-Region"])

	inline, err := store.GetLLMConfigByID(ctx, "anthropic:claude-sonnet")
	checkErr(t, err)
	checkEqual(t, "inline-key", inline.APIKey)
	checkEqual(t, "anthropic", inline.Provider)

	agent, err := store.GetACPConfig(ctx, "claude-code")
	checkErr(t, err)
	checkEqual(t, 42, agent.TimeoutSec)
	checkEqual(t, root, agent.DefaultCwd)
	checkJSON(t, `{"MODE":"test"}`, agent.EnvJSON)

	platform, err := store.GetMessagePlatformConfigByID(ctx, "telegram")
	checkErr(t, err)
	checkEqual(t, false, platform.IsEnabled)
	checkEqual(t, "telegram", platform.Platform)
	checkJSON(t, `{"token":"test-token","nested":{"value":true}}`, platform.AuthConfigJSON)

	items, err := store.ListMCPConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 3, len(items))
	checkEqual(t, "Docs", items[0].ID)
	checkEqual(t, "Docs-2", items[1].ID)
	checkEqual(t, false, items[1].IsEnabled)
	checkEqual(t, "mcp", items[2].ID)

	rawJSON, err := os.ReadFile(path)
	checkErr(t, err)
	text := string(rawJSON)
	for _, forbidden := range []string{`"createdAt"`, `"updatedAt"`, modelID, inlineID, providerID, acpID, platformID, "mcp-uuid-"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("unexpected %q in config.json:\n%s", forbidden, rawJSON)
		}
	}

	config := readConfig(t, path)
	checkEqual(t, "deepseek:deepseek-chat", config.DefaultModel)
	if _, exists := config.MCPServers["Docs"]["id"]; exists {
		t.Fatalf("unexpected field %s", "id")
	}
	if _, exists := config.MCPServers["Docs-2"]["id"]; exists {
		t.Fatalf("unexpected field %s", "id")
	}
	if _, exists := config.MCPServers["Docs"]["url"]; !exists {
		t.Fatalf("missing field %s", "url")
	}
	if _, exists := config.MCPServers["Docs-2"]["env"]; !exists {
		t.Fatalf("missing field %s", "env")
	}
	if _, exists := config.MessagePlatforms["telegram"].Auth["nested"]; !exists {
		t.Fatalf("missing field %s", "nested")
	}
	for _, key := range []string{"auth.additional", constants.SettingAuthUsername, constants.SettingAuthPasswordHash, constants.SettingAuthForcePasswordChange} {
		value, err := store.GetSetting(ctx, key)
		checkErr(t, err)
		checkEqual(t, 0, len(value))
	}
	value, err := store.GetSetting(ctx, "privacy.config")
	checkErr(t, err)
	checkJSON(t, `{"enabled":true,"bypassProviderIds":["deepseek"]}`, value)
	value, err = store.GetSetting(ctx, constants.SettingMessagePlatformDefaultModel)
	checkErr(t, err)
	checkEqual(t, "anthropic:claude-sonnet", value)

	// Verify SQLite runtime references were remapped to semantic keys.
	var session domain.Session
	checkErr(t, db.First(&session, "id = ?", "session-1").Error)
	checkEqual(t, "deepseek:deepseek-chat", *session.ModelConfigID)
	checkEqual(t, "claude-code", *session.ACPAgentID)

	var task domain.ScheduledTask
	checkErr(t, db.First(&task, "id = ?", "task-1").Error)
	checkEqual(t, "deepseek:deepseek-chat", task.ModelConfigID)

	var ps domain.PlatformSession
	checkErr(t, db.First(&ps, "session_id = ?", "ps-1").Error)
	checkEqual(t, "deepseek:deepseek-chat", ps.ModelID)
	checkEqual(t, "telegram", ps.ConfigID)

	var usage domain.UsageRecord
	checkErr(t, db.First(&usage, "id = ?", "usage-1").Error)
	checkEqual(t, "deepseek:deepseek-chat", usage.ModelConfigID)

	// Reopening uses config.json as single source of truth and keeps SQLite backup tables intact.
	checkErr(t, legacy.SetSetting(ctx, constants.SettingDefaultModel, "legacy-change"))
	reopened, err := Open(path, db)
	checkErr(t, err)
	value, err = reopened.GetSetting(ctx, constants.SettingDefaultModel)
	checkErr(t, err)
	checkEqual(t, "deepseek:deepseek-chat", value)
	value, err = legacy.GetSetting(ctx, constants.SettingAuthPasswordHash)
	checkErr(t, err)
	checkEqual(t, "sqlite-password-hash", value)
	for _, record := range records {
		var count int64
		checkErr(t, db.Model(record).Count(&count).Error)
		if count <= 0 {
			t.Fatalf("expected a positive value, got %d", count)
		}
	}
}
