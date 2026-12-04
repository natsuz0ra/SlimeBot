package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"slimebot/internal/services/computer"
)

type computerStub struct {
	installed bool
	received  string
	version   string
}

func (s *computerStub) Status(context.Context, bool) computer.Status {
	return computer.Status{Installed: s.installed}
}

func (s *computerStub) Doctor(context.Context) computer.DoctorReport {
	return computer.DoctorReport{OK: s.installed, ToolCount: 7}
}

func (s *computerStub) InstallAndDoctor(ctx context.Context, operation, version string) (computer.InstallState, computer.DoctorReport, error) {
	s.installed, s.received, s.version = true, operation, version
	return computer.InstallState{Stage: "complete"}, s.Doctor(ctx), nil
}

func (s *computerStub) Desktop(_ context.Context, session, command string, _ map[string]any) (computer.DesktopResult, error) {
	s.received = session + "/" + command
	if !s.installed {
		return computer.DesktopResult{}, computer.ErrNotInstalled
	}
	return computer.DesktopResult{OK: true, ImageURL: "data:image/png;base64,abcd"}, nil
}

func TestComputerSetupResultAndStaticSchemas(t *testing.T) {
	schema := func() []byte {
		t.Helper()
		var snapshot bytes.Buffer
		count := 0
		for _, def := range BuildRegistryToolDefs() {
			if strings.HasPrefix(def.Name, "computer__") {
				count++
				if err := json.NewEncoder(&snapshot).Encode(def); err != nil {
					t.Fatal(err)
				}
			}
		}
		if count != 12 {
			t.Fatalf("expected the 12 desktop commands, got %d", count)
		}
		return snapshot.Bytes()
	}
	before := schema()
	driver := &computerStub{}
	ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{Computer: driver, SessionID: "chat-1"})
	run := func(command string, params map[string]any) *ExecuteResult {
		t.Helper()
		result, err := (computerTool{}).Execute(ctx, command, params)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := run("observe", nil)
	if !strings.Contains(result.Output, `"installed":false`) || !strings.Contains(result.Output, `"cua_driver_not_installed"`) ||
		!strings.Contains(result.Output, "computer__setup") {
		t.Fatalf("missing structured installation hint: %s", result.Output)
	}
	result = run("setup", map[string]any{"action": "install", "version": "0.73.0"})
	if !strings.Contains(result.Output, `"toolCount":7`) || !strings.Contains(result.Output, `"ok":true`) ||
		driver.received != "install" || driver.version != "0.73.0" {
		t.Fatalf("setup did not wait for Doctor: %s", result.Output)
	}
	result = run("observe", nil)
	if result.ImageURL == "" || driver.received != "chat-1/observe" {
		t.Fatalf("missing screenshot or session routing: %+v", result)
	}
	if !bytes.Equal(before, schema()) {
		t.Fatal("computer tool schemas changed after driver installation")
	}
}
