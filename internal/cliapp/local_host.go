package cliapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"slimebot/internal/auth"
	sbruntime "slimebot/internal/runtime"
)

func attachLocalHost(ctx context.Context, dbPath string) (sbruntime.LocalHostState, bool) {
	for _, source := range []struct {
		read   func() (sbruntime.LocalHostState, error)
		remove func(int) error
	}{
		{sbruntime.ReadDaemonState, sbruntime.RemoveDaemonStateIfPID},
		{sbruntime.ReadHostState, sbruntime.RemoveHostStateIfPID},
	} {
		state, err := source.read()
		if err != nil {
			continue
		}
		if !sbruntime.IsPIDAlive(state.PID) {
			_ = source.remove(state.PID)
			continue
		}
		if state.DBPath == dbPath || runtime.GOOS == "windows" && strings.EqualFold(state.DBPath, dbPath) {
			if _, err := sbruntime.ProbeLocalHost(ctx, state); err == nil {
				return state, true
			}
		}
	}
	return sbruntime.LocalHostState{}, false
}

func connectLocalHost(ctx context.Context, dbPath string) (sbruntime.LocalHostState, func(), error) {
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	var child <-chan error
	var lastErr error
	var lastSpawn time.Time
	for startup.Err() == nil {
		if state, ok := attachLocalHost(startup, dbPath); ok {
			release, err := leaseLocalHost(startup, ctx, state)
			if err == nil {
				return state, release, nil
			}
			lastErr = err
		}
		if child == nil && time.Since(lastSpawn) >= time.Second {
			lastSpawn = time.Now()
			var err error
			child, err = startLocalHostProcess()
			if err != nil {
				return sbruntime.LocalHostState{}, nil, fmt.Errorf("launch local host: %w", err)
			}
		}
		select {
		case err := <-child:
			child = nil
			if err != nil {
				lastErr = err
			}
		case <-ticker.C:
		case <-startup.Done():
		}
	}
	if lastErr == nil {
		lastErr = startup.Err()
	}
	return sbruntime.LocalHostState{}, nil, fmt.Errorf("local host did not become ready for %s: %w", dbPath, lastErr)
}

func startLocalHostProcess() (<-chan error, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "local-host")
	detachLocalHostProcess(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return done, nil
}

var localHostClient = &http.Client{
	Timeout:       2 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func leaseLocalHost(startup, lifetime context.Context, state sbruntime.LocalHostState) (func(), error) {
	if !state.Managed && state.DesktopToken == "" {
		// An explicit daemon from a previous release has no lease endpoints.
		return func() {}, nil
	}
	id := auth.GenerateCLIToken()
	body, err := json.Marshal(map[string]any{"clientId": id, "kind": "cli", "pid": os.Getpid()})
	if err != nil {
		return nil, err
	}
	const clients = "/api/host/clients"
	if err := sendLease(startup, state, http.MethodPost, clients, body); err != nil {
		return nil, err
	}

	ctx, stop := context.WithCancel(lifetime)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = sendLease(ctx, state, http.MethodPost, clients, body)
			}
		}
	}()
	return func() {
		stop()
		<-done
		_ = sendLease(context.Background(), state, http.MethodDelete, clients+"/"+id, nil)
	}, nil
}

func sendLease(ctx context.Context, state sbruntime.LocalHostState, method, path string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+state.Address+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-CLI-Token", state.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := localHostClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("local host client lease: %s", resp.Status)
	}
	return nil
}
