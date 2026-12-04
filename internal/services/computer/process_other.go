//go:build !windows

package computer

import (
	"context"
	"os/exec"
)

func driverCommand(ctx context.Context, binary string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, binary, args...)
}
