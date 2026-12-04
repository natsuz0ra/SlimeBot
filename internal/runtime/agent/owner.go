package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Owner prevents another process from recovering or claiming this database's
// live turns. The OS releases the lock if its process crashes.
type Owner struct {
	file     *os.File
	infoPath string
}

type ownerInfo struct {
	Mode      string    `json:"mode"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"startedAt"`
}

func AcquireOwner(path string) (*Owner, error) {
	return AcquireOwnerWithInfo(path, "")
}

func AcquireOwnerWithInfo(path, mode string) (*Owner, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	// Windows locks a byte range in the lock file. Keep diagnostics readable
	// by writing them to a separate file.
	infoPath := path + ".owner"
	if err := lockOwner(file); err != nil {
		_ = file.Close()
		return nil, ownerConflict(infoPath, err)
	}
	owner := &Owner{file: file}
	if mode != "" {
		info := ownerInfo{Mode: mode, PID: os.Getpid(), StartedAt: time.Now().UTC()}
		if err := writeOwnerInfo(infoPath, info); err != nil {
			_ = owner.Close()
			return nil, fmt.Errorf("write database owner metadata: %w", err)
		}
		owner.infoPath = infoPath
	}
	return owner, nil
}

func writeOwnerInfo(path string, info ownerInfo) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".owner-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(info)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func ownerConflict(path string, cause error) error {
	raw, err := os.ReadFile(path)
	var info ownerInfo
	if err != nil || json.Unmarshal(raw, &info) != nil || info.Mode == "" || info.PID <= 0 {
		return fmt.Errorf("another SlimeBot process owns this database: %w", cause)
	}
	label := "SlimeBot " + info.Mode
	var action string
	switch info.Mode {
	case "daemon":
		action = " Run slimebot service stop, or stop the foreground daemon."
	case "desktop":
		label = "SlimeBot Desktop"
		action = " Quit SlimeBot Desktop and try again."
	case "cli":
		label = "SlimeBot CLI or ACP"
		action = " Exit the other session and try again."
	}
	return fmt.Errorf("%s (PID %d) owns this database.%s (%w)", label, info.PID, action, cause)
}

func (o *Owner) Close() error {
	if o == nil || o.file == nil {
		return nil
	}
	if o.infoPath != "" {
		_ = os.Remove(o.infoPath)
	}
	err := o.file.Close()
	o.file = nil
	return err
}
