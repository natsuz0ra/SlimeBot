package configstore

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"slimebot/internal/constants"
)

func TestVoiceSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(configTestDir(t), "config.json")
	store, err := Open(path, nil)
	checkErr(t, err)
	values := map[string]string{
		"voice_enabled": "true", "voice_provider": "local", "voice_local_model": "moonshine-tiny", "voice_language": "ja",
	}
	checkErr(t, store.SetSettings(t.Context(), values))
	reopened, err := Open(path, nil)
	checkErr(t, err)
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	got, err := reopened.GetSettings(t.Context(), keys)
	checkErr(t, err)
	checkEqual(t, true, maps.Equal(values, got))

	voice := readConfig(t, path).Settings["voice"]
	checkJSON(t, `{"enabled":true,"provider":"local","localModel":"moonshine-tiny","language":"ja"}`, string(voice))
	schemaBytes, err := os.ReadFile(filepath.Join(filepath.Dir(path), "config.schema.json"))
	checkErr(t, err)
	var configSchema struct {
		Defs map[string]struct {
			Properties map[string]struct {
				Properties map[string]struct {
					Type      string
					Enum      []string
					MaxLength int
				}
			}
		} `json:"$defs"`
	}
	checkErr(t, json.Unmarshal(schemaBytes, &configSchema))
	fields := configSchema.Defs["settings"].Properties["voice"].Properties
	var entries map[string]any
	checkErr(t, json.Unmarshal(voice, &entries))
	for name, entry := range entries {
		field, ok := fields[name]
		if !ok {
			t.Fatalf("voice.%s is missing from the schema", name)
		}
		switch value := entry.(type) {
		case bool:
			checkEqual(t, "boolean", field.Type)
		case string:
			if len(field.Enum) != 0 {
				checkEqual(t, true, slices.Contains(field.Enum, value))
			} else {
				checkEqual(t, "string", field.Type)
				checkEqual(t, true, len(value) <= field.MaxLength)
			}
		}
	}
}

func TestSettingMapping(t *testing.T) {
	path := filepath.Join(configTestDir(t), "config.json")
	store, err := Open(path, nil)
	checkErr(t, err)
	ctx := t.Context()
	for key, value := range map[string]string{
		constants.SettingDefaultModel:                    "id",
		constants.SettingThinkingLevel:                   "medium",
		constants.SettingLanguage:                        "zh",
		constants.SettingApprovalMode:                    "always-ask",
		"SUBAGENT_MAX_DEPTH":                             "0",
		constants.SettingMessagePlatformDefaultModel:     "platform-model",
		constants.SettingMessagePlatformThinkingLevel:    "high",
		constants.SettingMessagePlatformApprovalMode:     "always-ask",
		constants.SettingScheduledTaskDefaultModel:       "schedule-model",
		constants.SettingSandboxMode:                     "read-only",
		constants.SettingSandboxWritableRoots:            `["/work","/tmp"]`,
		constants.SettingSandboxNetworkEnabled:           "false",
		constants.SettingSandboxNetworkAllowedDomains:    `["example.com"]`,
		constants.SettingCLISandboxMode:                  "workspace-write",
		constants.SettingCLISandboxWritableRoots:         `[]`,
		constants.SettingCLISandboxNetworkEnabled:        "true",
		constants.SettingCLISandboxNetworkAllowedDomains: `["example.net"]`,
		constants.SettingMemoryEnabled:                   "false",
		constants.SettingMemoryUserProfileEnabled:        "true",
		constants.SettingMemoryCharLimit:                 "5000",
		constants.SettingMemoryUserCharLimit:             "2000",
		constants.SettingMemoryNudgeInterval:             "10",
		"terminal_enabled":                               "false",
		"terminal_default_shell":                         "/bin/sh",
		"privacy.config":                                 `{"enabled":true,"words":["fixture"]}`,
		"custom.flag":                                    "true",
	} {
		checkErr(t, store.SetSetting(ctx, key, value))
		got, err := store.GetSetting(ctx, key)
		checkErr(t, err)
		checkEqual(t, value, got)
	}
	config := readConfig(t, path)
	checkEqual(t, "id", config.DefaultModel)
	checkEqual(t, "medium", config.ThinkingLevel)
	native, err := json.Marshal(config.Settings)
	checkErr(t, err)
	checkJSON(t, `{
		"language":"zh",
		"approvalMode":"always-ask",
		"subagentMaxDepth":0,
		"messagePlatform":{"defaultModel":"platform-model","thinkingLevel":"high","approvalMode":"always-ask"},
		"schedule":{"defaultModel":"schedule-model"},
		"sandbox":{"mode":"read-only","writableRoots":["/work","/tmp"],"networkEnabled":false,"networkAllowedDomains":["example.com"]},
		"cliSandbox":{"mode":"workspace-write","writableRoots":[],"networkEnabled":true,"networkAllowedDomains":["example.net"]},
		"memory":{"enabled":false,"userProfileEnabled":true,"charLimit":5000,"userCharLimit":2000,"nudgeInterval":10},
		"terminal":{"enabled":false,"defaultShell":"/bin/sh"},
		"privacy":{"enabled":true,"words":["fixture"]},
		"extra":{"custom.flag":"true"}
	}`, string(native))
	value, err := store.GetSetting(ctx, "privacy_config")
	checkErr(t, err)
	checkJSON(t, `{"enabled":true,"words":["fixture"]}`, value)
	checkErr(t, store.SetSetting(ctx, "privacy_config", `{"enabled":false}`))
	value, err = store.GetSetting(ctx, "privacy.config")
	checkErr(t, err)
	checkJSON(t, `{"enabled":false}`, value)
	for _, tc := range []struct {
		key      string
		fallback bool
		want     bool
	}{
		{constants.SettingSandboxNetworkEnabled, true, false},
		{constants.SettingCLISandboxNetworkEnabled, false, true},
		{"custom.flag", false, true},
		{"unset", true, true},
	} {
		value, err := store.GetSettingBool(ctx, tc.key, tc.fallback)
		checkErr(t, err)
		checkEqual(t, tc.want, value)
	}
	checkErr(t, store.SetSetting(ctx, constants.SettingMemoryEnabled, "legacy-invalid"))
	value, err = store.GetSetting(ctx, constants.SettingMemoryEnabled)
	checkErr(t, err)
	checkEqual(t, "legacy-invalid", value)
	on, err := store.GetSettingBool(ctx, constants.SettingMemoryEnabled, true)
	checkErr(t, err)
	checkEqual(t, true, on)
	checkErr(t, store.SetSetting(ctx, constants.SettingDefaultModel, ""))
	checkEqual(t, 0, len(readConfig(t, path).DefaultModel))
}

func TestWebSearchSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(configTestDir(t), "config.json")
	store, err := Open(path, nil)
	checkErr(t, err)
	values := map[string]string{constants.SettingWebSearchMode: "tool_only", constants.SettingWebSearchProvider: "kimi"}
	checkErr(t, store.SetSettings(t.Context(), values))
	checkJSON(t, `{"mode":"tool_only","provider":"kimi"}`, string(readConfig(t, path).Settings["webSearch"]))
	reopened, err := Open(path, nil)
	checkErr(t, err)
	got, err := reopened.GetSettings(t.Context(), []string{constants.SettingWebSearchMode, constants.SettingWebSearchProvider})
	checkErr(t, err)
	checkEqual(t, true, maps.Equal(got, values))
}

func TestEmptyProjectVoiceVocabularyRemovesExtraKey(t *testing.T) {
	path := filepath.Join(configTestDir(t), "config.json")
	store, err := Open(path, nil)
	checkErr(t, err)
	key := "voice_project_vocabulary_" + strings.Repeat("a", 64)
	checkErr(t, store.SetSettings(t.Context(), map[string]string{key: `[{"term":"SlimeBot"}]`, "custom.flag": "keep"}))
	checkErr(t, store.SetSettings(t.Context(), map[string]string{key: ""}))
	checkJSON(t, `{"custom.flag":"keep"}`, string(readConfig(t, path).Settings["extra"]))
}
