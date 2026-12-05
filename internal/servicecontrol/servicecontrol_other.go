//go:build !darwin && !windows

package servicecontrol

import kservice "github.com/kardianos/service"

type kardianosBackend struct {
	kservice.Service
}

func newServiceBackend(cfg *kservice.Config) (serviceBackend, error) {
	cfg.Option["SystemdScript"] = systemdUserService
	svc, err := kservice.New(nil, cfg)
	if err != nil {
		return nil, err
	}
	return &kardianosBackend{Service: svc}, nil
}

func (b *kardianosBackend) Status() (string, error) {
	status, err := b.Service.Status()
	if err != nil {
		return "", err
	}
	switch status {
	case kservice.StatusRunning:
		return "running", nil
	case kservice.StatusStopped:
		return "stopped", nil
	default:
		return "unknown", nil
	}
}

const systemdUserService = `[Unit]
Description={{.Description}}

[Service]
ExecStart={{.Path|cmd}}{{range .Arguments}} {{.|cmd}}{{end}}
{{if .WorkingDirectory}}WorkingDirectory={{.WorkingDirectory|cmd}}{{end}}
Restart={{.Restart}}
RestartSec=5

[Install]
WantedBy=default.target
`
