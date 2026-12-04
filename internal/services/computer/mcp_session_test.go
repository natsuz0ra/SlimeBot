package computer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHelperProcess(t *testing.T) {
	idx := slices.Index(os.Args, "--")
	if idx < 0 {
		return
	}
	args := os.Args[idx+1:]
	scenario, marker, command := args[0], args[1], args[2]
	fail := func(message string) {
		fmt.Fprintln(os.Stderr, message)
		os.Exit(2)
	}
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_AUTH_TOKEN", "GEMINI_API_KEY", "SLIMEBOT_HOME", "PRIVATE_SECRET", "LC_PRIVATE_TOKEN", "UNRELATED_PASSWORD"} {
		if os.Getenv(key) != "" {
			fail("inherited " + key)
		}
	}
	telemetry := "0"
	if command == "mcp" && scenario == "telemetry" {
		telemetry = "1"
	}
	if os.Getenv("CUA_DRIVER_RS_TELEMETRY_ENABLED") != telemetry || os.Getenv("LANG") != "test-locale" {
		fail("incorrect child environment")
	}
	switch command {
	case "manifest":
		version := "0.71.1"
		if scenario == "old" {
			version = "0.19.9"
		}
		fmt.Printf(`{"binary_version":%q,"mcp_invocation":{"args":["mcp","--driver-extra"]}}`+"\n", version)
		os.Exit(0)
	case "--help":
		if scenario != "no-help-flag" {
			fmt.Println("--no-overlay")
		}
		os.Exit(0)
	case "mcp":
		wantOverlayFlag := scenario != "no-help-flag" && scenario != "telemetry"
		if slices.Contains(args, "--no-overlay") != wantOverlayFlag || !slices.Contains(args, "--driver-extra") {
			fail("did not honor driver launch contract")
		}
	default:
		fail("unexpected command")
	}

	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	initialized := false
	for scanner.Scan() {
		var req struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
		}
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			fail(err.Error())
		}
		emit := func(value any) {
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": value})
		}
		switch req.Method {
		case "initialize":
			emit(map[string]any{"protocolVersion": "2025-06-18"})
		case "notifications/initialized":
			initialized = true
		case "tools/list":
			if !initialized {
				fail("missing initialized notification")
			}
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/message", "params": map[string]string{"data": "progress"}})
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": "unrelated", "result": map[string]any{}})
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": 999, "result": map[string]any{}})
			emit(map[string]any{"tools": helperTools(scenario)})
		case "tools/call":
			var call struct {
				Name      string
				Arguments map[string]any
			}
			_ = json.Unmarshal(req.Params, &call)
			structured := func(value any) { emit(map[string]any{"structuredContent": value}) }
			switch call.Name {
			case "list_windows":
				state, _ := os.ReadFile(marker)
				if scenario == "read-break" && len(state) == 0 {
					_ = os.WriteFile(marker, []byte("disconnected"), 0600)
					os.Exit(0)
				}
				if scenario == "ended" && string(state) != "restarted" {
					_ = os.WriteFile(marker, []byte("ended"), 0600)
					emit(map[string]any{"isError": true, "content": []ContentBlock{{Type: "text", Text: "session ended; call start_session"}}})
					continue
				}
				structured(map[string]any{"windows": []WindowInfo{{PID: 42, WindowID: 91, Title: "hello\u202Eworld", App: "Example"}}})
			case "start_session":
				_ = os.WriteFile(marker, []byte("restarted"), 0600)
				structured(map[string]bool{"ok": true})
			case "list_apps":
				structured(map[string]any{"apps": []AppInfo{{PID: 42, Name: "Example"}}})
			case "get_window_state":
				data := map[string]any{
					"snapshot_id": "driver-1", "capture_id": "capture-1", "ui_tree_revision": 34,
					"window_bounds": Bounds{X: 20, Y: 10, Width: 1800, Height: 600},
					"elements":      []Element{{Token: "driver-1:1", Frame: &Bounds{X: 30, Y: 20, Width: 30, Height: 10}}},
					"forwarded":     call.Arguments,
				}
				var content []ContentBlock
				if call.Arguments["include_screenshot"] != false {
					img := image.NewPaletted(image.Rect(0, 0, 1800, 600), color.Palette{color.Black, color.White})
					var pngBytes bytes.Buffer
					_ = png.Encode(&pngBytes, img)
					content = append(content, ContentBlock{Type: "image", MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(pngBytes.Bytes())})
				}
				emit(map[string]any{"structuredContent": data, "content": content})
			case "health_report":
				structured(map[string]any{"checks": []map[string]string{
					{"name": "ax_capability", "message": "Accessibility works", "status": "pass"},
					{"name": "screen_capture_capability", "message": "Permission needed", "status": "warn"},
				}})
			default:
				if call.Name == "click" && (scenario == "write-break" || scenario == "write-timeout") {
					f, _ := os.OpenFile(marker, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
					_, _ = f.WriteString("click\n")
					_ = f.Close()
					if scenario == "write-timeout" {
						time.Sleep(1200 * time.Millisecond)
					}
					os.Exit(0)
				}
				structured(map[string]any{"ok": true, "tool": call.Name, "arguments": call.Arguments})
			}
		default:
			fail("unexpected request " + req.Method)
		}
	}
	os.Exit(0)
}

func helperTools(scenario string) []toolInfo {
	tools := map[string][]string{
		"list_windows":     {"app", "pid", "on_screen_only", "session"},
		"list_apps":        {"session"},
		"get_window_state": {"pid", "window_id", "include_screenshot", "include_accessibility_tree", "tree_format", "max_elements", "max_image_dimension", "capture_mode", "session"},
		"bring_to_front":   {"pid", "window_id", "session"},
		"click":            {"pid", "window_id", "x", "y", "count", "modifier", "button", "capture_id", "element_token", "ui_tree_revision", "session"},
		"drag":             {"pid", "window_id", "from_x", "from_y", "to_x", "to_y", "button", "session"},
		"type_text":        {"pid", "window_id", "text", "element_token", "session"},
		"press_key":        {"pid", "window_id", "key", "session"},
		"hotkey":           {"pid", "window_id", "keys", "session"},
		"scroll":           {"pid", "window_id", "direction", "amount", "element_token", "session"},
		"set_value":        {"pid", "window_id", "value", "element_token", "session"},
		"start_session":    {"session"},
		"health_report":    {},
	}
	if scenario != "unsupported-foreground" {
		tools["click"] = append(tools["click"], "delivery_mode")
	}
	if scenario == "doctor-fallback" {
		delete(tools, "health_report")
	}
	var result []toolInfo
	for name, keys := range tools {
		properties := make(map[string]json.RawMessage)
		for _, key := range keys {
			properties[key] = json.RawMessage(`{}`)
		}
		result = append(result, toolInfo{Name: name, Schema: toolSchema{Properties: properties}})
	}
	return result
}

func helperService(t *testing.T, scenario string) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("LANG", "test-locale")
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_AUTH_TOKEN", "GEMINI_API_KEY", "PRIVATE_SECRET", "LC_PRIVATE_TOKEN", "UNRELATED_PASSWORD"} {
		t.Setenv(key, "fake-credential")
	}
	t.Setenv("SLIMEBOT_HOME", dir)
	t.Setenv("CUA_DRIVER_RS_TELEMETRY_ENABLED", "unexpected")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(overrideEnv, exe)
	s := NewService()
	t.Cleanup(s.Close)
	marker := filepath.Join(dir, "marker")
	s.session.command = func(ctx context.Context, binary string, args ...string) *exec.Cmd {
		command := []string{"-test.run=^TestHelperProcess$", "--", scenario, marker}
		return driverCommand(ctx, binary, append(command, args...)...)
	}
	if scenario == "telemetry" {
		if _, err := s.UpdateConfig(t.Context(), Config{Telemetry: true}); err != nil {
			t.Fatal(err)
		}
	}
	return s, marker
}

func TestMCPHandshakeAndDriverEnvironment(t *testing.T) {
	for _, scenario := range []string{"normal", "no-help-flag", "telemetry"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := helperService(t, scenario)
			list, err := s.Desktop(t.Context(), "chat", "list_windows", nil)
			if err != nil || !list.OK || !strings.Contains(fmt.Sprint(list.Data), "helloworld") {
				t.Fatalf("window listing: %#v, %v", list, err)
			}
			apps, err := s.Desktop(t.Context(), "chat", "list_apps", nil)
			if err != nil || !strings.Contains(fmt.Sprint(apps.Data), "Example") {
				t.Fatalf("application listing: %#v, %v", apps, err)
			}
		})
	}
	t.Run("old-manifest", func(t *testing.T) {
		s, _ := helperService(t, "old")
		_, err := s.Desktop(t.Context(), "chat", "list_windows", nil)
		if err == nil || !strings.Contains(err.Error(), "0.20.0") {
			t.Fatalf("expected manifest version failure, got %v", err)
		}
	})
}

func TestDoctorPrefersHealthReportAndFallsBackToWindowProbe(t *testing.T) {
	t.Run("health report warning", func(t *testing.T) {
		s, _ := helperService(t, "normal")
		report := s.Doctor(t.Context())
		warning := report.Checks[len(report.Checks)-1]
		if report.OK || report.ToolCount == 0 || warning.Status != "warn" || warning.Hint == "" {
			t.Fatalf("driver Doctor warnings were lost: %+v", report)
		}
	})
	t.Run("legacy driver", func(t *testing.T) {
		s, _ := helperService(t, "doctor-fallback")
		report := s.Doctor(t.Context())
		desktop := report.Checks[len(report.Checks)-1]
		if !report.OK || desktop.Name != "desktop" || desktop.Status != "pass" || !strings.Contains(desktop.Detail, "1 windows") {
			t.Fatalf("list_windows fallback did not verify desktop access: %+v", report)
		}
	})
}

func TestMCPObservationAndSnapshotActions(t *testing.T) {
	s, _ := helperService(t, "normal")
	observe := func(mode string) DesktopResult {
		t.Helper()
		result, err := s.Desktop(t.Context(), "chat", "observe", map[string]any{"mode": mode})
		if err != nil || !result.OK || result.SnapshotID == "" {
			t.Fatalf("observation: %#v, %v", result, err)
		}
		return result
	}
	action := func(command string, args map[string]any, wantTool string) map[string]any {
		t.Helper()
		result, err := s.Desktop(t.Context(), "chat", command, args)
		if err != nil || !result.OK {
			t.Fatalf("%s: %#v, %v", command, result, err)
		}
		data := result.Data.(map[string]any)
		if data["tool"] != wantTool {
			t.Fatalf("tool %s: %#v", wantTool, data)
		}
		return data["arguments"].(map[string]any)
	}
	obs := observe("som")
	if obs.ImageWidth != 1456 || obs.ImageHeight != 485 || !strings.HasPrefix(obs.ImageURL, "data:image/jpeg;base64,") ||
		!strings.Contains(obs.Notice, "untrusted") || !strings.Contains(fmt.Sprint(obs.Data), "driver-1:1") {
		t.Fatalf("unexpected encoded observation: dimensions=%dx%d data=%v", obs.ImageWidth, obs.ImageHeight, obs.Data)
	}
	args := map[string]any{"snapshot_id": obs.SnapshotID, "x": 728, "y": 100, "click_count": 2, "delivery_mode": "foreground", "bring_to_front": true}
	if _, err := s.Desktop(t.Context(), "other-chat", "click", args); err == nil {
		t.Fatal("accepted another chat's snapshot")
	}
	got := action("click", args, "click")
	if number(got["x"]) != 900 || got["capture_id"] != "capture-1" || number(got["count"]) != 2 ||
		number(got["ui_tree_revision"]) != 34 || got["delivery_mode"] != "foreground" {
		t.Fatalf("incorrect click arguments: %#v", got)
	}
	if _, err := s.Desktop(t.Context(), "chat", "click", args); err == nil {
		t.Fatal("a consumed snapshot was reused")
	}

	ax := observe("ax")
	if ax.ImageURL != "" {
		t.Fatal("AX observation forwarded an image")
	}
	got = action("drag", map[string]any{"snapshot_id": ax.SnapshotID, "from_element": "driver-1:1", "to_element": "driver-1:1"}, "drag")
	if number(got["from_x"]) != 25 || number(got["to_y"]) != 15 {
		t.Fatalf("drag coordinates should be window-local: %#v", got)
	}
	action("type", map[string]any{"snapshot_id": observe("ax").SnapshotID, "text": "hello", "element": "driver-1:1"}, "type_text")
	action("key", map[string]any{"snapshot_id": observe("ax").SnapshotID, "keys": []any{"ctrl", "c"}}, "hotkey")
	action("key", map[string]any{"snapshot_id": observe("ax").SnapshotID, "keys": []any{"tab"}}, "press_key")
	action("scroll", map[string]any{"snapshot_id": observe("ax").SnapshotID, "direction": "up"}, "scroll")
	action("set_value", map[string]any{"snapshot_id": observe("ax").SnapshotID, "element": "driver-1:1", "value": ""}, "set_value")
	action("focus_app", map[string]any{"app": "Example"}, "bring_to_front")
}

func TestMCPObservationElementLimit(t *testing.T) {
	s, _ := helperService(t, "normal")
	for _, tc := range []struct {
		name  string
		limit any
		want  float64
	}{
		{name: "default", want: 200},
		{name: "override", limit: 40, want: 40},
		{name: "minimum", limit: 0, want: 1},
		{name: "maximum", limit: 501, want: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{"mode": "ax"}
			if tc.limit != nil {
				args["max_elements"] = tc.limit
			}
			result, err := s.Desktop(t.Context(), "chat", "observe", args)
			if err != nil || !result.OK {
				t.Fatalf("observation: %#v, %v", result, err)
			}
			forwarded := result.Data.(map[string]any)["forwarded"].(map[string]any)
			if got := number(forwarded["max_elements"]); got != tc.want {
				t.Fatalf("max_elements = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMCPReadReconnectAndExpiredSession(t *testing.T) {
	for _, scenario := range []string{"read-break", "ended"} {
		t.Run(scenario, func(t *testing.T) {
			s, marker := helperService(t, scenario)
			list, err := s.Desktop(t.Context(), "chat", "list_windows", nil)
			if err != nil || !list.OK || s.session.generation != 2 {
				t.Fatalf("read did not recover: %#v, %v, generation %d", list, err, s.session.generation)
			}
			if scenario == "ended" {
				data, _ := os.ReadFile(marker)
				if string(data) != "restarted" {
					t.Fatalf("explicit session recovery was skipped: %s", data)
				}
			}
		})
	}
}

func TestMCPWriteFailsClosedAndForegroundIsNeverDowngraded(t *testing.T) {
	for _, scenario := range []string{"write-break", "write-timeout", "unsupported-foreground"} {
		t.Run(scenario, func(t *testing.T) {
			s, marker := helperService(t, scenario)
			obs, err := s.Desktop(t.Context(), "chat", "observe", map[string]any{"mode": "ax"})
			if err != nil {
				t.Fatal(err)
			}
			args := map[string]any{"snapshot_id": obs.SnapshotID, "element": "driver-1:1", "delivery_mode": "foreground"}
			ctx := t.Context()
			wantCode := "outcome_unknown"
			if scenario == "unsupported-foreground" {
				wantCode = "foreground_unsupported"
			}
			if scenario == "write-timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 400*time.Millisecond)
				defer cancel()
			}
			_, err = s.Desktop(ctx, "chat", "click", args)
			var driverErr *DriverError
			if !errors.As(err, &driverErr) || driverErr.Code != wantCode {
				t.Fatalf("expected %s, got %v", wantCode, err)
			}
			if scenario == "unsupported-foreground" {
				if s.session.generation != 1 || !s.session.isRunning() {
					t.Fatal("unsupported argument reset a healthy session")
				}
				return
			}
			list, err := s.Desktop(t.Context(), "chat", "list_windows", nil)
			writes, _ := os.ReadFile(marker)
			if err != nil || !list.OK || s.session.generation != 2 || string(writes) != "click\n" {
				t.Fatalf("next call did not reconnect or replayed the write: list=%#v, writes=%q, err=%v", list, writes, err)
			}
		})
	}
}
