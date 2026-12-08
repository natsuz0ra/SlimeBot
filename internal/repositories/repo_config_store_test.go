package repositories

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/configstore"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

func TestRepositoryConfigStoreDelegation(t *testing.T) {
	db := NewSQLiteDBTest(t, "config_store")
	legacy := New(db)
	defer legacy.Close()
	path := testConfigPath(t)
	store, err := configstore.Open(path, db)
	checkErr(t, err)
	repo := NewWithConfigStore(db, store)
	ctx := t.Context()

	checkErr(t, repo.SetSetting(ctx, constants.SettingMemoryEnabled, "false"))
	on, err := repo.GetSettingBool(ctx, constants.SettingMemoryEnabled, true)
	checkErr(t, err)
	checkEqual(t, false, on)
	raw, err := legacy.GetSetting(ctx, constants.SettingMemoryEnabled)
	checkErr(t, err)
	checkEqual(t, 0, len(raw))
	checkErr(t, repo.SetSetting(ctx, constants.SettingAuthUsername, "sqlite-user"))
	checkErr(t, repo.SetSetting(ctx, constants.SettingAuthPasswordHash, "sqlite-hash"))
	checkErr(t, repo.SetSetting(ctx, constants.SettingAuthForcePasswordChange, "true"))
	raw, err = legacy.GetSetting(ctx, constants.SettingAuthUsername)
	checkErr(t, err)
	checkEqual(t, "sqlite-user", raw)
	on, err = repo.GetSettingBool(ctx, constants.SettingAuthForcePasswordChange, false)
	checkErr(t, err)
	checkEqual(t, true, on)
	raw, err = store.GetSetting(ctx, constants.SettingAuthPasswordHash)
	checkErr(t, err)
	checkEqual(t, 0, len(raw))

	provider, err := repo.CreateLLMProvider(ctx, domain.LLMProvider{Name: "Test", BaseURL: "https://example.com/v1"})
	checkErr(t, err)
	model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{ProviderID: provider.ID, Model: "example"})
	checkErr(t, err)
	models, err := repo.ListLLMConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 1, len(models))
	checkEqual(t, model.ID, models[0].ID)
	_, err = legacy.GetLLMProvider(ctx, provider.ID)
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}
	_, err = legacy.GetLLMConfigByID(ctx, model.ID)
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}

	mcp, err := repo.CreateMCPConfig(ctx, domain.MCPConfig{Name: "Tool", Config: `{"command":"test"}`, IsEnabled: false})
	checkErr(t, err)
	servers, err := repo.ListEnabledMCPConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 0, len(servers))
	checkErr(t, repo.UpdateMCPConfig(ctx, mcp.ID, domain.MCPConfig{
		Name: "Renamed Tool", Config: `{"url":"https://example.com/mcp"}`, IsEnabled: true,
	}))
	servers, err = repo.ListEnabledMCPConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 1, len(servers))
	checkEqual(t, mcp.ID, servers[0].ID)
	checkEqual(t, "Renamed Tool", servers[0].Name)
	checkEqual(t, `{"transport":"streamable_http","url":"https://example.com/mcp"}`, servers[0].Config)
	legacyMCP, err := legacy.ListMCPConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 0, len(legacyMCP))
	checkErr(t, repo.DeleteMCPConfig(ctx, mcp.ID))
	servers, err = repo.ListMCPConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 0, len(servers))

	platform, err := repo.CreateMessagePlatformConfig(ctx, domain.MessagePlatformConfig{
		Platform: "telegram", DisplayName: "Telegram", AuthConfigJSON: `{"token":"fixture"}`,
	})
	checkErr(t, err)
	checkErr(t, repo.UpdateMessagePlatformConfig(ctx, platform.ID, domain.MessagePlatformConfig{
		DisplayName: "Updated", AuthConfigJSON: `{"token":"updated"}`, IsEnabled: true,
	}))
	gotPlatform, err := repo.GetMessagePlatformConfigByPlatform(ctx, "telegram")
	checkErr(t, err)
	checkEqual(t, platform.ID, gotPlatform.ID)
	checkEqual(t, "Updated", gotPlatform.DisplayName)
	checkEqual(t, true, gotPlatform.IsEnabled)
	checkEqual(t, `{"token":"updated"}`, gotPlatform.AuthConfigJSON)
	checkErr(t, repo.SetMessagePlatformHomeChannel(ctx, platform.ID, "telegram", "-123"))
	gotPlatform, err = repo.GetMessagePlatformConfigByID(ctx, platform.ID)
	checkErr(t, err)
	checkEqual(t, `{"homeChannel":"-123","token":"updated"}`, gotPlatform.AuthConfigJSON)
	checkEqual(t, "Updated", gotPlatform.DisplayName)
	checkErr(t, repo.SetMessagePlatformHomeChannel(ctx, platform.ID, "telegram", ""))
	gotPlatform, err = repo.GetMessagePlatformConfigByID(ctx, platform.ID)
	checkErr(t, err)
	checkEqual(t, `{"homeChannel":"","token":"updated"}`, gotPlatform.AuthConfigJSON)
	legacyPlatform, err := legacy.GetMessagePlatformConfigByPlatform(ctx, "telegram")
	checkErr(t, err)
	if legacyPlatform != nil {
		t.Fatalf("expected nil, got %+v", legacyPlatform)
	}
	checkErr(t, repo.DeleteMessagePlatformConfig(ctx, platform.ID))
	_, err = repo.GetMessagePlatformConfigByID(ctx, platform.ID)
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}
}

func TestRepositoryUsesJSONACPForSessionBinding(t *testing.T) {
	db := NewSQLiteDBTest(t, "config_store_acp")
	legacy := New(db)
	defer legacy.Close()
	ctx := t.Context()
	path := testConfigPath(t)
	checkErr(t, os.WriteFile(path, []byte(`{"acpAgents":{"external":{"command":"agent"}}}`), 0o600))
	store, err := configstore.Open(path, db)
	checkErr(t, err)
	repo := NewWithConfigStore(db, store)
	session, err := repo.CreateSession(ctx, "chat", t.TempDir())
	checkErr(t, err)
	stale := &domain.ACPConfig{ID: "legacy-only", Name: "Legacy", Command: "agent", IsEnabled: true}
	checkErr(t, legacy.CreateACPConfig(ctx, stale))
	if err := repo.SetSessionACP(ctx, session.ID, &stale.ID, ""); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}

	agent := &domain.ACPConfig{ID: "from-ui", Name: "UI", Command: "agent", IsEnabled: false}
	checkErr(t, repo.CreateACPConfig(ctx, agent))
	if err := repo.SetSessionACP(ctx, session.ID, &agent.ID, ""); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}
	agent.IsEnabled = true
	checkErr(t, repo.UpdateACPConfig(ctx, agent))
	checkErr(t, repo.SetSessionACP(ctx, session.ID, &agent.ID, "remote-ui"))

	external := "external"
	checkErr(t, repo.SetSessionACP(ctx, session.ID, &external, "remote-external"))
	_, err = legacy.GetACPConfig(ctx, external)
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}
	bound, err := legacy.GetSessionByID(ctx, session.ID)
	checkErr(t, err)
	if bound.ACPAgentID == nil || *bound.ACPAgentID != external {
		t.Fatalf("unexpected agent ID: %v", bound.ACPAgentID)
	}
	checkEqual(t, "remote-external", bound.ACPRemoteSessionID)

	checkErr(t, repo.DeleteACPConfig(ctx, external))
	unbound, err := legacy.GetSessionByID(ctx, session.ID)
	checkErr(t, err)
	if unbound.ACPAgentID != nil {
		t.Fatalf("expected nil, got %+v", unbound.ACPAgentID)
	}
	checkEqual(t, 0, len(unbound.ACPRemoteSessionID))
	if err := repo.SetSessionACP(ctx, session.ID, &external, ""); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}
	_, err = repo.GetACPConfig(ctx, external)
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}
}

func checkErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func checkEqual[T comparable](t *testing.T, want, got T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func testConfigPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		// A replaced file can briefly keep the directory nonempty during cleanup.
		t.Cleanup(func() {
			for range 5 {
				if os.RemoveAll(dir) == nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
	return filepath.Join(dir, "config.json")
}
