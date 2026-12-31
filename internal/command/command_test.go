package command

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestExecuteDefaultsToCLI(t *testing.T) {
	var called []string

	err := Execute(Options{
		Args: []string{},
		RunCLI: func() error {
			called = append(called, "cli")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if got := strings.Join(called, ","); got != "cli" {
		t.Fatalf("expected default command to run CLI, got %q", got)
	}
}

func TestExecuteVersionAndHelp(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "version", args: []string{"version"}, want: "1.2.3"},
		{name: "help", args: []string{"help"}, want: "slimebot acp"},
		{name: "dash help", args: []string{"--help"}, want: "slimebot acp"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout bytes.Buffer
			err := Execute(Options{
				Args:   tt.args,
				RunCLI: func() error { return errors.New("cli should not run") },

				Stdout: &stdout,
				Version: VersionInfo{
					Version: "1.2.3",
					Commit:  "abc123",
					Date:    "2026-05-17",
				},
			})
			if err != nil {
				t.Fatalf("Execute failed: %v", err)
			}
			if !strings.Contains(stdout.String(), tt.want) {
				t.Fatalf("expected output to contain %q, got %q", tt.want, stdout.String())
			}
		})
	}
}

func TestHelpOmitsUpdateYesFlag(t *testing.T) {
	help := HelpText()
	if strings.Contains(help, "update --yes") {
		t.Fatalf("help should not mention update --yes:\n%s", help)
	}
	if !strings.Contains(help, "slimebot update") || !strings.Contains(help, "Update to the latest release") {
		t.Fatalf("help should show bare update command:\n%s", help)
	}
}

func TestHelpOmitsExplicitCLICommandAndDescribesVersionUpdate(t *testing.T) {
	help := HelpText()
	if strings.Contains(help, "slimebot cli") {
		t.Fatalf("help should not mention explicit cli command:\n%s", help)
	}
	if !strings.Contains(help, "slimebot update --version vX.Y.Z  Update to a specific release") {
		t.Fatalf("help should describe version update command:\n%s", help)
	}
}

func TestExecuteRoutesUpdateCommand(t *testing.T) {
	var calledArgs []string
	var stdout bytes.Buffer
	err := Execute(Options{
		Args:   []string{"update", "--check"},
		RunCLI: func() error { return errors.New("cli should not run") },

		Stdout: &stdout,
		Update: func(args []string, w io.Writer) error {
			calledArgs = append(calledArgs, args...)
			_, _ = w.Write([]byte("update ok\n"))
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if got := strings.Join(calledArgs, ","); got != "--check" {
		t.Fatalf("update args = %q, want --check", got)
	}
	if !strings.Contains(stdout.String(), "update ok") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestExecuteRoutesACPCommand(t *testing.T) {
	var calledArgs []string
	err := Execute(Options{
		Args:   []string{"acp", "--model", "model-1", "--approval-mode", "auto"},
		RunCLI: func() error { return errors.New("cli should not run") },

		RunACP: func(args []string) error {
			calledArgs = append(calledArgs, args...)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if got := strings.Join(calledArgs, ","); got != "--model,model-1,--approval-mode,auto" {
		t.Fatalf("ACP args = %q", got)
	}
}

func TestExecuteACPRequiresConfiguredHandler(t *testing.T) {
	err := Execute(Options{
		Args:   []string{"acp"},
		RunCLI: func() error { return errors.New("cli should not run") },
	})
	if err == nil || !strings.Contains(err.Error(), "ACP command is not configured") {
		t.Fatalf("expected missing ACP handler error, got %v", err)
	}
}

func TestHelpListsACPCommand(t *testing.T) {
	if !strings.Contains(HelpText(), "slimebot acp") {
		t.Fatalf("help should list the ACP command:\n%s", HelpText())
	}
}

func TestExecuteRejectsUnknownCommand(t *testing.T) {
	tests := []string{"wat", "server"}
	for _, command := range tests {
		t.Run(command, func(t *testing.T) {
			err := Execute(Options{
				Args:   []string{command},
				RunCLI: func() error { return nil },
			})
			if err == nil {
				t.Fatal("expected unknown command to fail")
			}
			if !strings.Contains(err.Error(), "unknown command") {
				t.Fatalf("expected unknown command error, got %v", err)
			}
		})
	}
}

func TestExecuteRoutesDesktopHost(t *testing.T) {
	called := false
	if err := Execute(Options{Args: []string{"desktop-host"}, RunDesktop: func() error {
		called = true
		return nil
	}}); err != nil || !called {
		t.Fatalf("desktop host called = %v, error = %v", called, err)
	}
}

func TestExecuteRoutesDaemonAndService(t *testing.T) {
	var calls []string
	opts := Options{
		RunDaemon: func() error {
			calls = append(calls, "daemon")
			return nil
		},
		Service: func(args []string, _ io.Writer) error {
			calls = append(calls, args...)
			return nil
		},
	}
	opts.Args = []string{"daemon"}
	if err := Execute(opts); err != nil {
		t.Fatal(err)
	}
	opts.Args = []string{"service", "restart"}
	if err := Execute(opts); err != nil {
		t.Fatal(err)
	}
	if want := "daemon,restart"; strings.Join(calls, ",") != want {
		t.Fatalf("calls = %v, want %q", calls, want)
	}
	if strings.Contains(HelpText(), "service run") {
		t.Fatal("service run is an internal command")
	}
}

func TestDirectCommandsPreserveArgumentsAndWriter(t *testing.T) {
	for _, name := range strings.Fields("run -p --print --resume --continue config provider model mcp doctor session skill instructions usage privacy") {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			err := Execute(Options{Args: []string{name, "--json"}, Stdout: &out, Direct: func(args []string, w io.Writer) error {
				_, err := io.WriteString(w, strings.Join(args, " "))
				return err
			}})
			if err != nil || out.String() != name+" --json" {
				t.Fatalf("%q, %v", out.String(), err)
			}
		})
	}
}
