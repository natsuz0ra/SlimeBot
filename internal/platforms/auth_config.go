package platforms

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"slimebot/internal/constants"
)

type telegramAuthConfig struct {
	BotToken string `json:"botToken"`
}

// ValidateAuthConfig validates platform auth JSON before persistence.
func ValidateAuthConfig(platform string, raw string) error {
	spec, known := findPlatformSpec(platform)
	values, err := decodeAuthConfig(spec.ID, raw)
	if err != nil {
		return err
	}

	if !known {
		// Keep the original helper compatible with callers that use custom IDs.
		// Config CRUD and runtime registration require a catalog entry.
		return nil
	}
	for _, field := range spec.Fields {
		value := values[field.Key]
		if field.Required && authValueEmpty(value) {
			return fmt.Errorf("%s %s is required", spec.ID, field.Key)
		}
		if value == nil {
			continue
		}
		if !validAuthField(field, value) {
			return fmt.Errorf("%s %s has an invalid value", spec.ID, field.Key)
		}
	}
	if spec.ID == "matrix" && authValueEmpty(values["accessToken"]) &&
		(authValueEmpty(values["userId"]) || authValueEmpty(values["password"])) {
		return errors.New("matrix requires accessToken or userId and password")
	}
	return nil
}

func decodeAuthConfig(platform, raw string) (map[string]any, error) {
	var values map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&values) != nil || values == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("authConfigJson must be a JSON object")
	}
	if platform == constants.TelegramPlatformName {
		// Older Telegram configs accepted key casing via encoding/json's struct decoder.
		for key := range values {
			if key != "botToken" && strings.EqualFold(key, "botToken") {
				values["botToken"] = ParseTelegramBotToken(raw)
				delete(values, key)
			}
		}
	}
	return values, nil
}

func authValueEmpty(value any) bool {
	text, isString := value.(string)
	return value == nil || isString && strings.TrimSpace(text) == ""
}

func validAuthField(field PlatformField, value any) bool {
	switch field.Type {
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "number":
		number, ok := value.(json.Number)
		if !ok {
			return false
		}
		_, err := number.Int64()
		return err == nil
	case "select":
		if text, ok := value.(string); !ok || strings.TrimSpace(text) == "" {
			return ok
		}
		for _, option := range field.Options {
			if value == option.Value {
				return true
			}
		}
		return false
	default:
		_, ok := value.(string)
		return ok
	}
}

// SanitizeAuthConfig projects only catalog fields and never returns stored secrets.
func SanitizeAuthConfig(platform, raw string) (string, []string) {
	spec, known := findPlatformSpec(platform)
	values, err := decodeAuthConfig(spec.ID, raw)
	if !known || err != nil {
		return "{}", nil
	}
	sanitized := make(map[string]any)
	var configured []string
	for _, field := range spec.Fields {
		value, exists := values[field.Key]
		if !exists {
			continue
		}
		if field.Secret {
			if !authValueEmpty(value) {
				configured = append(configured, field.Key)
			}
			sanitized[field.Key] = ""
		} else if validAuthField(field, value) {
			sanitized[field.Key] = value
		}
	}
	encoded, _ := json.Marshal(sanitized)
	return string(encoded), configured
}

func MergeAuthConfigSecrets(platform, existingRaw, incomingRaw string, clearSecrets []string) (string, error) {
	spec, known := findPlatformSpec(platform)
	if !known {
		return "", errors.New("unknown message platform")
	}
	existing, err := decodeAuthConfig(spec.ID, existingRaw)
	if err != nil {
		return "", err
	}
	incoming, err := decodeAuthConfig(spec.ID, incomingRaw)
	if err != nil {
		return "", err
	}
	clear := make(map[string]bool, len(clearSecrets))
	for _, key := range clearSecrets {
		clear[key] = true
	}
	for _, field := range spec.Fields {
		if !field.Secret {
			continue
		}
		switch {
		case clear[field.Key]:
			incoming[field.Key] = ""
			delete(clear, field.Key)
		case authValueEmpty(incoming[field.Key]) && !authValueEmpty(existing[field.Key]):
			incoming[field.Key] = existing[field.Key]
		}
	}
	if len(clear) > 0 {
		return "", errors.New("clearSecrets must contain catalog secret fields")
	}
	encoded, err := json.Marshal(incoming)
	return string(encoded), err
}

// ParseTelegramBotToken reads the bot token from Telegram auth JSON; empty on failure.
func ParseTelegramBotToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var cfg telegramAuthConfig
	if err := json.Unmarshal([]byte(trimmed), &cfg); err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.BotToken)
}
