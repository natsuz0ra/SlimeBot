package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBuildSeatbeltNetworkOnlyProfileRejectsNetworkWithoutFileRestrictions(t *testing.T) {
	profile := buildSeatbeltNetworkOnlyProfile()

	if !strings.Contains(profile, "(allow default)") {
		t.Fatalf("network-only profile should allow default operations:\n%s", profile)
	}
	if !strings.Contains(profile, "(deny network*)") {
		t.Fatalf("network-only profile should deny network operations:\n%s", profile)
	}
	if strings.Contains(profile, "file-write") || strings.Contains(profile, "subpath") {
		t.Fatalf("network-only profile should not add workspace file restrictions:\n%s", profile)
	}
}

func TestBuildBubblewrapNetworkOnlyArgsUnsharesNetworkWithoutWorkspaceBindings(t *testing.T) {
	req := CommandRequest{CommandName: "curl", CommandArgs: []string{"https://example.com"}, Dir: "/tmp/work"}

	args := buildBubblewrapNetworkOnlyArgs(req)

	if !slices.Contains(args, "--unshare-net") {
		t.Fatalf("network-only args should unshare network: %#v", args)
	}
	if !containsSequence(args, "--bind", "/", "/") {
		t.Fatalf("network-only args should bind the host filesystem read-write: %#v", args)
	}
	if slices.Contains(args, "--ro-bind") {
		t.Fatalf("network-only args should not add read-only workspace restrictions: %#v", args)
	}
	if got := args[len(args)-3:]; !slices.Equal(got, []string{"--", "curl", "https://example.com"}) {
		t.Fatalf("command tail = %#v", got)
	}
}

func containsSequence(values []string, sequence ...string) bool {
	if len(sequence) == 0 || len(sequence) > len(values) {
		return false
	}
	for i := 0; i <= len(values)-len(sequence); i++ {
		if slices.Equal(values[i:i+len(sequence)], sequence) {
			return true
		}
	}
	return false
}

func TestRunCommandDangerFullAccessNetworkDisabledDoesNotUseBareHostCommand(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skipf("network-only sandbox is unsupported on %s", runtime.GOOS)
	}
	policy, err := NewPolicy(Config{
		Mode:    ModeDangerFullAccess,
		CWD:     t.TempDir(),
		Network: NetworkPolicy{Enabled: false},
	})
	if err != nil {
		t.Fatalf("new policy: %v", err)
	}

	origLookPath := lookPath
	origCommandContext := commandContext
	defer func() {
		lookPath = origLookPath
		commandContext = origCommandContext
	}()

	lookPath = func(file string) (string, error) {
		switch {
		case runtime.GOOS == "darwin" && file == "/usr/bin/sandbox-exec":
			return file, nil
		case runtime.GOOS == "linux" && file == "bwrap":
			return "/usr/bin/bwrap", nil
		default:
			return "", errors.New("unexpected executable lookup: " + file)
		}
	}
	commandContext = func(_ context.Context, name string, args ...string) *exec.Cmd {
		t.Helper()
		if name == "echo" {
			t.Fatalf("danger-full-access with disabled network used bare host command")
		}
		if runtime.GOOS == "darwin" && name != "/usr/bin/sandbox-exec" {
			t.Fatalf("darwin command = %q, want sandbox-exec", name)
		}
		if runtime.GOOS == "linux" && name != "/usr/bin/bwrap" {
			t.Fatalf("linux command = %q, want bwrap", name)
		}
		return exec.CommandContext(context.Background(), "true", args...)
	}

	_, err = RunCommand(context.Background(), policy, CommandRequest{
		CommandName: "echo",
		CommandArgs: []string{"ok"},
		Dir:         t.TempDir(),
	})
	if err != nil {
		t.Fatalf("run command: %v", err)
	}
}

func TestRunCommandWindowsHostFallback(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires Windows")
	}
	workingDir := t.TempDir()
	deniedDir := t.TempDir()
	req := CommandRequest{CommandName: "cmd.exe", CommandArgs: []string{"/d", "/c", "echo approved"}, Dir: workingDir}
	for _, mode := range []Mode{ModeReadOnly, ModeWorkspaceWrite, ModeDangerFullAccess} {
		t.Run(string(mode), func(t *testing.T) {
			policy, err := NewPolicy(Config{Mode: mode, CWD: workingDir, DenyPaths: []string{deniedDir}})
			if err != nil {
				t.Fatal(err)
			}
			if mode != ModeDangerFullAccess {
				if _, err := RunCommand(t.Context(), policy, req); err == nil || !strings.Contains(err.Error(), "explicit approval") {
					t.Fatalf("expected explicit approval error, got %v", err)
				}
				denied := req
				denied.Dir = deniedDir
				if _, err := RunCommand(WithEscalationGrant(t.Context()), policy, denied); err == nil || !strings.Contains(err.Error(), "read denied") {
					t.Fatalf("expected approved call to respect denied directories, got %v", err)
				}
			}
			ctx := t.Context()
			if mode != ModeDangerFullAccess {
				ctx = WithEscalationGrant(ctx)
			}
			result, err := RunCommand(ctx, policy, req)
			if err != nil || result.ExitCode != 0 || strings.TrimSpace(string(result.Stdout)) != "approved" {
				t.Fatalf("host execution failed: %+v, %v", result, err)
			}
		})
	}
}

func TestRunCommandCancelKillsChildProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix process-group test")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "should-not-exist")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		time.Sleep(120 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	result, err := RunCommand(ctx, nil, CommandRequest{
		CommandName: "sh",
		CommandArgs: []string{"-c", "sleep 0.6 && touch " + marker},
		Dir:         dir,
		Timeout:     5 * time.Second,
	})
	elapsed := time.Since(start)
	if err == nil && result.ExitCode == 0 {
		t.Fatalf("expected canceled command to fail or return non-zero exit code, got %+v (elapsed=%v)", result, elapsed)
	}
	if elapsed >= 550*time.Millisecond {
		t.Fatalf("canceled command took too long to terminate child process group: %v", elapsed)
	}
	// Wait past the original sleep duration to verify the child did not keep running.
	time.Sleep(700 * time.Millisecond)
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("child process continued executing after cancel and created %s", marker)
	}
}

func TestRunCommandDoesNotHangOnInheritedPipeAfterExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix pipe-inheritance test")
	}
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	defer func() {
		if raw, err := os.ReadFile(pidFile); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && pid > 0 {
				if proc, findErr := os.FindProcess(pid); findErr == nil {
					_ = proc.Kill()
				}
			}
		}
	}()

	start := time.Now()
	result, err := RunCommand(context.Background(), nil, CommandRequest{
		CommandName: "sh",
		CommandArgs: []string{"-c", "sleep 15 & echo $! > " + pidFile + "; echo done"},
		Dir:         dir,
		Timeout:     10 * time.Second,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected clean completion after WaitDelay, got err=%v (elapsed=%v)", err, elapsed)
	}
	if result.ExitCode != 0 {
		t.Fatalf("exit_code = %d, want 0", result.ExitCode)
	}
	if !strings.Contains(string(result.Stdout), "done") {
		t.Fatalf("stdout = %q, want to contain done", string(result.Stdout))
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("command hung waiting for leaked pipe descriptor: %v", elapsed)
	}
}
