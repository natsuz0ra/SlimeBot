package command

import (
	"fmt"
	"io"
	"os"
	"strings"
)

type VersionInfo struct {
	Version string
	Commit  string
	Date    string
}

type Options struct {
	Args         []string
	Stdout       io.Writer
	RunCLI       func() error
	RunDesktop   func() error
	RunDaemon    func() error
	RunLocalHost func() error
	Service      func(args []string, stdout io.Writer) error
	RunACP       func(args []string) error
	Update       func(args []string, stdout io.Writer) error
	Computer     func(args []string, stdout io.Writer) error
	Version      VersionInfo
}

func Execute(opts Options) error {
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}

	args := opts.Args
	if len(args) == 0 {
		return call("cli", opts.RunCLI)
	}

	switch args[0] {
	case "cli":
		return call("cli", opts.RunCLI)
	case "desktop-host":
		return call("desktop-host", opts.RunDesktop)
	case "daemon":
		return call("daemon", opts.RunDaemon)
	case "local-host":
		return call("local-host", opts.RunLocalHost)
	case "service":
		if opts.Service == nil {
			return fmt.Errorf("service controller is not configured")
		}
		return opts.Service(args[1:], stdout)
	case "acp":
		if opts.RunACP == nil {
			return fmt.Errorf("ACP command is not configured")
		}
		return opts.RunACP(args[1:])
	case "update":
		return executeUpdate(args[1:], stdout, opts.Update)
	case "computer":
		if opts.Computer == nil {
			return fmt.Errorf("computer controller is not configured")
		}
		return opts.Computer(args[1:], stdout)
	case "version":
		printVersion(stdout, opts.Version)
		return nil
	case "help", "--help", "-h":
		printHelp(stdout)
		return nil
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], HelpText())
	}
}

func executeUpdate(args []string, stdout io.Writer, update func([]string, io.Writer) error) error {
	if update == nil {
		return fmt.Errorf("update controller is not configured")
	}
	return update(args, stdout)
}

func call(name string, fn func() error) error {
	if fn == nil {
		return fmt.Errorf("%s runner is not configured", name)
	}
	return fn()
}

func printVersion(w io.Writer, v VersionInfo) {
	version := strings.TrimSpace(v.Version)
	if version == "" {
		version = "dev"
	}
	commit := strings.TrimSpace(v.Commit)
	if commit == "" {
		commit = "unknown"
	}
	date := strings.TrimSpace(v.Date)
	if date == "" {
		date = "unknown"
	}
	_, _ = fmt.Fprintf(w, "slimebot %s\ncommit: %s\nbuilt: %s\n", version, commit, date)
}

func printHelp(w io.Writer) {
	_, _ = fmt.Fprint(w, HelpText())
}

func HelpText() string {
	return `Usage:
  slimebot                          Start the CLI TUI
  slimebot acp                      Start the ACP agent over stdio
  slimebot daemon                   Run the background daemon in the foreground
  slimebot service install          Register the background service
  slimebot service start            Start the background service and wait for readiness
  slimebot service stop             Stop the background service
  slimebot service restart          Restart the background service and wait for readiness
  slimebot service status           Show service and daemon status
  slimebot service uninstall        Remove the background service
  slimebot update --check           Check for updates
  slimebot update                   Update to the latest release
  slimebot update --version vX.Y.Z  Update to a specific release
  slimebot computer status [--refresh]         Show cua-driver status
  slimebot computer install [--version X.Y.Z] Install cua-driver
  slimebot computer update                     Update cua-driver
  slimebot computer uninstall                  Uninstall the managed cua-driver
  slimebot computer doctor                     Diagnose desktop permissions and MCP
  slimebot version                  Show version information
  slimebot help                     Show this help
`
}
