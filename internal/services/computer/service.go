package computer

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	sbruntime "slimebot/internal/runtime"
)

type Service struct {
	manager    *Manager
	session    *MCPSession
	configPath string

	snapshotsMu sync.Mutex
	snapshots   map[string]snapshot
}

func NewService() *Service {
	return newService(filepath.Join(sbruntime.SlimeBotHomeDir(), "runtime", "cua-driver"), releaseAPI, &http.Client{Timeout: 10 * time.Minute})
}

func newService(dir, endpoint string, client *http.Client) *Service {
	s := &Service{
		manager: newManager(dir, endpoint, client), configPath: filepath.Join(dir, "config.json"),
		snapshots: make(map[string]snapshot),
	}
	s.session = newMCPSession(s.manager.resolve, s.Config)
	s.manager.activate = s.session.reset
	if runtime.GOOS == "darwin" {
		starter := &macDriverStarter{command: driverCommand}
		s.session.prepare = starter.ensureRunning
		s.manager.prepareMacDriver = func(ctx context.Context, b binaryInfo) error {
			if err := s.session.lock(ctx); err != nil {
				return err
			}
			defer s.session.unlock()
			return starter.ensureRunning(ctx, b, s.Config())
		}
	}
	return s
}

func (s *Service) Close() {
	s.manager.close()
	s.session.Close()
}

func (s *Service) Config() Config {
	cfg := DefaultConfig()
	if err := readJSON(s.configPath, &cfg); err != nil {
		return DefaultConfig()
	}
	return cfg
}

func (s *Service) UpdateConfig(ctx context.Context, config Config) (Config, error) {
	err := s.session.reset(ctx, func() error {
		return writeJSON(s.configPath, config)
	})
	return config, err
}

// LocalStatus checks installation without running the driver or fetching releases.
func (s *Service) LocalStatus() Status {
	binary := s.manager.resolve()
	managed := s.manager.managed()
	status := Status{
		Config: s.Config(), Source: binary.Source, Version: binary.Version, Executable: binary.Path,
		ManagedInstalled: managed.Path != "",
		Running:          s.session.isRunning(), Install: s.manager.installState(),
	}
	if binary.Path != "" {
		if stat, err := os.Stat(binary.Path); err == nil && stat.Mode().IsRegular() {
			status.Installed = true
		}
	}
	return status
}

func (s *Service) Status(ctx context.Context, refresh bool) Status {
	status := s.LocalStatus()
	managed := s.manager.managed()
	if status.Installed && status.Version == "" {
		contract, _ := probeManifest(ctx, status.Executable, s.session.command)
		status.Version = contract.Version
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r, err := s.manager.releases.discover(ctx, "", refresh)
	if err != nil {
		status.Update = &UpdateInfo{Error: err.Error()}
	} else if r.Tag != "" {
		current := status.Version
		if managed.Version != "" {
			current = managed.Version
		}
		status.Update = &UpdateInfo{
			Version: r.version(), ReleaseURL: r.URL,
			Available: status.Installed && compareVersions(r.version(), current) > 0,
		}
	}
	return status
}

func (s *Service) StartInstall(operation, version string) (InstallState, error) {
	_, state, err := s.manager.start(operation, version)
	return state, err
}

func (s *Service) Cancel() InstallState { return s.manager.Cancel() }

func (s *Service) Uninstall(ctx context.Context) error { return s.manager.Uninstall(ctx) }

func (s *Service) InstallAndDoctor(ctx context.Context, operation, version string) (InstallState, DoctorReport, error) {
	job, state, err := s.manager.start(operation, version)
	if err != nil {
		return state, DoctorReport{}, err
	}
	select {
	case <-job.done:
	case <-ctx.Done():
		return s.manager.installState(), DoctorReport{}, ctx.Err()
	}
	switch job.state.Stage {
	case "failed":
		return job.state, DoctorReport{}, errors.New(job.state.Error)
	case "canceled":
		return job.state, DoctorReport{}, context.Canceled
	}
	if job.state.PermissionSetupError != "" {
		return job.state, permissionSetupReport(job.state), nil
	}
	return job.state, s.Doctor(ctx), nil
}
