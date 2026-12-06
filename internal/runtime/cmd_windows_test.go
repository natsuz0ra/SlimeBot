//go:build windows

package runtime

import (
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestHideConsoleWindowSetsFlagsAndPreservesExisting(t *testing.T) {
	HideConsoleWindow(nil)

	cmd := exec.Command("cmd.exe", "/C", "echo", "ok")
	HideConsoleWindow(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("unexpected SysProcAttr: %+v", cmd.SysProcAttr)
	}

	existing := exec.Command("cmd.exe", "/C", "echo", "ok")
	existing.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	HideConsoleWindow(existing)
	if existing.SysProcAttr.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP == 0 ||
		existing.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 ||
		!existing.SysProcAttr.HideWindow {
		t.Fatalf("existing flags not preserved: %+v", existing.SysProcAttr)
	}
}
