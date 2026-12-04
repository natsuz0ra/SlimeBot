package servicecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"slimebot/internal/runtime"
)

func TestServiceConfigUsesUserService(t *testing.T) {
	t.Setenv("SLIMEBOT_HOME", "")
	cfg := serviceConfig()

	if cfg.Name != serviceName {
		t.Fatalf("service name = %q, want %q", cfg.Name, serviceName)
	}
	if !reflect.DeepEqual(cfg.Arguments, []string{"service", "run"}) {
		t.Fatalf("arguments = %#v, want service run", cfg.Arguments)
	}
	if cfg.Executable == "" {
		t.Fatal("executable should not be empty")
	}
	if got, ok := cfg.Option["UserService"].(bool); !ok || !got {
		t.Fatalf("UserService option = %#v, want true", cfg.Option["UserService"])
	}
}

func TestWaitForDaemonProbesOnlyTheNewInstance(t *testing.T) {
	t.Setenv("SLIMEBOT_HOME", t.TempDir())
	dbPath := filepath.Join(runtime.SlimeBotHomeDir(), "data.db")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/daemon/status" || req.Header.Get("X-CLI-Token") != "new-token" {
			t.Errorf("unexpected daemon probe request: %s", req.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(runtime.DaemonStatus{Status: "ok", PID: os.Getpid(), DBPath: dbPath})
	}))
	defer server.Close()
	state := runtime.DaemonState{
		PID: os.Getpid(), Address: strings.TrimPrefix(server.URL, "http://"), DBPath: dbPath, Token: "old-token",
	}
	previous := state
	if err := runtime.WriteDaemonState(state); err != nil {
		t.Fatal(err)
	}
	expired, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := waitForDaemon(expired, previous); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait with old state = %v", err)
	}
	state.Token = "new-token"
	if err := runtime.WriteDaemonState(state); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	found, status, err := waitForDaemon(ctx, previous)
	if err != nil || found.Token != state.Token || status.PID != state.PID {
		t.Fatalf("restart readiness did not confirm the new daemon: status = %+v, err = %v", status, err)
	}
}
