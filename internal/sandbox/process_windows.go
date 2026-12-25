//go:build windows

package sandbox

import (
	"context"
	"os/exec"
	"strconv"
	"time"

	sbruntime "slimebot/internal/runtime"
)

const commandWaitDelay = 2 * time.Second

// configureCommandTermination terminates the entire process tree on Windows
// cancellation/timeout and bounds pipe drain time so inherited handles never hang.
func configureCommandTermination(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = commandWaitDelay
	}
	if cmd.Cancel != nil {
		cmd.Cancel = func() error {
			if cmd.Process == nil || cmd.Process.Pid <= 0 {
				return nil
			}
			killCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			killCmd := exec.CommandContext(killCtx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
			sbruntime.HideConsoleWindow(killCmd)
			if err := killCmd.Run(); err != nil {
				return cmd.Process.Kill()
			}
			return nil
		}
	}
}
