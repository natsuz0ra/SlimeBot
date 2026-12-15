//go:build windows

package updater

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	sbruntime "slimebot/internal/runtime"

	"golang.org/x/sys/windows"
)

func startDetachedHelper(cmd *exec.Cmd) error {
	// A running Windows image cannot be replaced, even by the NSIS installer.
	exe, err := copyHelperExecutable(cmd.Path)
	if err != nil {
		return err
	}
	cmd.Path, cmd.Args[0], cmd.Dir = exe, exe, filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(exe)
		return err
	}
	// The temporary executable can only be removed after the helper exits.
	if systemDir, err := windows.GetSystemDirectory(); err == nil {
		cleanup := exec.Command(filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe"),
			"-NoProfile", "-NonInteractive", "-Command",
			"Wait-Process -Id "+strconv.Itoa(cmd.Process.Pid)+" -ErrorAction SilentlyContinue; Remove-Item -LiteralPath $env:SLIMEBOT_HELPER_COPY")
		cleanup.Env = append(os.Environ(), "SLIMEBOT_HELPER_COPY="+exe)
		cleanup.Dir, cleanup.SysProcAttr = cmd.Dir, cmd.SysProcAttr
		if cleanup.Start() == nil {
			_ = cleanup.Process.Release()
		}
	}
	return cmd.Process.Release()
}

func windowsInstallerCommand(ctx context.Context, installer, destination string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, installer)
	// NSIS consumes everything after /D= verbatim, including spaces.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: syscall.EscapeArg(installer) + " /S /D=" + destination}
	return cmd
}

func installWindowsApp(ctx context.Context, installer, destination string, parentPID int) error {
	// Ink runs through a shared host that exits after the last CLI lease expires.
	deadline := time.NewTimer(2 * time.Minute)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for sbruntime.IsPIDAlive(parentPID) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("SlimeBot is still running. Close all SlimeBot windows and try again")
		case <-tick.C:
		}
	}
	return windowsInstallerCommand(ctx, installer, destination).Run()
}
