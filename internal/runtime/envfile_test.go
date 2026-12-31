package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testTemplate = "" +
	"SERVER_PORT=8080\n" +
	"CONTEXT_HISTORY_ROUNDS=20\n" +
	"EMBEDDING_ORT_LIB_PATH=\n"

func TestEnsureAndLoadEnv_CreatesMissingFile(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), "config.cfg")

	if err := ensureAndLoadEnv(envPath, testTemplate); err != nil {
		t.Fatalf("ensureAndLoadEnv failed: %v", err)
	}

	raw, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("read env failed: %v", err)
	}
	if string(raw) != testTemplate {
		t.Fatalf("unexpected env content:\n%s", string(raw))
	}
}

func TestEnsureAndLoadEnv_AppendsOnlyMissingKeys(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), "config.cfg")
	origin := "" +
		"SERVER_PORT=9090\n" +
		"# keep comments\n"
	if err := os.WriteFile(envPath, []byte(origin), 0o644); err != nil {
		t.Fatalf("write env failed: %v", err)
	}

	if err := ensureAndLoadEnv(envPath, testTemplate); err != nil {
		t.Fatalf("ensureAndLoadEnv failed: %v", err)
	}

	raw, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("read env failed: %v", err)
	}
	content := string(raw)
	if !strings.Contains(content, "SERVER_PORT=9090") {
		t.Fatal("existing key should be preserved")
	}
	if !strings.Contains(content, "CONTEXT_HISTORY_ROUNDS=20") {
		t.Fatal("missing template setting")
	}
	if !strings.Contains(content, "EMBEDDING_ORT_LIB_PATH=") {
		t.Fatal("missing key EMBEDDING_ORT_LIB_PATH should be appended")
	}
}

func TestEnsureAndLoadEnv_IsIdempotent(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), "config.cfg")
	if err := ensureAndLoadEnv(envPath, testTemplate); err != nil {
		t.Fatalf("first ensureAndLoadEnv failed: %v", err)
	}
	first, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("read env failed: %v", err)
	}
	if err := ensureAndLoadEnv(envPath, testTemplate); err != nil {
		t.Fatalf("second ensureAndLoadEnv failed: %v", err)
	}
	second, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("read env failed: %v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("env file changed after idempotent run:\n--- first ---\n%s\n--- second ---\n%s", string(first), string(second))
	}

	if string(first) != string(second) {
		t.Fatal("second config load changed the file")
	}
}

func TestEnsureAndLoadEnv_MigratesLegacyEnvFile(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "config.cfg")
	legacyPath := filepath.Join(dir, ".env")
	origin := "" +
		"SERVER_PORT=6248\n" +
		"# legacy comment\n"
	if err := os.WriteFile(legacyPath, []byte(origin), 0o644); err != nil {
		t.Fatalf("write legacy env failed: %v", err)
	}

	if err := ensureAndLoadEnv(envPath, testTemplate); err != nil {
		t.Fatalf("ensureAndLoadEnv failed: %v", err)
	}

	raw, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("read migrated config failed: %v", err)
	}
	content := string(raw)
	if !strings.Contains(content, "SERVER_PORT=6248") {
		t.Fatal("legacy SERVER_PORT should be preserved in config.cfg")
	}
	if !strings.Contains(content, "# legacy comment") {
		t.Fatal("legacy comments should be preserved in config.cfg")
	}
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("legacy .env should remain after migration: %v", err)
	}
	if !strings.Contains(content, "CONTEXT_HISTORY_ROUNDS=20") {
		t.Fatal("missing template setting")
	}
}

func TestReadAndUpsertEnvValueUseConfigFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	configPath := filepath.Join(SlimeBotHomeDir(), "config.cfg")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatalf("mkdir config dir failed: %v", err)
	}
	if err := os.WriteFile(configPath, []byte("WEB_SEARCH_API_KEY=old\n"), 0o644); err != nil {
		t.Fatalf("write config failed: %v", err)
	}

	got, err := ReadEnvValue("WEB_SEARCH_API_KEY")
	if err != nil {
		t.Fatalf("ReadEnvValue failed: %v", err)
	}
	if got != "old" {
		t.Fatalf("expected old value, got %q", got)
	}

	if err := UpsertEnvValue("WEB_SEARCH_API_KEY", "new"); err != nil {
		t.Fatalf("UpsertEnvValue failed: %v", err)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config failed: %v", err)
	}
	if !strings.Contains(string(raw), "WEB_SEARCH_API_KEY=new") {
		t.Fatalf("expected updated config value, got:\n%s", string(raw))
	}
}

func TestCustomHomeDoesNotInheritDefaultHomePaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SLIMEBOT_HOME", home)
	for _, key := range []string{"DB_PATH", "SKILLS_ROOT", "CHAT_UPLOAD_ROOT", "WEB_SEARCH_API_KEY", "DAEMON_LISTEN_ADDR"} {
		t.Setenv(key, "")
	}
	if err := EnsureAndLoadEnv(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, "config.cfg"))
	if err != nil || strings.Contains(string(data), "~/.slimebot/") {
		t.Fatalf("custom home template contains global paths: %v", err)
	}
}
