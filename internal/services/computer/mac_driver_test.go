package computer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestMacDriverReusesRunningOrStartingDaemon(t *testing.T) {
	for _, initial := range []string{"running", "starting"} {
		t.Run(initial, func(t *testing.T) {
			binary := binaryInfo{Path: filepath.Join(t.TempDir(), "CuaDriver.app", "Contents", "MacOS", "cua-driver")}
			calls := 0
			starter := macDriverStarter{command: func(ctx context.Context, name string, args ...string) *exec.Cmd {
				if name != binary.Path || !slices.Equal(args, []string{"status"}) {
					t.Fatalf("driver already %s but ran %s %v", initial, name, args)
				}
				calls++
				if calls == 1 {
					return macDriverFixture(ctx, initial)
				}
				return macDriverFixture(ctx, "running")
			}}
			if err := starter.ensureRunning(t.Context(), binary, DefaultConfig()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMacDriverLaunchesExactManagedAppOnce(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "folder with spaces", "CuaDriver.app")
	binary := binaryInfo{Path: filepath.Join(bundle, "Contents", "MacOS", "cua-driver")}
	var launches int
	starter := macDriverStarter{command: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		switch name {
		case binary.Path:
			if launches == 0 {
				return macDriverFixture(ctx, "stopped")
			}
			return macDriverFixture(ctx, "running")
		case "/usr/bin/open":
			want := []string{"-g", "-n", "--env", "CUA_DRIVER_RS_TELEMETRY_ENABLED=0", bundle, "--args", "serve", "--no-overlay"}
			if !slices.Equal(args, want) {
				t.Fatalf("LaunchServices arguments: %v, want %v", args, want)
			}
			launches++
			return macDriverFixture(ctx, "running")
		default:
			t.Fatalf("unexpected command %s %v", name, args)
			return nil
		}
	}}
	for range 2 {
		if err := starter.ensureRunning(t.Context(), binary, DefaultConfig()); err != nil {
			t.Fatal(err)
		}
	}
	if launches != 1 {
		t.Fatalf("launched %d times", launches)
	}
}

func macDriverFixture(ctx context.Context, mode string) *exec.Cmd {
	return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMacDriverFixtureProcess$", "--", mode)
}

func TestMacDriverFixtureProcess(t *testing.T) {
	idx := slices.Index(os.Args, "--")
	if idx < 0 {
		return
	}
	switch os.Args[idx+1] {
	case "running":
		os.Exit(0)
	case "starting":
		fmt.Fprintln(os.Stderr, "Cua Driver daemon is starting")
		os.Exit(1)
	case "stopped":
		os.Exit(1)
	default:
		os.Exit(2)
	}
}
