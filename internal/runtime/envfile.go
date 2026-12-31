package runtime

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/joho/godotenv"
)

const configFileName = "config.cfg"
const legacyEnvFileName = ".env"

func getEnvPath() string {
	return filepath.Join(SlimeBotHomeDir(), configFileName)
}

func EnsureAndLoadEnv() error {
	template := EnvTemplate()
	// Leave paths unset in a custom home so config.Load derives all defaults
	// from that home. Existing explicit config.cfg values still take priority.
	if strings.TrimSpace(os.Getenv("SLIMEBOT_HOME")) != "" {
		lines := strings.Split(template, "\n")
		for i, line := range lines {
			if key, _, ok := strings.Cut(line, "=~/.slimebot/"); ok {
				lines[i] = key + "="
			}
		}
		template = strings.Join(lines, "\n")
	}
	if err := ensureAndLoadEnv(getEnvPath(), template); err != nil {
		return err
	}
	proxy, err := ReadEnvValue(ProxyEnvKey)
	if err != nil {
		return err
	}
	return SetProxyURL(proxy)
}

func ensureAndLoadEnv(envPath string, template string) error {
	if err := os.MkdirAll(filepath.Dir(envPath), os.ModePerm); err != nil {
		return fmt.Errorf("create env dir failed: %w", err)
	}

	if _, err := os.Stat(envPath); os.IsNotExist(err) {
		if err := createEnvFile(envPath, template); err != nil {
			return err
		}
	} else if err != nil {
		return fmt.Errorf("stat env file failed: %w", err)
	} else {
		if err := appendMissingEnvKeys(envPath, template); err != nil {
			return err
		}
	}

	if err := godotenv.Load(envPath); err != nil {
		return fmt.Errorf("load env failed: %w", err)
	}
	return nil
}

func createEnvFile(envPath string, template string) error {
	if legacyPath := legacyEnvPathFor(envPath); legacyPath != "" {
		if legacyRaw, err := os.ReadFile(legacyPath); err == nil {
			if err := os.WriteFile(envPath, legacyRaw, 0o644); err != nil {
				return fmt.Errorf("migrate legacy env file failed: %w", err)
			}
			if err := appendMissingEnvKeys(envPath, template); err != nil {
				return err
			}
			return nil
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("read legacy env file failed: %w", err)
		}
	}
	if err := os.WriteFile(envPath, []byte(template), 0o644); err != nil {
		return fmt.Errorf("create env file failed: %w", err)
	}
	return nil
}

func legacyEnvPathFor(envPath string) string {
	if filepath.Base(envPath) == legacyEnvFileName {
		return ""
	}
	return filepath.Join(filepath.Dir(envPath), legacyEnvFileName)
}

func appendMissingEnvKeys(envPath string, template string) error {
	raw, err := os.ReadFile(envPath)
	if err != nil {
		return fmt.Errorf("read env file failed: %w", err)
	}

	existing := collectEnvKeys(string(raw))
	toAppend := collectMissingTemplateLines(template, existing)
	if len(toAppend) == 0 {
		return nil
	}

	var b strings.Builder
	current := string(raw)
	if current != "" && !strings.HasSuffix(current, "\n") {
		b.WriteString("\n")
	}
	for _, line := range toAppend {
		b.WriteString(line)
		b.WriteString("\n")
	}

	f, err := os.OpenFile(envPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("open env file failed: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(b.String()); err != nil {
		return fmt.Errorf("append env file failed: %w", err)
	}
	return nil
}

func collectMissingTemplateLines(template string, existing map[string]struct{}) []string {
	lines := strings.Split(template, "\n")
	missing := make([]string, 0, len(lines))
	seen := make(map[string]struct{})
	for _, line := range lines {
		key, ok := parseEnvKey(line)
		if !ok {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if _, ok := existing[key]; !ok {
			missing = append(missing, line)
		}
	}
	return missing
}

func collectEnvKeys(content string) map[string]struct{} {
	keys := make(map[string]struct{})
	for _, line := range strings.Split(content, "\n") {
		if key, ok := parseEnvKey(line); ok {
			keys[key] = struct{}{}
		}
	}
	return keys
}

func parseEnvKey(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	if strings.HasPrefix(trimmed, "export ") {
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
	}
	idx := strings.Index(trimmed, "=")
	if idx <= 0 {
		return "", false
	}
	key := strings.TrimSpace(trimmed[:idx])
	if key == "" || strings.Contains(key, " ") {
		return "", false
	}
	return key, true
}

// ReadEnvValue returns an empty value when the config file or key is absent.
func ReadEnvValue(key string) (string, error) {
	value, _, err := ReadOptionalEnvValue(key)
	return value, err
}

// ReadOptionalEnvValue distinguishes an explicitly cleared entry from a missing key.
func ReadOptionalEnvValue(key string) (string, bool, error) {
	envPath := getEnvPath()

	raw, err := os.ReadFile(envPath)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	prefix := strings.TrimSpace(key) + "="
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix), true, nil
		}
	}
	return "", false, scanner.Err()
}

func UpsertEnvValue(key string, value string) error {
	envPath := getEnvPath()

	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("env key is required")
	}

	content, err := os.ReadFile(envPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	lines := []string{}
	if len(content) > 0 {
		lines = strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	}
	targetPrefix := key + "="
	replaced := false
	for idx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, targetPrefix) {
			lines[idx] = targetPrefix + value
			replaced = true
			break
		}
	}
	if !replaced {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines, targetPrefix+value)
	}

	output := strings.Join(lines, "\n")
	if !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(envPath), os.ModePerm); err != nil {
		return err
	}
	return os.WriteFile(envPath, []byte(output), 0o644)
}
