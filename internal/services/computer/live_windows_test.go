package computer

import (
	"os"
	"testing"
)

func TestWindowsLiveCuaDriver(t *testing.T) {
	if os.Getenv("SLIMEBOT_CUA_DRIVER_LIVE_TEST") != "1" {
		t.Skip("set SLIMEBOT_CUA_DRIVER_LIVE_TEST=1 in an interactive Windows desktop")
	}
	home := os.Getenv("SLIMEBOT_CUA_DRIVER_TEST_HOME")
	if home == "" {
		home = t.TempDir()
	}
	t.Setenv("SLIMEBOT_HOME", home)
	t.Setenv(overrideEnv, "")
	service := NewService()
	t.Cleanup(service.Close)
	state, report, err := service.InstallAndDoctor(t.Context(), "install", "")
	if err != nil || !report.OK || report.ToolCount == 0 {
		t.Fatalf("live installation and Doctor: %+v, %+v, %v", state, report, err)
	}
	asset, _, err := platformAsset(state.Version, service.manager.goos, service.manager.goarch)
	if err != nil {
		t.Fatal(err)
	}
	windows, err := service.session.call(t.Context(), "slimebot-smoke", "list_windows", nil, 0)
	if err != nil || windows.IsError {
		t.Fatalf("live MCP list_windows failed: %v, %s", err, windows.text())
	}
	entries, err := parseWindows(windows)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("installed v%s, asset %s, manifest %s, %d MCP tools, %d enumerated windows",
		state.Version, asset, report.Version, report.ToolCount, len(entries))
	for _, check := range report.Checks {
		t.Logf("%s: %s", check.Name, check.Status)
	}
}
