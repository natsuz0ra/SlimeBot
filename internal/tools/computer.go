package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"slimebot/internal/domain"
)

type ComputerService interface {
	Status(context.Context, bool) domain.ComputerStatus
	Doctor(context.Context) domain.ComputerDoctorReport
	InstallAndDoctor(context.Context, string, string) (domain.ComputerInstallState, domain.ComputerDoctorReport, error)
	Desktop(context.Context, string, string, map[string]any) (domain.ComputerDesktopResult, error)
}

type computerTool struct{}

func init() { Register(computerTool{}) }

func (computerTool) Name() string { return "computer" }

func (computerTool) Description() string {
	return "Observe and interact with desktop apps via cua-driver. Prefer MCP, app APIs, or shell tools when they can accomplish the task."
}

// Commands is independent of configuration, installation, and driver tool discovery.
func (computerTool) Commands() []Command {
	str := func(name, description string, required bool) CommandParam {
		return CommandParam{Name: name, Description: description, Required: required}
	}
	typed := func(name, description, kind string, required bool) CommandParam {
		return CommandParam{Name: name, Description: description, Schema: map[string]any{"type": kind}, Required: required}
	}
	enum := func(name, description string, required bool, values ...string) CommandParam {
		return CommandParam{Name: name, Description: description, Schema: map[string]any{"type": "string", "enum": values}, Required: required}
	}
	stringsParam := func(name, description string, required bool) CommandParam {
		return CommandParam{Name: name, Description: description, Required: required,
			Schema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}
	}
	target := []CommandParam{
		str("app", "App name or bundle ID from list_apps or list_windows.", false),
		typed("pid", "Process ID.", "integer", false),
		typed("window_id", "Window ID.", "integer", false),
	}
	snapshot := str("snapshot_id", "Current snapshot ID from computer__observe.", true)
	element := str("element", "Element token returned in the snapshot.", false)
	x := typed("x", "X in the attached screenshot, in pixels.", "number", false)
	y := typed("y", "Y in the attached screenshot, in pixels.", "number", false)
	button := enum("button", "Mouse button. Defaults to left.", false, "left", "right", "middle")
	delivery := []CommandParam{
		enum("delivery_mode", "Use background first. Request foreground only if the driver reports that background input is unavailable.", false, "background", "foreground"),
		typed("bring_to_front", "Explicitly raise the target window before acting.", "boolean", false),
	}
	requiredElement := element
	requiredElement.Required = true
	return withToolReasons([]Command{
		{Name: "setup", Description: "Check, install, update, or diagnose cua-driver.", Params: []CommandParam{
			enum("action", "Driver lifecycle operation.", true, "status", "install", "update", "doctor"),
			str("version", "Optional release version X.Y.Z for installation.", false),
		}},
		{Name: "list_windows", Description: "List windows with application name, process ID, and window ID."},
		{Name: "list_apps", Description: "List applications known to the driver."},
		{Name: "observe", Description: "Observe the selected window. som returns elements and a screenshot by default. Re-observe before each action.", Params: slices.Concat(target, []CommandParam{
			enum("mode", "som returns elements and pixels, ax returns elements, and vision returns pixels.", false, "som", "ax", "vision"),
			typed("max_elements", "Maximum accessibility elements to return.", "integer", false),
		})},
		{Name: "click", Description: "Click an element token, or x and y from the snapshot screenshot.", Params: slices.Concat([]CommandParam{
			snapshot, element, x, y, button, typed("click_count", "Click count. Default 1.", "integer", false),
			stringsParam("modifiers", "Modifier keys held during the click.", false),
		}, delivery)},
		{Name: "drag", Description: "Drag from a snapshot element or coordinate pair to another.", Params: slices.Concat([]CommandParam{
			snapshot, str("from_element", "Starting element token.", false), str("to_element", "Destination element token.", false),
			typed("from_x", "Start X in screenshot pixels.", "number", false), typed("from_y", "Start Y in screenshot pixels.", "number", false),
			typed("to_x", "End X in screenshot pixels.", "number", false), typed("to_y", "End Y in screenshot pixels.", "number", false), button,
		}, delivery)},
		{Name: "type", Description: "Enter text into an element or the focused input.", Params: slices.Concat([]CommandParam{
			snapshot, str("text", "Text to enter.", true), element,
		}, delivery)},
		{Name: "key", Description: "Press a key or one chord in the target window.", Params: slices.Concat([]CommandParam{
			snapshot, stringsParam("keys", "A single key or a chord, such as [\"ctrl\", \"c\"].", true),
		}, delivery)},
		{Name: "scroll", Description: "Scroll within the window, optionally at a snapshot element or coordinate pair.", Params: slices.Concat([]CommandParam{
			snapshot, enum("direction", "Scroll direction.", true, "up", "down", "left", "right"),
			typed("amount", "Number of scroll ticks.", "integer", false), element, x, y,
		}, delivery)},
		{Name: "set_value", Description: "Set an accessibility element's value.", Params: []CommandParam{
			snapshot, requiredElement, str("value", "New value.", true),
		}},
		{Name: "focus_app", Description: "Raise an existing application window to the foreground.", Params: target},
		{Name: "wait", Description: "Wait for the desktop to settle before observing again.", Params: []CommandParam{
			typed("ms", "Milliseconds to wait, up to 10000.", "integer", true),
		}},
	})
}

func (t computerTool) Execute(ctx context.Context, command string, params map[string]any) (*ExecuteResult, error) {
	for _, spec := range t.Commands() {
		if spec.Name != command {
			continue
		}
		for _, param := range spec.Params {
			if param.Required && params[param.Name] == nil {
				return nil, fmt.Errorf("%s is required", param.Name)
			}
		}
		break
	}
	if command == "wait" {
		var ms float64
		switch value := params["ms"].(type) {
		case float64:
			ms = value
		case int:
			ms = float64(value)
		}
		timer := time.NewTimer(time.Duration(min(10000, max(0, ms))) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			return computerOutput(map[string]bool{"ok": true}, "")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	runtime := turnToolRuntimeFromContext(ctx)
	if runtime.Computer == nil {
		return nil, errors.New("computer use service is unavailable")
	}
	if command == "setup" {
		switch params["action"] {
		case "status":
			return computerOutput(runtime.Computer.Status(ctx, false), "")
		case "doctor":
			return computerOutput(runtime.Computer.Doctor(ctx), "")
		case "install", "update":
			operation := params["action"].(string)
			version, _ := params["version"].(string)
			if operation == "update" {
				version = ""
			}
			state, report, err := runtime.Computer.InstallAndDoctor(ctx, operation, version)
			result := map[string]any{"ok": err == nil && report.OK, "install": state}
			if err != nil {
				result["message"] = err.Error()
			} else {
				result["doctor"] = report
			}
			return computerOutput(result, "")
		default:
			return nil, errors.New("setup action must be status, install, update, or doctor")
		}
	}
	result, err := runtime.Computer.Desktop(ctx, runtime.SessionID, command, withoutToolReason(params))
	if err != nil {
		var driver *domain.ComputerDriverError
		if errors.As(err, &driver) {
			output := map[string]any{"ok": false, "error_code": driver.Code, "message": driver.Message}
			if errors.Is(err, domain.ErrComputerDriverNotInstalled) {
				output["installed"] = false
			}
			return computerOutput(output, "")
		}
		return nil, err
	}
	return computerOutput(result, result.ImageURL)
}

func computerOutput(value any, imageURL string) (*ExecuteResult, error) {
	result, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return &ExecuteResult{Output: string(result), ImageURL: imageURL}, nil
}
