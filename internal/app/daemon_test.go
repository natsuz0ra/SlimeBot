package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"slimebot/internal/config"
	"slimebot/internal/domain"
	"slimebot/internal/runtime"
)

func TestDaemonStartsPlatformsAndRequiresLocalToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SLIMEBOT_HOME", home)
	cfg := config.Config{
		DBPath: filepath.Join(home, "data.db"), DaemonListenAddr: "0.0.0.0:0",
		SkillsRoot: filepath.Join(home, "skills"), ChatUploadRoot: filepath.Join(home, "uploads"),
	}
	daemon, err := NewDaemon(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		daemon.Close(context.Background())
		if _, err := runtime.ReadDaemonState(); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("state survived daemon shutdown: %v", err)
		}
	})

	if _, err := daemon.core.Repo.CreateMessagePlatformConfig(t.Context(), domain.MessagePlatformConfig{
		Platform: "webhook", DisplayName: "Webhook", IsEnabled: true, AuthConfigJSON: `{"secret":"test-secret"}`,
	}); err != nil {
		t.Fatal(err)
	}
	nextRun := time.Now().Add(time.Hour)
	if err := daemon.core.Repo.CreateScheduledTask(t.Context(), &domain.ScheduledTask{
		Name: "later", Prompt: "report", Status: domain.ScheduledTaskStatusScheduled, NextRunAt: &nextRun,
	}); err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	state, err := runtime.ReadDaemonState()
	if err != nil {
		t.Fatal(err)
	}
	if state.DBPath != cfg.DBPath || state.PID != os.Getpid() || state.Token != daemon.CLIToken() || state.StartedAt.IsZero() {
		t.Fatal("daemon state does not describe the running daemon")
	}
	if goruntime.GOOS != "windows" {
		info, err := os.Stat(runtime.DaemonStatePath())
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("daemon state file mode: %v, %v", info, err)
		}
	}
	// The platform manager attaches the webhook asynchronously after Start.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for {
		status, err := runtime.ProbeDaemon(ctx, state)
		if err != nil || status.EnabledPlatforms != 1 || status.ActiveScheduledTasks != 1 || status.ConnectedPlatforms > 1 {
			t.Fatalf("status = %+v, error = %v", status, err)
		}
		if status.ConnectedPlatforms == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("webhook did not connect: %+v, error = %v", status, ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, tc := range []struct {
		method, path, address, token, authorization string
		want                                        int
	}{
		{http.MethodGet, "/api/daemon/status", "127.0.0.1:10000", "", "", http.StatusUnauthorized},
		{http.MethodGet, "/api/daemon/status", "192.0.2.1:10000", state.Token, "", http.StatusUnauthorized},
		{http.MethodGet, "/ws/chat", "192.0.2.1:10000", state.Token, "", http.StatusUnauthorized},
		{http.MethodGet, "/", "127.0.0.1:10000", "", "", http.StatusNotFound},
		{http.MethodPost, "/api/webhooks/platforms/webhook", "192.0.2.1:10000", "", "Bearer test-secret", http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}"))
		req.RemoteAddr = tc.address
		req.Header.Set("X-CLI-Token", tc.token)
		req.Header.Set("Authorization", tc.authorization)
		rec := httptest.NewRecorder()
		daemon.httpServer.Handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s from %s = %d, want %d", tc.method, tc.path, tc.address, rec.Code, tc.want)
		}
	}
	if err := runtime.RemoveDaemonStateIfPID(state.PID + 1); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.ReadDaemonState(); err != nil {
		t.Fatalf("foreign PID removed daemon state: %v", err)
	}
}
