package configstore

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"slimebot/internal/constants"
)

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
