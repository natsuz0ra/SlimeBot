//go:build !windows

package cliapp

import (
	"os/exec"
	"syscall"
)

func detachLocalHostProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
