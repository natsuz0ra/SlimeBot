package updater

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestWindowsInstallerUsesRawFinalDestination(t *testing.T) {
	installer := `C:\Temp Folder\SlimeBot-2.3.5-windows-x64.exe`
	destination := `C:\Program Files\Custom SlimeBot`
	cmd := windowsInstallerCommand(t.Context(), installer, destination)
	if cmd.Path != installer || cmd.SysProcAttr.CmdLine != `"`+installer+`" /S /D=`+destination {
		t.Fatalf("unexpected command line: %q", cmd.SysProcAttr.CmdLine)
	}
}

func TestWindowsInstallerWaitsForParent(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := installWindowsApp(ctx, "missing-installer.exe", t.TempDir(), os.Getpid()); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected wait result: %v", err)
	}
}
