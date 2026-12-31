package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/signal"

	"slimebot/internal/app"
	"slimebot/internal/cliapp"
	"slimebot/internal/clicmd"
	"slimebot/internal/command"
	"slimebot/internal/logging"
	"slimebot/internal/runtime"
	"slimebot/internal/servicecontrol"
	"slimebot/internal/services/computer"
	"slimebot/internal/updater"
	buildversion "slimebot/internal/version"

	_ "slimebot/internal/tools"
)

func main() {
	info := buildversion.Info()
	if err := command.Execute(command.Options{
		Args:         os.Args[1:],
		RunCLI:       runCLI,
		Direct:       runDirect,
		RunDesktop:   runDesktop,
		RunDaemon:    runDaemon,
		RunLocalHost: runLocalHost,
		Service:      runService,
		RunACP:       runACP,
		Update:       runUpdate,
		CUA:          runCUA,
		Version: command.VersionInfo{
			Version: info.Version,
			Commit:  info.Commit,
			Date:    info.Date,
		},
	}); err != nil {
		var exitErr cliapp.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		var usage command.UsageError
		if errors.As(err, &usage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

// runACPApp is swappable in tests so stdout isolation can be asserted without
// booting the full application.
var runACPApp = app.RunACP

func runACP(args []string) error {
	protocol := os.Stdout
	os.Stdout = os.Stderr
	defer func() { os.Stdout = protocol }()
	_, cleanupLogs, _ := logging.Init(logging.Options{Mode: logging.ModeServer})
	defer cleanupLogs()
	return runACPApp(args, os.Stdin, protocol)
}

func runUpdate(args []string, stdout io.Writer) error {
	info := buildversion.Info()
	service := updater.NewService(updater.ServiceOptions{CurrentVersion: info.Version})
	return updater.RunCommand(context.Background(), args, stdout, service)
}

func runCUA(args []string, stdout io.Writer) error {
	if err := runtime.EnsureAndLoadEnv(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	service := computer.NewService()
	defer service.Close()
	return computer.RunCommand(ctx, args, stdout, service)
}

func runCLI() error {
	_, cleanupLogs, _ := logging.Init(logging.Options{Mode: logging.ModeCLI})
	defer cleanupLogs()

	if err := runtime.EnsureAndLoadEnv(); err != nil {
		logging.Error("env_bootstrap_failed", "err", err)
		return err
	}

	if err := cliapp.Run(); err != nil {
		logging.Error("cli_failed", "err", err)
		return err
	}
	return nil
}

func runDesktop() error {
	_, cleanupLogs, _ := logging.Init(logging.Options{Mode: logging.ModeServer})
	defer cleanupLogs()
	return app.RunDesktopHost(os.Stdin, os.Stdout)
}

func runDaemon() error {
	_, cleanupLogs, _ := logging.Init(logging.Options{Mode: logging.ModeServer})
	defer cleanupLogs()
	return app.RunDaemonFromEnv()
}

func runLocalHost() error {
	_, cleanupLogs, _ := logging.Init(logging.Options{Mode: logging.ModeServer})
	defer cleanupLogs()
	err := app.RunLocalHostFromEnv()
	if err != nil {
		logging.Error("local_host_failed", "err", err)
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "listen" {
			return cliapp.ExitError{Code: exitLocalHostListen}
		}
	}
	return err
}

// The desktop host client uses this status to distinguish listen failures.
const exitLocalHostListen = 73

func runService(args []string, stdout io.Writer) error {
	return servicecontrol.RunCommand(args, stdout, runDaemon)
}

func runDirect(args []string, stdout io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := clicmd.Execute(ctx, args, clicmd.Options{Stdout: stdout, Resume: cliapp.Resume})
	if ctx.Err() != nil {
		return cliapp.ExitError{Code: 130}
	}
	return err
}
