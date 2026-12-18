package computer

import (
	"encoding/json"
	"errors"
	"time"

	"slimebot/internal/domain"
)

var (
	ErrBusy         = errors.New("a cua-driver installation is already running")
	ErrNotInstalled = domain.ErrComputerDriverNotInstalled
)

type DriverError = domain.ComputerDriverError
type Config = domain.ComputerConfig
type Status = domain.ComputerStatus
type InstallState = domain.ComputerInstallState
type UpdateInfo = domain.ComputerUpdateInfo
type DoctorReport = domain.ComputerDoctorReport
type DoctorCheck = domain.ComputerDoctorCheck
type DesktopResult = domain.ComputerDesktopResult

func DefaultConfig() Config { return Config{NoOverlay: true} }

type WindowInfo struct {
	PID        int     `json:"pid"`
	WindowID   int64   `json:"window_id"`
	App        string  `json:"app_name,omitempty"`
	Title      string  `json:"title,omitempty"`
	Focused    bool    `json:"focused,omitempty"`
	IsFocused  bool    `json:"is_focused,omitempty"`
	Foreground bool    `json:"is_foreground,omitempty"`
	Minimized  bool    `json:"minimized,omitempty"`
	Bounds     *Bounds `json:"bounds,omitempty"`
}

type AppInfo struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	BundleID string `json:"bundle_id,omitempty"`
}

type Bounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type Element struct {
	Token string  `json:"element_token"`
	Frame *Bounds `json:"frame,omitempty"`
}

type Observation struct {
	SnapshotID   string      `json:"snapshot_id"`
	CaptureID    string      `json:"capture_id"`
	WindowBounds Bounds      `json:"window_bounds"`
	Elements     []Element   `json:"elements"`
	Revision     json.Number `json:"ui_tree_revision"`
}

type ActionResult struct {
	Data       json.RawMessage `json:"structuredContent,omitempty"`
	Content    []ContentBlock  `json:"content,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
	generation uint64
}

type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
}

type currentRelease struct {
	Version     string    `json:"version"`
	BinaryRel   string    `json:"binary_rel"`
	InstalledAt time.Time `json:"installed_at"`
	SHA256      string    `json:"sha256"`
}

type manifest struct {
	Version string `json:"binary_version"`
	MCP     struct {
		Args []string `json:"args"`
	} `json:"mcp_invocation"`
}
