package computer

import (
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrBusy         = errors.New("a cua-driver installation is already running")
	ErrNotInstalled = &DriverError{
		Code:    "cua_driver_not_installed",
		Message: `cua-driver is not installed. Call computer__setup(action="install"), then try again.`,
	}
)

type DriverError struct {
	Code    string `json:"error_code"`
	Message string `json:"message"`
}

func (e *DriverError) Error() string { return e.Message }

type Config struct {
	MaxElements int  `json:"maxElements"`
	NoOverlay   bool `json:"noOverlay"`
	Telemetry   bool `json:"telemetry"`
}

func DefaultConfig() Config { return Config{MaxElements: 200, NoOverlay: true} }

type Status struct {
	Config           Config       `json:"config"`
	Installed        bool         `json:"installed"`
	ManagedInstalled bool         `json:"managedInstalled"`
	Source           string       `json:"source,omitempty"`
	Version          string       `json:"version,omitempty"`
	Executable       string       `json:"executable,omitempty"`
	Running          bool         `json:"running"`
	Install          InstallState `json:"install"`
	Update           *UpdateInfo  `json:"update,omitempty"`
}

type InstallState struct {
	Active          bool   `json:"active"`
	Operation       string `json:"operation,omitempty"`
	Version         string `json:"version,omitempty"`
	Stage           string `json:"stage"`
	DownloadedBytes int64  `json:"downloadedBytes"`
	TotalBytes      int64  `json:"totalBytes"`
	Error           string `json:"error,omitempty"`
}

type UpdateInfo struct {
	Version    string `json:"version"`
	Available  bool   `json:"available"`
	ReleaseURL string `json:"releaseURL,omitempty"`
	Error      string `json:"error,omitempty"`
}

type DoctorReport struct {
	OK        bool          `json:"ok"`
	Version   string        `json:"version,omitempty"`
	ToolCount int           `json:"toolCount"`
	Checks    []DoctorCheck `json:"checks"`
}

type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Hint   string `json:"hint,omitempty"`
}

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
