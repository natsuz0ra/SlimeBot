package computer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"

	sbruntime "slimebot/internal/runtime"
)

const commandUsage = "Usage: slimebot cua status [--refresh] | install [--version X.Y.Z] | update | uninstall | doctor"

func RunCommand(ctx context.Context, args []string, stdout io.Writer, service *Service) error {
	command := "status"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	if command == "help" || command == "--help" || command == "-h" {
		_, err := fmt.Fprintln(stdout, commandUsage)
		return err
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var version string
	var refresh bool
	switch command {
	case "status":
		flags.BoolVar(&refresh, "refresh", false, "check GitHub for new releases")
	case "install":
		flags.StringVar(&version, "version", "", "install a specific version")
	case "update", "uninstall", "doctor":
	default:
		return fmt.Errorf("unknown cua command %q\n%s", command, commandUsage)
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(stdout, commandUsage)
			return err
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(commandUsage)
	}

	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if daemon, ok := runningDaemon(ctx); ok {
		return daemon.run(ctx, command, version, refresh, encoder)
	}
	switch command {
	case "status":
		return encoder.Encode(service.Status(ctx, refresh))
	case "doctor":
		return encoder.Encode(service.Doctor(ctx))
	case "uninstall":
		if err := service.Uninstall(ctx); err != nil {
			return err
		}
		return encoder.Encode(map[string]bool{"ok": true})
	default:
		state, report, err := service.InstallAndDoctor(ctx, command, version)
		if err != nil {
			return err
		}
		return encoder.Encode(struct {
			Install InstallState `json:"install"`
			Doctor  DoctorReport `json:"doctor"`
		}{state, report})
	}
}

type daemonComputer struct {
	state  sbruntime.DaemonState
	client *http.Client
}

func runningDaemon(ctx context.Context) (daemonComputer, bool) {
	state, err := sbruntime.ReadDaemonState()
	if err != nil {
		return daemonComputer{}, false
	}
	if _, err := sbruntime.ProbeDaemon(ctx, state); err != nil {
		return daemonComputer{}, false
	}
	client := &http.Client{
		Timeout:       2 * time.Minute,
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return daemonComputer{state, client}, true
}

func (d daemonComputer) request(ctx context.Context, method, path string, body io.Reader, dst any) error {
	url := "http://" + d.state.Address + "/api/computer-use/" + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-CLI-Token", d.state.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var result struct{ Error string }
		_ = json.NewDecoder(resp.Body).Decode(&result)
		return fmt.Errorf("computer-use API returned %s: %s", resp.Status, result.Error)
	}
	if dst == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

func (d daemonComputer) run(ctx context.Context, command, version string, refresh bool, encoder *json.Encoder) error {
	defer d.client.CloseIdleConnections()
	switch command {
	case "status":
		var status Status
		if err := d.request(ctx, http.MethodGet, fmt.Sprintf("status?refresh=%t", refresh), nil, &status); err != nil {
			return err
		}
		return encoder.Encode(status)
	case "doctor":
		var report DoctorReport
		if err := d.request(ctx, http.MethodPost, "doctor", nil, &report); err != nil {
			return err
		}
		return encoder.Encode(report)
	case "uninstall":
		if err := d.request(ctx, http.MethodDelete, "driver", nil, nil); err != nil {
			return err
		}
		return encoder.Encode(map[string]bool{"ok": true})
	default:
		var state InstallState
		var body io.Reader
		if version != "" {
			data, _ := json.Marshal(map[string]string{"version": version})
			body = bytes.NewReader(data)
		}
		if err := d.request(ctx, http.MethodPost, command, body, &state); err != nil {
			return err
		}
		ticker := time.NewTicker(750 * time.Millisecond)
		defer ticker.Stop()
		for state.Active {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				var status Status
				if err := d.request(ctx, http.MethodGet, "status", nil, &status); err != nil {
					return err
				}
				state = status.Install
			}
		}
		if state.Stage == "canceled" {
			return context.Canceled
		}
		if state.Error != "" {
			return errors.New(state.Error)
		}
		var report DoctorReport
		if state.PermissionSetupError != "" {
			report = permissionSetupReport(state)
		} else if err := d.request(ctx, http.MethodPost, "doctor", nil, &report); err != nil {
			return err
		}
		return encoder.Encode(struct {
			Install InstallState `json:"install"`
			Doctor  DoctorReport `json:"doctor"`
		}{state, report})
	}
}
