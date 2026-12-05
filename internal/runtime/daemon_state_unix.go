//go:build !windows

package runtime

import (
	"errors"

	"golang.org/x/sys/unix"
)

func isPIDAlive(pid int) bool {
	err := unix.Kill(pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

// os.CreateTemp already creates the file with mode 0600.
func restrictDaemonState(string) error { return nil }
