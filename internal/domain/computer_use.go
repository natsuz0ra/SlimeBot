package domain

type ComputerDriverError struct {
	Code    string `json:"error_code"`
	Message string `json:"message"`
}

func (e *ComputerDriverError) Error() string { return e.Message }

type ComputerConfig struct {
	NoOverlay bool `json:"noOverlay"`
	Telemetry bool `json:"telemetry"`
}

type ComputerStatus struct {
	Config           ComputerConfig       `json:"config"`
	Installed        bool                 `json:"installed"`
	ManagedInstalled bool                 `json:"managedInstalled"`
	Source           string               `json:"source,omitempty"`
	Version          string               `json:"version,omitempty"`
	Executable       string               `json:"executable,omitempty"`
	Running          bool                 `json:"running"`
	Install          ComputerInstallState `json:"install"`
	Update           *ComputerUpdateInfo  `json:"update,omitempty"`
}

type ComputerInstallState struct {
	Active               bool   `json:"active"`
	Operation            string `json:"operation,omitempty"`
	Version              string `json:"version,omitempty"`
	Stage                string `json:"stage"`
	DownloadedBytes      int64  `json:"downloadedBytes"`
	TotalBytes           int64  `json:"totalBytes"`
	Error                string `json:"error,omitempty"`
	PermissionSetupError string `json:"permissionSetupError,omitempty"`
}

type ComputerUpdateInfo struct {
	Version    string `json:"version"`
	Available  bool   `json:"available"`
	ReleaseURL string `json:"releaseURL,omitempty"`
	Error      string `json:"error,omitempty"`
}

type ComputerDoctorReport struct {
	OK        bool                  `json:"ok"`
	Version   string                `json:"version,omitempty"`
	ToolCount int                   `json:"toolCount"`
	Checks    []ComputerDoctorCheck `json:"checks"`
}

type ComputerDoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Hint   string `json:"hint,omitempty"`
}

type ComputerDesktopResult struct {
	OK          bool   `json:"ok"`
	Data        any    `json:"data,omitempty"`
	SnapshotID  string `json:"snapshot_id,omitempty"`
	ImageWidth  int    `json:"image_width,omitempty"`
	ImageHeight int    `json:"image_height,omitempty"`
	Notice      string `json:"note"`
	ImageURL    string `json:"-"`
}

var ErrComputerDriverNotInstalled = &ComputerDriverError{
	Code:    "cua_driver_not_installed",
	Message: `cua-driver is not installed. Call computer__setup(action="install"), then try again.`,
}
