package cliapp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbruntime "slimebot/internal/runtime"
)

func TestAttachLocalHostPrefersDaemonAndCleansDeadState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SLIMEBOT_HOME", home)
	dbPath := filepath.Join(home, "data.db")
	status := func(token string) sbruntime.LocalHostState {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/daemon/status" || r.Header.Get("X-CLI-Token") != token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(sbruntime.DaemonStatus{Status: "ok", PID: os.Getpid(), DBPath: dbPath})
		}))
		t.Cleanup(server.Close)
		return sbruntime.LocalHostState{
			PID: os.Getpid(), Address: strings.TrimPrefix(server.URL, "http://"), Token: token, DBPath: dbPath,
		}
	}
	daemon, managed := status("daemon"), status("managed")
	if err := sbruntime.WriteDaemonState(daemon); err != nil {
		t.Fatal(err)
	}
	if err := sbruntime.WriteHostState(managed); err != nil {
		t.Fatal(err)
	}
	if got, ok := attachLocalHost(t.Context(), dbPath); !ok || got.Token != daemon.Token || got.Managed {
		t.Fatal("did not prefer the explicit daemon")
	}
	if _, ok := attachLocalHost(t.Context(), filepath.Join(home, "other.db")); ok {
		t.Fatal("attached to a different database")
	}
	deadDaemon := daemon
	deadDaemon.PID = 1 << 30
	if err := os.Remove(sbruntime.DaemonStatePath()); err != nil {
		t.Fatal(err)
	}
	if err := sbruntime.WriteDaemonState(deadDaemon); err != nil {
		t.Fatal(err)
	}
	if got, ok := attachLocalHost(t.Context(), dbPath); !ok || got.Token != managed.Token || !got.Managed {
		t.Fatal("did not fall back to the managed host")
	}
	if _, err := sbruntime.ReadDaemonState(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dead daemon state survived discovery: %v", err)
	}
	managed.PID = deadDaemon.PID
	if err := os.Remove(sbruntime.HostStatePath()); err != nil {
		t.Fatal(err)
	}
	if err := sbruntime.WriteHostState(managed); err != nil {
		t.Fatal(err)
	}
	if _, ok := attachLocalHost(t.Context(), dbPath); ok {
		t.Fatal("attached to a host with a dead PID")
	}
	if _, err := sbruntime.ReadHostState(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dead host state survived discovery: %v", err)
	}
}

func TestFindBundledElectronBinary(t *testing.T) {
	t.Run("windows layout", func(t *testing.T) {
		root := t.TempDir()
		electronExe := filepath.Join(root, "SlimeBot.exe")
		cliExe := filepath.Join(root, "resources", "bin", "slimebot.exe")
		if err := os.MkdirAll(filepath.Dir(cliExe), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(electronExe, []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := findBundledElectronBinary(cliExe, "windows"); got != electronExe {
			t.Fatalf("got %q, want %q", got, electronExe)
		}
	})

	t.Run("darwin bundle layout", func(t *testing.T) {
		root := t.TempDir()
		electronBin := filepath.Join(root, "Contents", "MacOS", "SlimeBot")
		cliBin := filepath.Join(root, "Contents", "Resources", "bin", "slimebot")
		if err := os.MkdirAll(filepath.Dir(electronBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(cliBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(electronBin, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := findBundledElectronBinary(cliBin, "darwin"); got != electronBin {
			t.Fatalf("got %q, want %q", got, electronBin)
		}
	})
}
