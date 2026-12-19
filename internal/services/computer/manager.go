package computer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	agentruntime "slimebot/internal/runtime/agent"
)

const overrideEnv = "SLIMEBOT_CUA_DRIVER_CMD"

type binaryInfo struct {
	Path    string
	Source  string
	Version string
}

type Manager struct {
	dir              string
	goos             string
	goarch           string
	releases         releaseClient
	activate         func(context.Context, func() error) error
	probe            func(context.Context, string) (manifest, error)
	prepareMacDriver func(context.Context, binaryInfo) error

	mu     sync.Mutex
	job    *installJob
	state  InstallState
	closed bool
}

type installJob struct {
	done    chan struct{}
	cancel  context.CancelFunc
	state   InstallState
	version string
}

func newManager(dir, api string, client *http.Client) *Manager {
	return &Manager{
		dir: dir, goos: runtime.GOOS, goarch: runtime.GOARCH, probe: readManifest,
		releases: releaseClient{api: api, client: client, cacheFile: filepath.Join(dir, "release_cache.json")},
		state:    InstallState{Stage: "idle"},
	}
}

func (m *Manager) managed() binaryInfo {
	var active currentRelease
	if err := readJSON(filepath.Join(m.dir, "current.json"), &active); err != nil {
		return binaryInfo{}
	}
	_, expected, err := platformAsset(active.Version, m.goos, m.goarch)
	if err != nil || !driverVersion.MatchString(active.Version) || active.BinaryRel != expected {
		return binaryInfo{}
	}
	path := filepath.Join(m.dir, "releases", active.Version, active.BinaryRel)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return binaryInfo{Path: path, Source: "managed", Version: active.Version}
	}
	return binaryInfo{}
}

func (m *Manager) resolve() binaryInfo {
	if override := os.Getenv(overrideEnv); override != "" {
		// The override is an executable path or name, with no shell expansion.
		path, err := exec.LookPath(override)
		if err != nil {
			return binaryInfo{Source: "env_override", Path: override}
		}
		return binaryInfo{Source: "env_override", Path: path}
	}
	if b := m.managed(); b.Path != "" {
		return b
	}
	if path, err := exec.LookPath("cua-driver"); err == nil {
		return binaryInfo{Path: path, Source: "system_path"}
	}
	return binaryInfo{}
}

func (m *Manager) installState() InstallState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Manager) start(operation, version string) (*installJob, InstallState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, m.state, errors.New("computer service is closed")
	}
	if m.job != nil {
		if m.state.Operation != operation || m.job.version != version {
			return nil, m.state, ErrBusy
		}
		return m.job, m.state, nil
	}
	if version != "" && !driverVersion.MatchString(version) {
		return nil, m.state, fmt.Errorf("invalid cua-driver version %q (expected X.Y.Z)", version)
	}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return nil, m.state, err
	}
	owner, err := agentruntime.AcquireOwner(filepath.Join(m.dir, "install.lock"))
	if err != nil {
		return nil, m.state, fmt.Errorf("lock cua-driver installation: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &installJob{done: make(chan struct{}), cancel: cancel, version: version}
	m.job = job
	m.state = InstallState{Active: true, Operation: operation, Version: version, Stage: "resolving"}
	go func() {
		err := m.install(ctx, operation, version)
		cancel()
		_ = owner.Close()
		m.mu.Lock()
		defer m.mu.Unlock()
		m.state.Active = false
		switch {
		case errors.Is(err, context.Canceled):
			m.state.Stage = "canceled"
		case err != nil:
			m.state.Stage, m.state.Error = "failed", err.Error()
		default:
			m.state.Stage = "complete"
		}
		job.state = m.state
		m.job = nil
		close(job.done)
	}()
	return job, m.state, nil
}

func (m *Manager) Cancel() InstallState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job != nil {
		m.job.cancel()
	}
	return m.state
}

func (m *Manager) close() {
	m.mu.Lock()
	m.closed = true
	job := m.job
	if job != nil {
		job.cancel()
	}
	m.mu.Unlock()
	if job != nil {
		<-job.done
	}
}

func (m *Manager) transition(stage string) {
	m.mu.Lock()
	m.state.Stage = stage
	m.mu.Unlock()
}

func (m *Manager) install(ctx context.Context, operation, version string) error {
	r, err := m.releases.discover(ctx, version, true)
	if err != nil {
		return err
	}
	version = r.version()
	m.mu.Lock()
	m.state.Version = version
	m.mu.Unlock()
	current := m.managed()
	if current.Version == version || (operation == "update" && compareVersions(current.Version, version) > 0) {
		if contract, err := m.probe(ctx, current.Path); err == nil && contract.Version == current.Version {
			return nil
		}
	}
	name, binary, err := platformAsset(version, m.goos, m.goarch)
	if err != nil {
		return err
	}
	a, ok := r.asset(name)
	if !ok {
		return fmt.Errorf("release %s has no asset %s", r.Tag, name)
	}
	stage, err := os.MkdirTemp(m.dir, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	archive := filepath.Join(stage, name)

	m.transition("downloading")
	sum, err := m.releases.download(ctx, a, archive, func(downloaded, total int64) {
		m.mu.Lock()
		m.state.DownloadedBytes, m.state.TotalBytes = downloaded, total
		m.mu.Unlock()
	})
	if err != nil {
		return err
	}
	m.transition("verifying")
	if err := m.releases.verifyChecksum(ctx, r, name, sum); err != nil {
		return err
	}
	m.transition("extracting")
	payload, err := extractRelease(ctx, archive, filepath.Join(stage, "payload"), binary)
	if err != nil {
		return err
	}
	m.transition("validating")
	contract, err := m.probe(ctx, filepath.Join(payload, binary))
	if err != nil {
		return err
	}
	if contract.Version != version {
		return fmt.Errorf("release %s contains cua-driver %s", version, contract.Version)
	}
	m.transition("activating")
	if err := m.activate(ctx, func() error {
		return m.commit(ctx, stage, payload, currentRelease{
			Version: version, BinaryRel: binary, InstalledAt: time.Now().UTC(), SHA256: sum,
		})
	}); err != nil {
		return err
	}
	if m.goos == "darwin" && operation == "install" && current.Path == "" && m.prepareMacDriver != nil {
		if b := m.resolve(); b.Source == "managed" {
			if err := m.prepareMacDriver(ctx, b); err != nil {
				m.mu.Lock()
				m.state.PermissionSetupError = err.Error()
				m.mu.Unlock()
			}
		}
	}
	return nil
}

func (m *Manager) commit(ctx context.Context, stage, payload string, record currentRelease) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	releases := filepath.Join(m.dir, "releases")
	if err := os.MkdirAll(releases, 0700); err != nil {
		return err
	}
	target := filepath.Join(releases, record.Version)
	backup := filepath.Join(stage, "previous")
	backupErr := os.Rename(target, backup)
	if backupErr != nil && !errors.Is(backupErr, os.ErrNotExist) {
		return backupErr
	}
	restore := func(err error) error {
		if backupErr == nil {
			return errors.Join(err, os.Rename(backup, target))
		}
		return err
	}
	if err := os.Rename(payload, target); err != nil {
		return restore(err)
	}
	if err := writeJSON(filepath.Join(m.dir, "current.json"), record); err != nil {
		return restore(errors.Join(err, os.RemoveAll(target)))
	}
	m.prune(releases, record.Version)
	return nil
}

func (m *Manager) prune(dir, active string) {
	entries, _ := os.ReadDir(dir)
	var versions []string
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != active && driverVersion.MatchString(entry.Name()) {
			versions = append(versions, entry.Name())
		}
	}
	slices.SortFunc(versions, compareVersions)
	for _, old := range versions[:max(0, len(versions)-1)] {
		_ = os.RemoveAll(filepath.Join(dir, old))
	}
}

func (m *Manager) Uninstall(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job != nil {
		return ErrBusy
	}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return err
	}
	owner, err := agentruntime.AcquireOwner(filepath.Join(m.dir, "install.lock"))
	if err != nil {
		return err
	}
	defer owner.Close()
	return m.activate(ctx, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(m.dir, "current.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		m.state = InstallState{Stage: "idle"}
		return os.RemoveAll(filepath.Join(m.dir, "releases"))
	})
}

func readJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func writeJSON(path string, value any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".json-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(value), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
