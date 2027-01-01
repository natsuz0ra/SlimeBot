package clicmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/repositories"
	"slimebot/internal/runtime"
)

type fixture struct {
	t    *testing.T
	home string
	opts Options
}

func setup(t *testing.T) *fixture {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "SLIMEBOT_HOME"} {
		t.Setenv(name, home)
	}
	for _, key := range []string{"DB_PATH", "SLIMEBOT_CONFIG", "SKILLS_ROOT", "CHAT_UPLOAD_ROOT", "WEB_SEARCH_API_KEY", "DAEMON_LISTEN_ADDR"} {
		t.Setenv(key, "")
	}
	f := &fixture{t: t, home: home}
	f.opts.connect = func(context.Context, string) (runtime.LocalHostState, func(), error) {
		t.Fatal("offline command tried to start a host")
		return runtime.LocalHostState{}, nil, nil
	}
	return f
}

func (f *fixture) call(stdin string, args ...string) (string, error) {
	f.t.Helper()
	var output bytes.Buffer
	opts := f.opts
	opts.Stdin = strings.NewReader(stdin)
	opts.Stdout = &output
	opts.Stderr = io.Discard
	err := Execute(f.t.Context(), args, opts)
	return output.String(), err
}

func (f *fixture) json(args ...string) string {
	f.t.Helper()
	out, err := f.call("", append(args, "--json")...)
	if err != nil || !json.Valid([]byte(out)) {
		f.t.Fatalf("%v: %q, %v", args, out, err)
	}
	return strings.TrimSpace(out)
}

func (f *fixture) invalid(args ...string) {
	f.t.Helper()
	out, err := f.call("", args...)
	var usage UsageError
	if !errors.As(err, &usage) || out != "" {
		f.t.Fatalf("%v: expected usage error only, got %q %v", args, out, err)
	}
}

func TestParsingAndHelp(t *testing.T) {
	f := setup(t)
	for name := range routes {
		out, err := f.call("", append(strings.Fields(name), "--help")...)
		if err != nil || !strings.Contains(out, "slimebot "+name) {
			t.Fatalf("%s: %q %v", name, out, err)
		}
	}
	for _, args := range []string{"run --format xml", "run --approval yes", "run --session a --continue", "run --approval read-only --sandbox danger-full-access", "config", "config get", "config set foo", "provider add p", "model add p m --context 0", "model list --unknown", "privacy status --json=false", "mcp add name --", "mcp add --transport sse x file:///tmp/a", "mcp add --transport http x http://localhost --header bad", "session list --limit 0", "session export id --format html", "session delete ../x", "usage --period 28d", "usage --by day", "--continue foo"} {
		f.invalid(strings.Fields(args)...)
	}
}

func TestConfigValidationTypesAndRedaction(t *testing.T) {
	f := setup(t)
	path := filepath.Join(f.home, "config.json")
	if got := f.json("config", "path"); !strings.Contains(got, "config.json") {
		t.Fatal(got)
	}
	if err := os.WriteFile(path, []byte(`{"metadata":9007199254740993,"providers":{"p":{"apiKey":"secret-value","headers":{"Custom":"secret-value"}}},"models":{"p:a/b.5":{"providerId":"p"}},"messagePlatforms":{"bot":{"auth":{"name":"secret-value"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"defaultModel": "p:a/b.5", "thinkingLevel": "high", "settings.language": "123", "settings.sandbox.mode": "workspace-write", "settings.sandbox.networkEnabled": "false", "settings.memory.charLimit": "42", "settings.sandbox.writableRoots": `["/tmp"]`, "settings.approvalMode": "auto"} {
		f.json("config", "set", key, value)
		got := f.json("config", "get", key)
		want := value
		if !json.Valid([]byte(value)) || key == "settings.language" {
			want = fmt.Sprintf("%q", value)
		}
		if got != want {
			t.Errorf("%s = %s want %s", key, got, want)
		}
	}
	for _, key := range []string{"providers", "providers.p.apiKey", "providers.p.headers.Custom", "messagePlatforms.bot.auth.name"} {
		if out := f.json("config", "get", key); strings.Contains(out, "secret-value") || !strings.Contains(out, hidden) {
			t.Fatal(out)
		}
		if out := f.json("config", "get", key, "--reveal"); !strings.Contains(out, "secret-value") {
			t.Fatal(out)
		}
	}
	if out := f.json("config", "get", "models.p:a/b.5.providerId"); out != `"p"` {
		t.Fatal(out)
	}
	f.json("config", "set", "models.p:a/b.5.contextSize", "4096")
	if got := f.json("config", "get", "models.p:a/b.5.contextSize"); got != "4096" {
		t.Fatal(got)
	}
	f.json("config", "unset", "models.p:a/b.5.contextSize")
	if out := f.json("config", "get", "metadata"); out != "9007199254740993" {
		t.Fatal(out)
	}
	before, _ := os.ReadFile(path)
	f.invalid("config", "set", "settings.memory.charLimit", "true")
	f.invalid("config", "set", "settings.sandbox.mode", "bad")
	f.invalid("config", "set", "settings.sandbox.writableRoots", "[3]")
	f.invalid("config", "set", "version", "2")
	f.invalid("config", "set", "thinkingLevel", "invalid")
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("failed validation changed config")
	}
	f.json("config", "unset", "settings.language")
	f.invalid("config", "get", "settings.language")
	f.json("config", "validate")
	for _, bad := range []string{"null", `{"settings":{"approvalMode":true}}`, `{"version":`, `{"mcpServers":{"broken":{"type":"sse"}}}`} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		f.invalid("config", "validate")
	}
}

func TestCatalogDiscoveryAndDefaults(t *testing.T) {
	f := setup(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-value" || r.URL.Path != "/v1/models" {
			t.Errorf("invalid discovery request %s", r.URL)
		}
		fmt.Fprint(w, `{"data":[{"id":"sample","context_length":2048},{"id":"second"}]}`)
	}))
	defer server.Close()
	if out := f.json("provider", "presets", "--search", "anthropic"); !strings.Contains(out, "anthropic") {
		t.Fatal(out)
	}
	f.json("provider", "add", "anthropic", "--api-key", "private-value")
	f.json("provider", "add", "local", "--api-key", "private-value", "--base-url", server.URL+"/v1", "--name", "Test provider")
	f.invalid("provider", "add", "local", "--api-key", "private-value", "--base-url", server.URL)
	if out := f.json("provider", "list"); strings.Contains(out, "private-value") || !strings.Contains(out, "Test provider") {
		t.Fatal(out)
	}
	if out := f.json("provider", "list", "--reveal"); !strings.Contains(out, "private-value") {
		t.Fatal(out)
	}
	f.json("model", "add", "local", "sample", "--context", "1024", "--name", "Original")
	for range 2 {
		f.json("provider", "discover", "local", "--add")
	}
	out := f.json("model", "list", "--provider", "local")
	if strings.Count(out, `"providerId"`) != 2 || !strings.Contains(out, "Original") || !strings.Contains(out, "1024") {
		t.Fatal(out)
	}
	for scope, key := range map[string]string{"default": "defaultModel", "platform": "settings.messagePlatform.defaultModel", "schedule": "settings.schedule.defaultModel"} {
		f.json("model", "use", "local:sample", "--scope", scope)
		if f.json("config", "get", key) != `"local:sample"` {
			t.Fatal(key)
		}
	}
	f.json("model", "remove", "local:sample")
	if f.json("config", "get", "defaultModel") != `""` {
		t.Fatal("stale default")
	}
	f.json("provider", "remove", "local")
	if out := f.json("model", "list"); out != "[]" {
		t.Fatal(out)
	}
}

func TestMCPCommandsAndProbe(t *testing.T) {
	f := setup(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "private-value" {
			t.Error("missing header")
		}
		fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"lookup","inputSchema":{"type":"object"}}]}}`)
	}))
	defer server.Close()
	f.json("mcp", "add", "--transport", "http", "remote", server.URL, "--header", "X-Key=private-value", "--header", "Accept=application/json", "--env", "ACCESS=private-value")
	if out := f.json("mcp", "get", "remote"); strings.Contains(out, "private-value") || !strings.Contains(out, "streamable_http") {
		t.Fatal(out)
	}
	if out := f.json("mcp", "tools", "remote"); !strings.Contains(out, "lookup") {
		t.Fatal(out)
	}
	if out, err := f.call("", "mcp", "add", "local", "--json", "--", "demo", "--json", "--secret", "private-value"); err != nil || !json.Valid([]byte(out)) {
		t.Fatal(err, out)
	}
	if out := f.json("mcp", "get", "local", "--reveal"); !strings.Contains(out, `["--json","--secret","private-value"]`) {
		t.Fatal(out)
	}
	f.json("mcp", "disable", "remote")
	if out := f.json("mcp", "list"); !strings.Contains(out, `"enabled":false`) || strings.Contains(out, "private-value") {
		t.Fatal(out)
	}
	f.json("mcp", "enable", "remote")
	f.json("mcp", "remove", "remote")
	f.invalid("mcp", "get", "remote")
}

func TestInstructionsSkillsPrivacyDoctor(t *testing.T) {
	f := setup(t)
	if _, err := f.call("my instructions", "instructions", "set"); err != nil {
		t.Fatal(err)
	}
	if got := f.json("instructions", "show"); got != `"my instructions"` {
		t.Fatal(got)
	}
	f.json("instructions", "set", "new instructions")
	root := filepath.Join(f.home, "skills", "alpha")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("---\nname: alpha\ndescription: Test skill\n---\nHello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.json("skill", "disable", "alpha")
	if out := f.json("skill", "list"); !strings.Contains(out, `"enabled":false`) {
		t.Fatal(out)
	}
	f.json("skill", "enable", "alpha")
	f.json("skill", "remove", "alpha")
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	f.invalid("skill", "remove", "..")
	f.json("privacy", "on")
	for _, mode := range []string{"rules", "strict", "smart"} {
		f.json("privacy", "mode", mode)
		if out := f.json("privacy", "status"); !strings.Contains(out, `"modelMode":"`+mode+`"`) {
			t.Fatal(out)
		}
	}
	if out := f.json("privacy", "status"); !strings.Contains(out, `"enabled":true`) {
		t.Fatal(out)
	}
	f.json("config", "set", "settings.privacy.words", `["PrivateWord"]`)
	if out := f.json("privacy", "preview", "PrivateWord"); strings.Contains(out, "PrivateWord") || !strings.Contains(out, "placeholder") {
		t.Fatal(out)
	}
	f.json("privacy", "off")
	out := f.json("doctor")
	for _, key := range strings.Fields("config provider defaultModel daemon service sandbox cua mcp storage") {
		if !strings.Contains(out, key) {
			t.Fatal(out)
		}
	}
	if _, err := os.Stat(filepath.Join(f.home, "storage", "data.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected database creation")
	}
}

func TestUsageReadOnly(t *testing.T) {
	f := setup(t)
	path := filepath.Join(f.home, "usage.db")
	t.Setenv("DB_PATH", path)
	if got := f.json("usage"); got != "[]" {
		t.Fatal(got)
	}
	db, err := repositories.NewSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.New(db)
	defer repo.Close()
	for i, days := range []int{0, 10} {
		if err := repo.RecordUsage(t.Context(), &domain.UsageRecord{ID: fmt.Sprint(i), RootSessionID: "s", Model: "m", WorkingDirectory: "work", CreatedAt: time.Now().AddDate(0, 0, -days), InputTokens: 100, CacheReadInputTokens: 25, TotalTokens: 120}); err != nil {
			t.Fatal(err)
		}
	}
	for _, group := range []string{"model", "session", "project"} {
		if out := f.json("usage", "--period", "all", "--by", group); !strings.Contains(out, `"totalTokens":240`) {
			t.Fatal(out)
		}
	}
	if out, err := f.call("", "usage", "--period=7d"); err != nil || !strings.Contains(out, "25.0%") || !strings.Contains(out, "120") {
		t.Fatal(out, err)
	}
}
