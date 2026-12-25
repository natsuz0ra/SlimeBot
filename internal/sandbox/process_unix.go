//go:build !windows

package sandbox

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const commandWaitDelay = 2 * time.Second

// configureCommandTermination isolates each command in its own process group so
// cancellation and timeouts terminate child processes too, and bounds pipe drain
// time after exit or cancellation so leaked file descriptors never hang forever.
func configureCommandTermination(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	} else {
		attr := *cmd.SysProcAttr
		attr.Setpgid = true
		cmd.SysProcAttr = &attr
	}
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = commandWaitDelay
	}
	if cmd.Cancel != nil {
		cmd.Cancel = func() error {
			if cmd.Process == nil || cmd.Process.Pid <= 0 {
				return nil
			}
			err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if err == nil {
				return nil
			}
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return cmd.Process.Kill()
		}
	}
}
