package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	sandboxpolicy "slimebot/internal/sandbox"
)

func TestExecConfiguredShell(t *testing.T) {
	const gitBash = `C:\Program Files\Git\bin\bash.exe`
	for _, tc := range []struct{ preferred, requested, name, flag string }{
		{gitBash, "auto", gitBash, "-lc"},
		{gitBash, "bash", gitBash, "-lc"},
		{gitBash, "powershell", "powershell", "-NoProfile"},
		{"pwsh.exe", "auto", "pwsh.exe", "-NoProfile"},
		{"CMD.EXE", "auto", "CMD.EXE", "/C"},
		{"/bin/zsh", "auto", "/bin/zsh", "-c"},
		{"unknown.exe", "auto", "powershell", "-NoProfile"},
	} {
		inv, err := buildExecInvocation("windows", execRunConfig{command: "echo ok", shell: tc.requested, defaultShell: tc.preferred})
		if err != nil || inv.commandName != tc.name || inv.commandArgs[0] != tc.flag {
			t.Fatalf("%+v: got %+v, %v", tc, inv, err)
		}
	}
}

func TestExecGitBashOnWindows(t *testing.T) {
	const path = `C:\Program Files\Git\bin\bash.exe`
	if _, err := os.Stat(path); runtime.GOOS != "windows" || err != nil {
		t.Skip("requires Git Bash on Windows")
	}
	ctx := WithTurnToolRuntime(context.Background(), TurnToolRuntime{DefaultShell: path})
	dir := t.TempDir()
	res, err := (&execTool{}).run(ctx, map[string]any{
		"command": "test -n \"$BASH_VERSION\" && pwd -W", "working_directory": dir, "description": "Verify Git Bash",
	})
	if err != nil {
		t.Fatal(err)
	}
	out := parseExecOutput(t, res.Output)
	if out.Shell != "bash" || out.ExitCode != 0 || !strings.EqualFold(filepath.Clean(strings.TrimSpace(out.Stdout)), filepath.Clean(dir)) {
		t.Fatalf("unexpected Git Bash result: %+v", out)
	}
}

func TestBuildExecInvocationRequiresCommand(t *testing.T) {
	_, err := buildExecInvocation("linux", execRunConfig{command: "", shell: "auto"})
	if err == nil {
		t.Fatal("expected error when command is empty")
	}
	if !strings.Contains(err.Error(), "command is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBuildExecInvocationRejectsInvalidShell(t *testing.T) {
	_, err := buildExecInvocation("linux", execRunConfig{command: "echo ok", shell: "fish"})
	if err == nil {
		t.Fatal("expected invalid shell error")
	}
	if !strings.Contains(err.Error(), "invalid shell") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBuildExecInvocationAutoShellLinux(t *testing.T) {
	orig := execLookPath
	t.Cleanup(func() { execLookPath = orig })
	execLookPath = func(file string) (string, error) {
		if file == "bash" {
			return "/bin/bash", nil
		}
		return "", errors.New("not found")
	}

	inv, err := buildExecInvocation("linux", execRunConfig{command: "echo ok", shell: "auto"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inv.commandName != "bash" {
		t.Fatalf("expected bash for linux auto shell, got %s", inv.commandName)
	}
	if len(inv.commandArgs) != 2 || inv.commandArgs[0] != "-lc" {
		t.Fatalf("unexpected args: %#v", inv.commandArgs)
	}
}

func TestBuildExecInvocationAutoShellWindows(t *testing.T) {
	inv, err := buildExecInvocation("windows", execRunConfig{command: "echo ok", shell: "auto"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inv.commandName != "powershell" {
		t.Fatalf("expected powershell for windows auto shell, got %s", inv.commandName)
	}
	if len(inv.commandArgs) < 4 || inv.commandArgs[2] != "-Command" {
		t.Fatalf("unexpected args: %#v", inv.commandArgs)
	}
}

func TestResolveTimeoutMsDefaultAndClamp(t *testing.T) {
	if got := resolveTimeoutMs(""); got != 30000 {
		t.Fatalf("expected default 30000, got %d", got)
	}
	if got := resolveTimeoutMs("700000"); got != 600000 {
		t.Fatalf("expected clamp to 600000, got %d", got)
	}
	if got := resolveTimeoutMs("1"); got != 1 {
		t.Fatalf("expected parsed timeout 1, got %d", got)
	}
}

func TestParseExecRunConfigRequiresDescription(t *testing.T) {
	_, err := parseExecRunConfig(map[string]any{
		"command": "go version",
	})
	if err == nil {
		t.Fatal("expected missing description error")
	}
	if !strings.Contains(err.Error(), "description or reason is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseExecRunConfigAcceptsReasonAsAuditDescription(t *testing.T) {
	cfg, err := parseExecRunConfig(map[string]any{
		"command": "go version",
		"reason":  "Check the installed Go toolchain",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.description != "Check the installed Go toolchain" {
		t.Fatalf("description should fall back to reason, got %q", cfg.description)
	}
}

func TestParseExecRunConfigSandboxPermissionsDefaultAndValidation(t *testing.T) {
	cfg, err := parseExecRunConfig(map[string]any{
		"command":     "go version",
		"description": "Check Go version",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.sandboxPermissions != "default" {
		t.Fatalf("expected default sandbox permissions, got %q", cfg.sandboxPermissions)
	}

	for _, permissions := range []string{"required_approval", "require_approval", " REQUIRE_ESCALATED "} {
		if got := NormalizeSandboxPermissions(permissions); got != "required_approval" {
			t.Errorf("NormalizeSandboxPermissions(%q) = %q, want required_approval", permissions, got)
		}
		cfg, err := parseExecRunConfig(map[string]any{
			"command":             "go version",
			"description":         "Check Go version",
			"sandbox_permissions": permissions,
		})
		if err != nil || cfg.sandboxPermissions != "required_approval" {
			t.Errorf("sandbox_permissions %q parsed as %q, error: %v", permissions, cfg.sandboxPermissions, err)
		}
	}

	_, err = parseExecRunConfig(map[string]any{
		"command":             "go version",
		"description":         "Check Go version",
		"sandbox_permissions": "full_access",
	})
	if err == nil || !strings.Contains(err.Error(), "sandbox_permissions") {
		t.Fatalf("expected sandbox_permissions validation error, got %v", err)
	}
}

func TestValidateWorkingDirectoryRejectsMissing(t *testing.T) {
	_, err := validateWorkingDirectory(filepath.Join(t.TempDir(), "missing"))
	if err == nil {
		t.Fatal("expected missing directory error")
	}
}

func TestValidateWorkingDirectoryRejectsFile(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "x.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	_, err := validateWorkingDirectory(f)
	if err == nil {
		t.Fatal("expected file path rejection")
	}
}

func TestCommandSafetyRejectsInteractive(t *testing.T) {
	if err := validateCommandSafety("Read-Host 'x'"); err == nil {
		t.Fatal("expected interactive command rejection")
	}
	if err := validateCommandSafety("git rebase -i HEAD~1"); err == nil {
		t.Fatal("expected interactive git rejection")
	}
}

func TestCommandSafetyRejectsDestructive(t *testing.T) {
	if err := validateCommandSafety("rm -rf /"); err == nil {
		t.Fatal("expected dangerous rm rejection")
	}
	if err := validateCommandSafety("git reset --hard && git clean -fd"); err == nil {
		t.Fatal("expected destructive git rejection")
	}
}

func TestCommandSafetyAllowsNormalCommand(t *testing.T) {
	if err := validateCommandSafety("go version"); err != nil {
		t.Fatalf("expected command to be allowed, got %v", err)
	}
}

func TestFormatExecErrorNotFound(t *testing.T) {
	err := &exec.Error{Name: "no-such-binary", Err: exec.ErrNotFound}
	formatted := formatExecError(err)
	if !strings.Contains(strings.ToLower(formatted.Error()), "not found") {
		t.Fatalf("unexpected formatted error: %s", formatted)
	}
}

func TestExecRunReturnsStructuredOutput(t *testing.T) {
	e := &execTool{}
	res, err := e.run(context.Background(), map[string]any{
		"command":     "go version",
		"description": "Check Go version",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Error != "" {
		t.Fatalf("expected empty tool error, got: %s", res.Error)
	}
	out := parseExecOutput(t, res.Output)
	if out.ExitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", out.ExitCode)
	}
	if strings.TrimSpace(out.Stdout) == "" && strings.TrimSpace(out.Stderr) == "" {
		t.Fatal("expected stdout/stderr content")
	}
	if out.DurationMs <= 0 {
		t.Fatalf("expected duration_ms > 0, got %d", out.DurationMs)
	}
	if out.Shell == "" {
		t.Fatal("expected shell to be set")
	}
	if out.WorkingDirectory == "" {
		t.Fatal("expected working_directory to be set")
	}
}

func TestExecRunTimeoutProducesStructuredFlag(t *testing.T) {
	e := &execTool{}
	command := "sleep 2"
	if runtime.GOOS == "windows" {
		command = "Start-Sleep -Seconds 2"
	}
	res, err := e.run(context.Background(), map[string]any{
		"command":     command,
		"description": "Verify timeout handling",
		"timeout_ms":  "50",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Error != "" {
		t.Fatalf("expected no tool-level error, got: %s", res.Error)
	}
	out := parseExecOutput(t, res.Output)
	if !out.TimedOut {
		t.Fatal("expected timed_out=true")
	}
	if out.ExitCode != -1 {
		t.Fatalf("expected timeout exit code -1, got %d", out.ExitCode)
	}
}

func TestExecRunBackgroundRegistersManagedProcess(t *testing.T) {
	e := &execTool{}
	manager := NewProcessManager()
	ctx := WithProcessManager(context.Background(), manager)
	command := "sleep 1"
	if runtime.GOOS == "windows" {
		command = "Start-Sleep -Seconds 1"
	}
	res, err := e.run(ctx, map[string]any{
		"command":     command,
		"description": "Start managed background process",
		"background":  "true",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := parseExecOutput(t, res.Output)
	if !out.Background || out.ProcessID == "" {
		t.Fatalf("expected background process id, got %+v", out)
	}
	if item, ok := manager.Get(out.ProcessID); !ok || item.Status != "running" {
		t.Fatalf("expected running managed process, got ok=%t item=%+v", ok, item)
	}
	if _, ok := manager.Stop(out.ProcessID); !ok {
		t.Fatalf("expected process to stop: %s", out.ProcessID)
	}
}

func TestExecRunWindowsHostFallbackRequiresAndPreservesApproval(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires Windows")
	}
	for _, mode := range []sandboxpolicy.Mode{sandboxpolicy.ModeReadOnly, sandboxpolicy.ModeWorkspaceWrite, sandboxpolicy.ModeDangerFullAccess} {
		t.Run(string(mode), func(t *testing.T) {
			dir := t.TempDir()
			policy, err := sandboxpolicy.NewPolicy(sandboxpolicy.Config{Mode: mode, CWD: dir})
			if err != nil {
				t.Fatal(err)
			}
			manager := NewProcessManager()
			ctx := WithProcessManager(sandboxpolicy.WithPolicy(t.Context(), policy), manager)
			args := map[string]any{"command": "echo approved", "shell": "cmd", "description": "Verify fallback", "working_directory": dir}
			tool := &execTool{}
			if _, err := tool.run(ctx, args); err == nil || !strings.Contains(err.Error(), "requires approval") {
				t.Fatalf("expected approval error, got %v", err)
			}
			approved := sandboxpolicy.WithEscalationGrant(ctx)
			res, err := tool.run(approved, args)
			if err != nil {
				t.Fatal(err)
			}
			out := parseExecOutput(t, res.Output)
			if out.SandboxMode != "windows-host-approved" || out.ExitCode != 0 || strings.TrimSpace(out.Stdout) != "approved" {
				t.Fatalf("unexpected command output: %+v", out)
			}
			args["background"] = true
			res, err = tool.run(approved, args)
			if err != nil {
				t.Fatal(err)
			}
			out = parseExecOutput(t, res.Output)
			if !out.Background || out.SandboxMode != "windows-host-approved" {
				t.Fatalf("unexpected background payload: %+v", out)
			}
			manager.mu.Lock()
			spec := manager.specs[out.ProcessID]
			manager.mu.Unlock()
			if spec.SandboxMode != string(sandboxpolicy.ModeDangerFullAccess) || len(spec.WritableRoots) != 0 {
				t.Fatalf("managed host process should be treated as having unrestricted writes: %+v", spec)
			}
			result, done, err := manager.Wait(t.Context(), out.ProcessID, 5*time.Second)
			if err != nil || !done || result.Error != "" || result.ExitCode != 0 || strings.TrimSpace(result.Stdout) != "approved" {
				t.Fatalf("background execution lost approval: %+v, done=%v, err=%v", result, done, err)
			}
		})
	}
}

func TestExecRunDangerousCommandReturnsToolError(t *testing.T) {
	e := &execTool{}
	res, err := e.run(context.Background(), map[string]any{
		"command":     "rm -rf /",
		"description": "Verify dangerous command rejection",
	})
	if err == nil {
		t.Fatal("expected tool error for dangerous command")
	}
	if res != nil {
		t.Fatal("expected nil result when validation fails")
	}
}

func TestTrimOutputReportsTruncation(t *testing.T) {
	data := []byte(strings.Repeat("a", 70*1024))
	trimmed, truncated := trimOutput(data)
	if !truncated {
		t.Fatal("expected truncation=true")
	}
	if len(trimmed) == 0 || len(trimmed) >= len(data) {
		t.Fatalf("unexpected trimmed length: %d", len(trimmed))
	}
}

func TestEncodeExecOutputJSON(t *testing.T) {
	payload := execOutputPayload{
		Stdout:           "ok",
		Stderr:           "",
		ExitCode:         0,
		TimedOut:         false,
		Truncated:        false,
		Shell:            "bash",
		WorkingDirectory: "/tmp",
		DurationMs:       12,
	}
	encoded, err := encodeExecOutput(payload)
	if err != nil {
		t.Fatalf("encode output: %v", err)
	}
	parsed := parseExecOutput(t, encoded)
	if parsed.Stdout != "ok" || parsed.Shell != "bash" || parsed.DurationMs != 12 {
		t.Fatalf("unexpected parsed payload: %+v", parsed)
	}
}

func TestBuildExecInvocationBashFallbackToSh(t *testing.T) {
	orig := execLookPath
	t.Cleanup(func() { execLookPath = orig })
	execLookPath = func(file string) (string, error) {
		if file == "bash" {
			return "", errors.New("not found")
		}
		if file == "sh" {
			return "/bin/sh", nil
		}
		return "", errors.New("not found")
	}
	inv, err := buildExecInvocation("linux", execRunConfig{command: "echo ok", shell: "auto"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inv.commandName != "sh" {
		t.Fatalf("expected sh fallback, got %s", inv.commandName)
	}
}

func TestResolveWorkingDirectoryUsesCurrentWhenEmpty(t *testing.T) {
	cwd, err := resolveWorkingDirectory("")
	if err != nil {
		t.Fatalf("resolve working directory: %v", err)
	}
	if cwd == "" {
		t.Fatal("expected non-empty cwd")
	}
}

func TestResolveWorkingDirectoryUsesSessionDirectory(t *testing.T) {
	dir := t.TempDir()
	ctx := sandboxpolicy.WithWorkingDirectory(context.Background(), dir)
	got, err := resolveWorkingDirectory("", ctx)
	if err != nil || got != dir {
		t.Fatalf("working directory=%q err=%v", got, err)
	}
}

func TestExecRunUsesProvidedWorkingDirectory(t *testing.T) {
	e := &execTool{}
	dir := t.TempDir()
	res, err := e.run(context.Background(), map[string]any{
		"command":           "go version",
		"description":       "Verify custom working directory",
		"working_directory": dir,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Error != "" {
		t.Fatalf("unexpected tool-level error: %s", res.Error)
	}
	out := parseExecOutput(t, res.Output)
	if out.WorkingDirectory != dir {
		t.Fatalf("expected working directory %s, got %s", dir, out.WorkingDirectory)
	}
}

func parseExecOutput(t *testing.T, raw string) execOutputPayload {
	t.Helper()
	var out execOutputPayload
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("invalid exec output json: %v\nraw: %s", err, raw)
	}
	return out
}

func TestResolveTimeoutMsInvalidFallsBackDefault(t *testing.T) {
	if got := resolveTimeoutMs("abc"); got != 30000 {
		t.Fatalf("expected default timeout for invalid input, got %d", got)
	}
}

func TestRunDurationIsMeasured(t *testing.T) {
	e := &execTool{}
	start := time.Now()
	res, err := e.run(context.Background(), map[string]any{
		"command":     "go version",
		"description": "Measure command duration",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := parseExecOutput(t, res.Output)
	if out.DurationMs < 0 {
		t.Fatalf("duration should be >= 0, got %d", out.DurationMs)
	}
	if time.Since(start).Milliseconds()+100 < out.DurationMs {
		t.Fatalf("duration_ms seems unrealistic: %d", out.DurationMs)
	}
}
