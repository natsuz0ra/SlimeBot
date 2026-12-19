package computer

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type macDriverStarter struct {
	command func(context.Context, string, ...string) *exec.Cmd
}

func (s *macDriverStarter) ensureRunning(ctx context.Context, binary binaryInfo, config Config) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	ready, starting, err := s.status(ctx, binary.Path)
	if err != nil || ready {
		return err
	}
	if !starting {
		// Launch the signed bundle with LaunchServices so macOS attributes the
		// requests to CuaDriver. Its serve gate checks the saved grants and
		// guides the user through only the permissions that are missing.
		app := filepath.Dir(filepath.Dir(filepath.Dir(binary.Path)))
		telemetry := "CUA_DRIVER_RS_TELEMETRY_ENABLED=0"
		if config.Telemetry {
			telemetry = "CUA_DRIVER_RS_TELEMETRY_ENABLED=1"
		}
		args := []string{"-g", "-n", "--env", telemetry, app, "--args", "serve"}
		if config.NoOverlay {
			args = append(args, "--no-overlay")
		}
		cmd := s.command(ctx, "/usr/bin/open", args...)
		cmd.Env = driverEnv(config.Telemetry)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("open CuaDriver.app: %w %s", err, strings.TrimSpace(string(out)))
		}
	}

	// The upstream daemon listens before it waits for the user to grant TCC
	// access. Wait for the socket so the next MCP call can reuse this launch.
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for CuaDriver.app: %w", ctx.Err())
		case <-ticker.C:
			if ready, _, err := s.status(ctx, binary.Path); err != nil || ready {
				return err
			}
		}
	}
}

func (s *macDriverStarter) status(ctx context.Context, binary string) (ready, starting bool, err error) {
	cmd := s.command(ctx, binary, "status")
	cmd.Env = driverEnv(false)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return true, false, nil
	}
	if ctx.Err() != nil {
		return false, false, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, strings.Contains(string(out), "Cua Driver daemon is starting"), nil
	}
	return false, false, fmt.Errorf("check CuaDriver status: %w", err)
}
