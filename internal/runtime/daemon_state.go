package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"slimebot/internal/runtime/agent"
)

type DaemonState struct {
	PID          int       `json:"pid"`
	Address      string    `json:"address"`
	Token        string    `json:"token"`
	DesktopToken string    `json:"desktopToken,omitempty"`
	Version      string    `json:"version"`
	DBPath       string    `json:"dbPath"`
	StartedAt    time.Time `json:"startedAt"`
	Managed      bool      `json:"managed,omitempty"`
}

type LocalHostState = DaemonState

type DaemonStatus struct {
	Status               string `json:"status"`
	PID                  int    `json:"pid"`
	Version              string `json:"version"`
	DBPath               string `json:"dbPath"`
	ConnectedPlatforms   int    `json:"connectedPlatforms"`
	EnabledPlatforms     int    `json:"enabledPlatforms"`
	ActiveScheduledTasks int    `json:"activeScheduledTasks"`
}

func DaemonStatePath() string {
	return filepath.Join(SlimeBotHomeDir(), "daemon.json")
}

func WriteDaemonState(state DaemonState) error {
	return writeLocalState(DaemonStatePath(), state)
}

func HostStatePath() string {
	return filepath.Join(SlimeBotHomeDir(), "host.json")
}

func WriteHostState(state LocalHostState) error {
	state.Managed = true
	return writeLocalState(HostStatePath(), state)
}

func writeLocalState(path string, state DaemonState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	lock, err := agent.AcquireOwner(path + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close()

	if previous, err := readLocalState(path); err == nil && previous.PID != state.PID && IsPIDAlive(previous.PID) {
		// A recycled PID can outlive a crashed host's discovery file. Only a
		// responding host owns the published address.
		if _, err := ProbeLocalHost(context.Background(), previous); err == nil {
			return fmt.Errorf("local host already published at %s", previous.Address)
		}
	}

	file, err := os.CreateTemp(filepath.Dir(path), ".host-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := restrictDaemonState(file.Name()); err != nil {
		_ = file.Close()
		return err
	}
	writeErr := json.NewEncoder(file).Encode(state)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func ReadDaemonState() (DaemonState, error) {
	return readLocalState(DaemonStatePath())
}

func ReadHostState() (LocalHostState, error) {
	return readLocalState(HostStatePath())
}

func readLocalState(path string) (DaemonState, error) {
	var state DaemonState
	raw, err := os.ReadFile(path)
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(raw, &state)
	return state, err
}

func RemoveDaemonStateIfPID(pid int) error {
	return removeLocalStateIfPID(DaemonStatePath(), pid)
}

func RemoveHostStateIfPID(pid int) error {
	return removeLocalStateIfPID(HostStatePath(), pid)
}

func removeLocalStateIfPID(path string, pid int) error {
	lock, err := agent.AcquireOwner(path + ".lock")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()

	state, err := readLocalState(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if state.PID == pid {
		return os.Remove(path)
	}
	return nil
}

func IsPIDAlive(pid int) bool {
	return pid > 0 && isPIDAlive(pid)
}

var daemonStatusClient = &http.Client{
	Timeout: 800 * time.Millisecond,
	// The daemon token is only sent to the exact loopback endpoint.
	Transport: &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func ProbeDaemon(ctx context.Context, state DaemonState) (DaemonStatus, error) {
	return ProbeLocalHost(ctx, state)
}

func ProbeLocalHost(ctx context.Context, state LocalHostState) (DaemonStatus, error) {
	var status DaemonStatus
	host, _, err := net.SplitHostPort(state.Address)
	if err != nil || !net.ParseIP(host).IsLoopback() || state.Token == "" {
		return status, errors.New("invalid local daemon address or token")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+state.Address+"/api/daemon/status", nil)
	if err != nil {
		return status, err
	}
	req.Header.Set("X-CLI-Token", state.Token)
	resp, err := daemonStatusClient.Do(req)
	if err != nil {
		return status, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return status, fmt.Errorf("daemon status request: %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return status, err
	}
	if status.Status != "ok" || status.PID != state.PID || status.DBPath != state.DBPath {
		return status, errors.New("daemon status does not match its state file")
	}
	return status, nil
}
