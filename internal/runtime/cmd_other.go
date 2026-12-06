//go:build !windows

package runtime

import "os/exec"

// HideConsoleWindow is a no-op outside Windows.
func HideConsoleWindow(_ *exec.Cmd) {}
