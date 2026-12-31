package configstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/mcp"
)

func TestOpenCreatesConfigAndSchema(t *testing.T) {
	path := filepath.Join(configTestDir(t), "profile", "custom.json")
	store, err := Open(path, nil)
	checkErr(t, err)
	config := readConfig(t, path)
	checkEqual(t, "./config.schema.json", config.Schema)
	checkEqual(t, 1, config.Version)
	checkEqual(t, 0, len(config.Models))
	schemaPath := filepath.Join(filepath.Dir(path), "config.schema.json")
	schemaBytes, err := os.ReadFile(schemaPath)
	checkErr(t, err)
	if !json.Valid(schemaBytes) {
		t.Fatal("generated schema is invalid JSON")
	}
	if !strings.Contains(string(schemaBytes), "mcpServers") {
		t.Fatalf("expected to find %s", "mcpServers")
	}
	if !strings.Contains(string(schemaBytes), "subagentMaxDepth") {
		t.Fatalf("expected to find %s", "subagentMaxDepth")
	}

	old := fileInfo(t, path)
	checkErr(t, store.SetSetting(t.Context(), constants.SettingLanguage, "zh"))
	file, err := os.Open(path)
	checkErr(t, err)
	next, err := file.Stat()
	checkErr(t, err)
	checkErr(t, file.Close())
	if os.SameFile(old, next) {
		t.Fatalf("configuration should be atomically replaced")
	}
	if runtime.GOOS != "windows" {
		checkEqual(t, os.FileMode(0o600), next.Mode().Perm())
	}
	assertNoTemporaryFiles(t, path)
}

func TestExternalShorthandReloadAndUnknownKeys(t *testing.T) {
	path := filepath.Join(configTestDir(t), "config.json")
	initial := `{
		"_managedBy":{"tool":"Magpie","version":9007199254740993},
		"providers":{"proxy":{"baseUrl":"https://example.com/v1","apiKey":"local-test-key"}},
		"models":{
			"remote-model":{"providerId":"proxy"},
			"offline":{"provider":"anthropic","baseUrl":"http://127.0.0.1","apiKey":"local-test-key"}
		},
		"mcpServers":{
			"docs":{"url":"https://example.com/mcp"},
			"tools":{"command":"example","env":{"MODE":"test"}},
			"disabled":{"command":"example","enabled":false}
		},
		"acpAgents":{"local":{"command":"example"}},
		"messagePlatforms":{"telegram":{"auth":{"token":"local-test-token"}}}
	}`
	writeConfig(t, path, initial)
	store, err := Open(path, nil)
	checkErr(t, err)
	ctx := t.Context()
	provider, err := store.GetLLMProvider(ctx, "proxy")
	checkErr(t, err)
	checkEqual(t, "proxy", provider.Name)
	checkEqual(t, "openai", provider.Protocol)
	model, err := store.GetLLMConfigByID(ctx, "remote-model")
	checkErr(t, err)
	checkEqual(t, "remote-model", model.Model)
	checkEqual(t, model.Model, model.Name)
	checkEqual(t, provider.BaseURL, model.BaseURL)
	checkEqual(t, provider.APIKey, model.APIKey)
	checkEqual(t, constants.DefaultContextSize, model.ContextSize)
	checkEqual(t, "manual", model.ContextSizeSource)
	model, err = store.GetLLMConfigByID(ctx, "offline")
	checkErr(t, err)
	checkEqual(t, "anthropic", model.Provider)
	checkEqual(t, "http://127.0.0.1", model.BaseURL)
	servers, err := store.ListEnabledMCPConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 2, len(servers))
	checkEqual(t, "docs", servers[0].ID)
	checkEqual(t, "docs", servers[0].Name)
	cfg, err := mcp.ParseAndValidateConfig(servers[0].Config)
	checkErr(t, err)
	checkEqual(t, "streamable_http", cfg.Transport)
	cfg, err = mcp.ParseAndValidateConfig(servers[1].Config)
	checkErr(t, err)
	checkEqual(t, "stdio", cfg.Transport)
	checkEqual(t, "test", cfg.Env["MODE"])
	agent, err := store.GetACPConfig(ctx, "local")
	checkErr(t, err)
	checkEqual(t, "local", agent.Name)
	checkEqual(t, 300, agent.TimeoutSec)
	checkEqual(t, true, agent.IsEnabled)
	platform, err := store.GetMessagePlatformConfigByPlatform(ctx, "telegram")
	checkErr(t, err)
	checkEqual(t, "telegram", platform.ID)
	checkEqual(t, "telegram", platform.DisplayName)
	checkEqual(t, true, platform.IsEnabled)

	// Write a different file with the same timestamp and size.
	edited := bytes.ReplaceAll([]byte(initial), []byte("example.com"), []byte("example.org"))
	lastModified := fileInfo(t, path).ModTime()
	checkErr(t, atomicWrite(path, edited, nil))
	checkErr(t, os.Chtimes(path, lastModified, lastModified))
	provider, err = store.GetLLMProvider(ctx, "proxy")
	checkErr(t, err)
	checkEqual(t, "https://example.org/v1", provider.BaseURL)

	// Skip any UI read between the external write and the UI write.
	edited = bytes.ReplaceAll(edited, []byte("example.org"), []byte("example.net"))
	checkErr(t, os.WriteFile(path, edited, 0o600))
	checkErr(t, os.Chtimes(path, lastModified, lastModified))
	checkErr(t, store.SetSetting(ctx, constants.SettingLanguage, "zh"))
	config := readConfig(t, path)
	checkEqual(t, "https://example.net/v1", config.Providers["proxy"].BaseURL)
	checkJSON(t, `{"tool":"Magpie","version":9007199254740993}`, string(config.envelope["_managedBy"]))
	if !strings.Contains(string(config.envelope["_managedBy"]), "9007199254740993") {
		t.Fatalf("expected to find %s", "9007199254740993")
	}
	if _, exists := config.MCPServers["docs"]["id"]; exists {
		t.Fatalf("unexpected field %s", "id")
	}
	if _, exists := config.MCPServers["docs"]["name"]; exists {
		t.Fatalf("unexpected field %s", "name")
	}
	checkEqual(t, "telegram", config.MessagePlatforms["telegram"].value("telegram").ID)
}

func TestWriteDetectsConcurrentEditAndPreservesInvalidFile(t *testing.T) {
	path := filepath.Join(configTestDir(t), "config.json")
	writeConfig(t, path, `{"providers":{"proxy":{"name":"original"}}}`)
	store, err := Open(path, nil)
	checkErr(t, err)
	ctx := t.Context()
	external := `{"providers":{"proxy":{"name":"external"}}}`
	err = store.UpdateLLMProvider(ctx, "proxy", func(item domain.LLMProvider) (domain.LLMProvider, error) {
		writeConfig(t, path, external)
		item.Name = "from UI"
		return item, nil
	})
	if !errors.Is(err, apperrors.ErrConflict) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrConflict)
	}
	raw, err := os.ReadFile(path)
	checkErr(t, err)
	checkEqual(t, external, string(raw))
	assertNoTemporaryFiles(t, path)

	writeConfig(t, path, `{"providers":`)
	if err := store.SetSetting(ctx, constants.SettingLanguage, "zh"); err == nil {
		t.Fatalf("expected an error")
	}
	raw, err = os.ReadFile(path)
	checkErr(t, err)
	checkEqual(t, `{"providers":`, string(raw))
	writeConfig(t, path, external)
	checkErr(t, store.SetSetting(ctx, constants.SettingLanguage, "zh"))
}

func TestACPExternalEditChangesRevisionAndRejectsStaleUpdate(t *testing.T) {
	path := filepath.Join(configTestDir(t), "config.json")
	writeConfig(t, path, `{"acpAgents":{"local":{"command":"original"}}}`)
	store, err := Open(path, nil)
	checkErr(t, err)
	ctx := context.Background()
	old, err := store.GetACPConfig(ctx, "local")
	checkErr(t, err)
	writeConfig(t, path, `{"acpAgents":{"local":{"command":"external"}}}`)
	old.Name = "stale UI"
	if err := store.UpdateACPConfig(ctx, &old); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatalf("got error %v, want %v", err, apperrors.ErrInvalidInput)
	}
	current, err := store.GetACPConfig(ctx, "local")
	checkErr(t, err)
	checkEqual(t, "external", current.Command)
	if !current.UpdatedAt.After(old.UpdatedAt) {
		t.Fatalf("external edit revision %v did not advance past %v", current.UpdatedAt, old.UpdatedAt)
	}
	checkErr(t, store.SetSetting(ctx, constants.SettingLanguage, "zh"))
	current.Name = "new UI"
	checkErr(t, store.UpdateACPConfig(ctx, &current))
	checkErr(t, store.DeleteACPConfig(ctx, "local"))
	_, err = store.GetACPConfig(ctx, "local")
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("deleted agent lookup: %v", err)
	}
}

func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	checkErr(t, os.WriteFile(path, []byte(content), 0o600))
}

func readConfig(t *testing.T, path string) *document {
	t.Helper()
	data, err := os.ReadFile(path)
	checkErr(t, err)
	cfg, err := decodeDocument(data)
	checkErr(t, err)
	return cfg
}

func fileInfo(t *testing.T, path string) os.FileInfo {
	t.Helper()
	file, err := os.Open(path)
	checkErr(t, err)
	info, err := file.Stat()
	checkErr(t, err)
	checkErr(t, file.Close())
	return info
}

func assertNoTemporaryFiles(t *testing.T, path string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".slimebot-config-*"))
	checkErr(t, err)
	checkEqual(t, 0, len(files))
}

func TestReloadSameSecondInPlace(t *testing.T) {
	path := filepath.Join(configTestDir(t), "config.json")
	writeConfig(t, path, `{"thinkingLevel":"low"}`)
	first := time.Now().Truncate(time.Second)
	checkErr(t, os.Chtimes(path, first, first))
	store, err := Open(path, nil)
	checkErr(t, err)
	writeConfig(t, path, `{"thinkingLevel":"off"}`)
	second := first.Add(200 * time.Millisecond)
	checkErr(t, os.Chtimes(path, second, second))
	value, err := store.GetSetting(t.Context(), constants.SettingThinkingLevel)
	checkErr(t, err)
	checkEqual(t, "off", value)
}

func checkJSON(t *testing.T, want, got string) {
	t.Helper()
	var expected, actual any
	decode := func(text string, target *any) {
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		checkErr(t, decoder.Decode(target))
	}
	decode(want, &expected)
	decode(got, &actual)
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("got JSON %s, want %s", got, want)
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

func configTestDir(t *testing.T) string {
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
	return dir
}

func TestMagpieAtomicReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, path, `{"providers":{"own":{"apiKey":"private"}},"models":{"local":{"providerId":"own"}},"defaultModel":"local"}`)
	store, err := Open(path, nil)
	checkErr(t, err)
	const key = "magpie:anthropic/claude-sonnet-4.5"
	next := path + ".new"
	writeConfig(t, next, `{
      "providers":{"own":{"apiKey":"private"},"magpie":{"baseUrl":"http://localhost/v1"},"magpie-anthropic":{"protocol":"anthropic","baseUrl":"http://localhost"}},
      "models":{"local":{"providerId":"own"},"magpie:anthropic/claude-sonnet-4.5":{"providerId":"magpie-anthropic","model":"anthropic/claude-sonnet-4.5"}},
      "defaultModel":"magpie:anthropic/claude-sonnet-4.5",
      "mcpServers":{"docs":{"type":"sse","url":"https://example.test/sse"}}
    }`)
	checkErr(t, os.Rename(next, path))
	ctx := t.Context()
	selected, err := store.GetSetting(ctx, constants.SettingDefaultModel)
	checkErr(t, err)
	checkEqual(t, key, selected)
	model, err := store.GetLLMConfigByID(ctx, key)
	checkErr(t, err)
	checkEqual(t, "anthropic", model.Provider)
	checkEqual(t, "anthropic/claude-sonnet-4.5", model.Model)
	local, err := store.GetLLMConfigByID(ctx, "local")
	checkErr(t, err)
	checkEqual(t, "private", local.APIKey)
	servers, err := store.ListEnabledMCPConfigs(ctx)
	checkErr(t, err)
	checkEqual(t, 1, len(servers))
	cfg, err := mcp.ParseAndValidateConfig(servers[0].Config)
	checkErr(t, err)
	checkEqual(t, "sse", cfg.Transport)
	checkErr(t, store.SetSetting(ctx, constants.SettingLanguage, "zh"))
	saved := readConfig(t, path)
	checkEqual(t, 3, len(saved.Providers))
	checkEqual(t, 2, len(saved.Models))
	checkEqual(t, key, saved.DefaultModel)
}
