package configstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"slimebot/internal/constants"
)

type settingKind uint8

const (
	settingString settingKind = iota
	settingBool
	settingInt
	settingStrings
	settingObject
	settingJSON
)

type settingField struct {
	group string
	name  string
	kind  settingKind
}

var settingFields = map[string]settingField{
	constants.SettingLanguage:                        {"", "language", settingString},
	constants.SettingWebSearchMode:                   {"webSearch", "mode", settingString},
	constants.SettingWebSearchProvider:               {"webSearch", "provider", settingString},
	constants.SettingApprovalMode:                    {"", "approvalMode", settingString},
	constants.SettingApprovalAllowRules:              {"", "approvalAllowRules", settingJSON},
	constants.SettingKeyboardShortcuts:               {"", "keyboardShortcuts", settingObject},
	"SUBAGENT_MAX_DEPTH":                             {"", "subagentMaxDepth", settingInt},
	constants.SettingMessagePlatformDefaultModel:     {"messagePlatform", "defaultModel", settingString},
	constants.SettingMessagePlatformThinkingLevel:    {"messagePlatform", "thinkingLevel", settingString},
	constants.SettingMessagePlatformApprovalMode:     {"messagePlatform", "approvalMode", settingString},
	constants.SettingScheduledTaskDefaultModel:       {"schedule", "defaultModel", settingString},
	constants.SettingSandboxMode:                     {"sandbox", "mode", settingString},
	constants.SettingSandboxWritableRoots:            {"sandbox", "writableRoots", settingStrings},
	constants.SettingSandboxNetworkEnabled:           {"sandbox", "networkEnabled", settingBool},
	constants.SettingSandboxNetworkAllowedDomains:    {"sandbox", "networkAllowedDomains", settingStrings},
	constants.SettingCLISandboxMode:                  {"cliSandbox", "mode", settingString},
	constants.SettingCLISandboxWritableRoots:         {"cliSandbox", "writableRoots", settingStrings},
	constants.SettingCLISandboxNetworkEnabled:        {"cliSandbox", "networkEnabled", settingBool},
	constants.SettingCLISandboxNetworkAllowedDomains: {"cliSandbox", "networkAllowedDomains", settingStrings},
	constants.SettingMemoryEnabled:                   {"memory", "enabled", settingBool},
	constants.SettingMemoryUserProfileEnabled:        {"memory", "userProfileEnabled", settingBool},
	constants.SettingMemoryCharLimit:                 {"memory", "charLimit", settingInt},
	constants.SettingMemoryUserCharLimit:             {"memory", "userCharLimit", settingInt},
	constants.SettingMemoryNudgeInterval:             {"memory", "nudgeInterval", settingInt},
	constants.SettingSkillAutoLearning:               {"skills", "autoLearning", settingBool},
	"terminal_enabled":                               {"terminal", "enabled", settingBool},
	"terminal_default_shell":                         {"terminal", "defaultShell", settingString},
	"voice_enabled":                                  {"voice", "enabled", settingBool},
	"voice_provider":                                 {"voice", "provider", settingString},
	"voice_language":                                 {"voice", "language", settingString},
	"voice_options":                                  {"voice", "options", settingObject},
	"voice_local_model":                              {"voice", "localModel", settingString},
	"privacy.config":                                 {"", "privacy", settingObject},
}

func settingKey(key string) string {
	// The privacy service already uses the underscored SQLite key.
	if key == "privacy_config" {
		return "privacy.config"
	}
	return key
}

func (d *document) settingGroup(name string) (object, error) {
	if name == "" {
		return d.Settings, nil
	}
	group := make(object)
	if raw := d.Settings[name]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &group); err != nil {
			return nil, fmt.Errorf("parse settings.%s: %w", name, err)
		}
		initMap(&group)
	}
	return group, nil
}

func (d *document) getSetting(key string) (string, error) {
	switch key {
	case constants.SettingDefaultModel:
		return d.DefaultModel, nil
	case constants.SettingThinkingLevel:
		return d.ThinkingLevel, nil
	}
	key = settingKey(key)
	field, mapped := settingFields[key]
	if mapped {
		group, err := d.settingGroup(field.group)
		if err != nil {
			return "", err
		}
		if raw := group[field.name]; len(raw) != 0 && string(raw) != "null" {
			if field.kind == settingString {
				var value string
				err := json.Unmarshal(raw, &value)
				return value, err
			}
			var compact bytes.Buffer
			err := json.Compact(&compact, raw)
			return compact.String(), err
		}
	}
	extra, err := d.settingGroup("extra")
	if err != nil || len(extra[key]) == 0 {
		return "", err
	}
	var value string
	err = json.Unmarshal(extra[key], &value)
	return value, err
}

func (f settingField) encode(value string) (json.RawMessage, error) {
	switch f.kind {
	case settingBool:
		v, err := strconv.ParseBool(strings.TrimSpace(value))
		return jsonValue(v), err
	case settingInt:
		v, err := strconv.Atoi(strings.TrimSpace(value))
		return jsonValue(v), err
	case settingStrings:
		var v []string
		err := json.Unmarshal([]byte(value), &v)
		if v == nil {
			v = []string{}
		}
		return jsonValue(v), err
	case settingObject:
		var v object
		err := json.Unmarshal([]byte(value), &v)
		return jsonValue(v), err
	case settingJSON:
		var v any
		err := json.Unmarshal([]byte(value), &v)
		return jsonValue(v), err
	default:
		return jsonValue(value), nil
	}
}

func (d *document) setSetting(key, value string) error {
	switch key {
	case constants.SettingDefaultModel:
		d.DefaultModel = value
		return nil
	case constants.SettingThinkingLevel:
		d.ThinkingLevel = value
		return nil
	}
	key = settingKey(key)
	extra, err := d.settingGroup("extra")
	if err != nil {
		return err
	}
	if field, mapped := settingFields[key]; mapped {
		group, err := d.settingGroup(field.group)
		if err != nil {
			return err
		}
		data, encodeErr := field.encode(value)
		delete(extra, key)
		if encodeErr == nil && string(data) != "null" {
			group[field.name] = data
		} else {
			delete(group, field.name)
			// Keep legacy values that cannot be represented by the typed field.
			if value != "" {
				extra[key] = jsonValue(value)
			}
		}
		if field.group != "" {
			d.Settings[field.group] = jsonValue(group)
		}
	} else if value == "" && strings.HasPrefix(key, "voice_project_vocabulary_") {
		delete(extra, key)
	} else {
		extra[key] = jsonValue(value)
	}
	if len(extra) > 0 {
		d.Settings["extra"] = jsonValue(extra)
	} else {
		delete(d.Settings, "extra")
	}
	return nil
}

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.read(ctx, func(d *document) error {
		var err error
		value, err = d.getSetting(key)
		return err
	})
	return value, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	return s.write(ctx, func(d *document) error { return d.setSetting(key, value) })
}

func (s *Store) GetSettings(ctx context.Context, keys []string) (map[string]string, error) {
	values := make(map[string]string, len(keys))
	err := s.read(ctx, func(d *document) error {
		for _, key := range keys {
			value, err := d.getSetting(key)
			if err != nil {
				return err
			}
			values[key] = value
		}
		return nil
	})
	return values, err
}

func (s *Store) SetSettings(ctx context.Context, values map[string]string) error {
	return s.write(ctx, func(d *document) error {
		for key, value := range values {
			if err := d.setSetting(key, value); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) GetSettingBool(ctx context.Context, key string, fallback bool) (bool, error) {
	value, err := s.GetSetting(ctx, key)
	if err != nil {
		return fallback, err
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback, nil
	}
	return parsed, nil
}
