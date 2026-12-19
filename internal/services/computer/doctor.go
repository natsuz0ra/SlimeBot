package computer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
)

func permissionSetupReport(state InstallState) DoctorReport {
	return DoctorReport{Version: state.Version, Checks: []DoctorCheck{{
		Name: "permission_setup", Status: "warn", Detail: state.PermissionSetupError,
		Hint: desktopHint(""),
	}}}
}

func (s *Service) Doctor(ctx context.Context) DoctorReport {
	report := DoctorReport{OK: true}
	add := func(name, status, detail, hint string) {
		report.Checks = append(report.Checks, DoctorCheck{Name: name, Status: status, Detail: detail, Hint: hint})
		if status == "warn" || status == "fail" {
			report.OK = false
		}
	}
	b := s.manager.resolve()
	if stat, err := os.Stat(b.Path); err != nil || !stat.Mode().IsRegular() {
		hint := "Install cua-driver in SlimeBot settings or run slimebot cua install."
		if b.Source == "env_override" {
			hint = "Point SLIMEBOT_CUA_DRIVER_CMD to an existing cua-driver executable."
		}
		add("binary", "fail", "cua-driver executable was not found.", hint)
		add("manifest", "skip", "", "")
		add("mcp", "skip", "", "")
		add("desktop", "skip", "", "")
		return report
	}
	add("binary", "pass", b.Path, "")

	contract, err := probeManifest(ctx, b.Path, s.session.command)
	if err != nil {
		add("manifest", "fail", err.Error(), "Install or update cua-driver to version 0.20.0 or later.")
		add("mcp", "skip", "", "")
		add("desktop", "skip", "", "")
		return report
	}
	report.Version = contract.Version
	add("manifest", "pass", "cua-driver "+contract.Version, "")

	tools, err := s.session.inspect(ctx)
	if err != nil {
		add("mcp", "fail", err.Error(), desktopHint(""))
		add("desktop", "skip", "", "")
		return report
	}
	report.ToolCount = len(tools)
	if _, ok := tools["list_windows"]; !ok {
		add("mcp", "fail", "MCP tool discovery did not return list_windows.", "Update cua-driver and re-run Doctor.")
		add("desktop", "skip", "", "")
		return report
	}
	add("mcp", "pass", fmt.Sprintf("MCP initialized and discovered %d tools.", len(tools)), "")

	if _, ok := tools["health_report"]; ok {
		result, err := s.session.call(ctx, "", "health_report", nil, 0)
		if err == nil && !result.IsError {
			var health struct {
				Checks []struct {
					Name    string `json:"name"`
					Status  string `json:"status"`
					Message string `json:"message"`
					Hint    string `json:"hint"`
				} `json:"checks"`
			}
			if json.Unmarshal(result.payload(), &health) == nil && len(health.Checks) != 0 {
				for _, check := range health.Checks {
					status := check.Status
					switch status {
					case "pass", "warn", "fail", "skip":
					default:
						status = "warn"
					}
					hint := check.Hint
					if hint == "" && (status == "warn" || status == "fail") {
						hint = desktopHint(check.Name)
					}
					add(check.Name, status, check.Message, hint)
				}
				return report
			}
		}
	}
	result, err := s.session.call(ctx, "", "list_windows", nil, 0)
	if err != nil {
		add("desktop", "fail", err.Error(), desktopHint(""))
	} else if result.IsError {
		add("desktop", "fail", result.text(), desktopHint(""))
	} else if windows, err := parseWindows(result); err != nil {
		add("desktop", "fail", err.Error(), desktopHint(""))
	} else if len(windows) == 0 {
		add("desktop", "warn", "The driver reached the desktop but found no windows.", desktopHint(""))
	} else {
		add("desktop", "pass", fmt.Sprintf("Desktop window enumeration returned %d windows.", len(windows)), "")
	}
	return report
}

func desktopHint(check string) string {
	switch runtime.GOOS {
	case "darwin":
		switch check {
		case "tcc_accessibility", "ax_capability":
			return "Allow CuaDriver.app in System Settings → Privacy & Security → Accessibility, then restart the driver."
		case "tcc_screen_recording", "screen_capture_capability":
			return "Allow CuaDriver.app in System Settings → Privacy & Security → Screen & System Audio Recording, then restart the driver."
		}
		return "Open CuaDriver.app and allow Accessibility and Screen Recording in System Settings → Privacy & Security."
	case "windows":
		return "Run SlimeBot in the signed-in interactive Windows desktop and unlock the session."
	default:
		return "Run SlimeBot inside your graphical desktop session and grant screen capture if your compositor prompts."
	}
}
