package servicecontrol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"slimebot/internal/runtime"

	kservice "github.com/kardianos/service"
)

const (
	serviceName        = "slimebot"
	serviceDisplayName = "SlimeBot"
	serviceDescription = "SlimeBot background daemon"
)

type serviceBackend interface {
	Install() error
	Start() error
	Stop() error
	Restart() error
	Status() (string, error)
	Uninstall() error
}

func RunCommand(args []string, stdout io.Writer, runDaemon func() error) error {
	if len(args) > 0 && args[0] == "run" {
		switch {
		case len(args) == 1:
		case len(args) == 3 && args[1] == "--home" && filepath.IsAbs(args[2]):
			if err := os.Setenv("SLIMEBOT_HOME", args[2]); err != nil {
				return err
			}
		default:
			return errors.New("invalid service run arguments")
		}
		return runDaemon()
	}
	if len(args) != 1 {
		return errors.New("usage: slimebot service install|start|stop|restart|status|uninstall")
	}
	action := args[0]
	switch action {
	case "install", "start", "stop", "restart", "status", "uninstall":
	default:
		return fmt.Errorf("unknown service command %q", action)
	}
	service, err := newServiceBackend(serviceConfig())
	if err != nil {
		return err
	}
	return executeAction(service, action, stdout)
}

func executeAction(service serviceBackend, action string, stdout io.Writer) error {
	switch action {
	case "install":
		return service.Install()
	case "stop":
		return service.Stop()
	case "uninstall":
		return service.Uninstall()
	case "start", "restart":
		previous, _ := runtime.ReadDaemonState()
		var err error
		if action == "restart" {
			err = service.Restart()
		} else {
			if previous.PID != 0 {
				if status, _ := service.Status(); status == "running" {
					previous = runtime.DaemonState{}
				}
			}
			err = service.Start()
		}
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		state, status, err := waitForDaemon(ctx, previous)
		if err != nil {
			return err
		}
		printDaemonStatus(stdout, state, status)
	case "status":
		osStatus, err := status(service)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Service:", osStatus)
		state, err := runtime.ReadDaemonState()
		if err == nil {
			status, err := runtime.ProbeDaemon(context.Background(), state)
			if err == nil {
				printDaemonStatus(stdout, state, status)
				return nil
			}
		}
		fmt.Fprintln(stdout, "Daemon: unavailable")
	}
	return nil
}

func waitForDaemon(ctx context.Context, previous runtime.DaemonState) (runtime.DaemonState, runtime.DaemonStatus, error) {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		state, err := runtime.ReadDaemonState()
		if err == nil && state.Token != previous.Token {
			status, err := runtime.ProbeDaemon(ctx, state)
			if err == nil {
				return state, status, nil
			}
		}
		select {
		case <-ctx.Done():
			return runtime.DaemonState{}, runtime.DaemonStatus{}, fmt.Errorf("SlimeBot daemon did not become ready within 10 seconds. Check slimebot service status and the SlimeBot logs: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

func printDaemonStatus(w io.Writer, state runtime.DaemonState, status runtime.DaemonStatus) {
	fmt.Fprintf(w, "Daemon: running (PID %d, version %s)\nAddress: %s\nDatabase: %s\nMessaging platforms: %d connected / %d enabled\nActive scheduled tasks: %d\n",
		status.PID, status.Version, state.Address, status.DBPath, status.ConnectedPlatforms, status.EnabledPlatforms, status.ActiveScheduledTasks)
}

func serviceConfig() *kservice.Config {
	exe, _ := os.Executable()
	home, _ := os.UserHomeDir()
	args := []string{"service", "run"}
	if os.Getenv("SLIMEBOT_HOME") != "" {
		if path, err := filepath.Abs(runtime.SlimeBotHomeDir()); err == nil {
			args = append(args, "--home", path)
		}
	}
	return &kservice.Config{
		Name:             serviceName,
		DisplayName:      serviceDisplayName,
		Description:      serviceDescription,
		Arguments:        args,
		Executable:       exe,
		WorkingDirectory: home,
		Option: kservice.KeyValue{
			"Restart":     "on-failure",
			"UserService": true,
		},
	}
}

// Status reports the OS service state without probing the daemon or starting it.
func Status() (string, error) {
	backend, err := newServiceBackend(serviceConfig())
	if err != nil {
		return "", err
	}
	return status(backend)
}

func status(backend serviceBackend) (string, error) {
	state, err := backend.Status()
	if errors.Is(err, kservice.ErrNotInstalled) {
		return "not installed", nil
	}
	return state, err
}
