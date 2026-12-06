//go:build !windows

package runtime

import (
	"os/exec"
	"syscall"
)

func detachLocalHostProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
