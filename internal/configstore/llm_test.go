package configstore

import (
	"errors"
	"path/filepath"
	"testing"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

func TestLLMCRUDUpdatesConnectionsAndCascades(t *testing.T) {
	store, err := Open(filepath.Join(configTestDir(t), "config.json"), nil)
	checkErr(t, err)
	ctx := t.Context()
	provider, err := store.CreateLLMProvider(ctx, domain.LLMProvider{
		Name: "Proxy", BaseURL: "https://example.com", APIKey: "old", Headers: map[string]string{"X-Trace": "old"},
	})
	checkErr(t, err)
	checkEqual(t, "proxy", provider.ID)
	first, err := store.CreateLLMConfig(ctx, domain.LLMConfig{ProviderID: provider.ID, Name: "First", Model: "example"})
	checkErr(t, err)
	checkEqual(t, "proxy:example", first.ID)
	second, err := store.CreateLLMConfig(ctx, domain.LLMConfig{ProviderID: provider.ID, Name: "Second", Model: "example"})
	checkErr(t, err)
	checkEqual(t, "proxy:example-2", second.ID)
	checkErr(t, store.UpdateLLMProvider(ctx, provider.ID, func(item domain.LLMProvider) (domain.LLMProvider, error) {
		checkEqual(t, "old", item.APIKey)
		item.APIKey = ""
		item.Name = "Updated"
		item.Headers["X-Trace"] = "new"
		return item, nil
	}))
	checkErr(t, store.UpdateLLMConfig(ctx, first.ID, domain.LLMConfig{
		ProviderID: provider.ID, Name: "Renamed", Model: "updated-model", ContextSize: 4096, ContextSizeSource: "detected",
	}))
	models, err := store.ListLLMConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 2, len(models))
	checkEqual(t, "updated-model", models[0].Model)
	checkEqual(t, "Updated", models[0].ProviderName)
	checkEqual(t, "no-key-required", models[0].APIKey)
	checkEqual(t, "new", models[0].ProviderHeaders["X-Trace"])
	checkEqual(t, 4096, models[0].ContextSize)
	checkErr(t, store.SetSetting(ctx, constants.SettingMessagePlatformDefaultModel, first.ID))
	checkErr(t, store.DeleteLLMConfig(ctx, first.ID))
	value, err := store.GetSetting(ctx, constants.SettingMessagePlatformDefaultModel)
	checkErr(t, err)
	checkEqual(t, 0, len(value))

	checkErr(t, store.SetSetting(ctx, constants.SettingMessagePlatformDefaultModel, second.ID))
	checkErr(t, store.DeleteLLMProvider(ctx, provider.ID))
	value, err = store.GetSetting(ctx, constants.SettingMessagePlatformDefaultModel)
	checkErr(t, err)
	checkEqual(t, 0, len(value))
	_, err = store.GetLLMConfigByID(ctx, second.ID)
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}
	_, err = store.GetLLMProvider(ctx, provider.ID)
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrNotFound)
	}
}
