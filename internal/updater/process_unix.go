//go:build darwin || linux

package updater

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
)

func startDetachedHelper(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

func installWindowsApp(context.Context, string, string, int) error {
	return errors.New("Windows installer unavailable on this platform")
}
