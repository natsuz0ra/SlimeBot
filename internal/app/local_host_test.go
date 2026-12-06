package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/config"
	"slimebot/internal/constants"
	"slimebot/internal/runtime"
	"slimebot/internal/sandbox"
	"slimebot/internal/server/middleware"
)

func sharedTestConfig(t *testing.T) config.Config {
	t.Helper()
	home := t.TempDir()
	t.Setenv("SLIMEBOT_HOME", home)
	return config.Config{
		DBPath:         filepath.Join(home, "data.db"),
		SkillsRoot:     filepath.Join(home, "skills"),
		ChatUploadRoot: filepath.Join(home, "uploads"),
	}
}

func startSharedTestApp(t *testing.T, app *App) func() {
	t.Helper()
	closeApp := sync.OnceFunc(func() { app.Close(context.Background()) })
	t.Cleanup(closeApp)
	if err := app.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return closeApp
}

func TestSharedLocalTokensAndCLIWorkingDirectories(t *testing.T) {
	handler := middleware.RequireLocalToken("cli", "desktop")(middleware.DaemonCLIWorkspace(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			_ = json.NewEncoder(w).Encode([]any{
				ctx.Value(constants.ContextAuthUsername), constants.ClientSurfaceFromContext(ctx),
				sandbox.WorkingDirectoryFromContext(ctx),
			})
		})))
	dir1, dir2 := t.TempDir(), t.TempDir()
	for _, tc := range []struct {
		name, addr, cli, desktop, cwd string
		status                        int
		scope                         []string
	}{
		{"desktop", "127.0.0.1:4321", "", "desktop", dir1, 200, []string{"desktop", constants.ClientSurfaceWeb, ""}},
		{"cli 1", "127.0.0.1:4321", "cli", "", dir1, 200, []string{"admin", constants.ClientSurfaceCLI, dir1}},
		{"cli 2", "[::1]:4321", "cli", "", dir2, 200, []string{"admin", constants.ClientSurfaceCLI, dir2}},
		{"swapped", "127.0.0.1:4321", "desktop", "cli", "", 401, nil},
		{"remote", "192.0.2.1:4321", "cli", "desktop", "", 401, nil},
		{"query token", "127.0.0.1:4321", "", "", "", 401, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/?token=cli", nil)
			req.RemoteAddr = tc.addr
			req.Header.Set("X-CLI-Token", tc.cli)
			req.Header.Set("Authorization", "Bearer "+tc.desktop)
			req.Header.Set("X-CLI-Working-Directory", url.PathEscape(tc.cwd))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, expected %d", rec.Code, tc.status)
			}
			if tc.scope != nil {
				want, _ := json.Marshal(tc.scope)
				if strings.TrimSpace(rec.Body.String()) != string(want) {
					t.Fatalf("auth scope = %s, expected %s", rec.Body, want)
				}
			}
		})
	}
}

func TestManagedHostPublishesStateAndRetainsDatabaseOwnership(t *testing.T) {
	cfg := sharedTestConfig(t)
	app, err := newSharedApp(cfg, "host", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	closeApp := startSharedTestApp(t, app)

	state, err := runtime.ReadHostState()
	if err != nil || !state.Managed || state.PID != os.Getpid() || state.DBPath != cfg.DBPath ||
		len(state.DesktopToken) != 64 || len(state.Token) != 64 || state.Token == state.DesktopToken || state.StartedAt.IsZero() {
		t.Fatal("host state does not describe the running shared host")
	}
	if _, err := runtime.ReadDaemonState(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed host wrote daemon state: %v", err)
	}
	if goruntime.GOOS != "windows" {
		info, err := os.Stat(runtime.HostStatePath())
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("host state file mode: %v, %v", info, err)
		}
	}

	loser, err := newSharedApp(cfg, "host", time.Minute)
	if err == nil {
		loser.Close(context.Background())
		t.Fatal("a second host acquired the same database")
	}
	if !strings.Contains(err.Error(), "owns this database") {
		t.Fatalf("unexpected startup conflict: %v", err)
	}
	if _, err := runtime.ProbeLocalHost(t.Context(), state); err != nil {
		t.Fatalf("host lost readiness after another start attempt: %v", err)
	}
	if err := runtime.RemoveHostStateIfPID(state.PID + 1); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.ReadHostState(); err != nil {
		t.Fatalf("foreign PID removed host state: %v", err)
	}
	hostRequest(t, app, http.MethodPost, "/api/host/shutdown", "cli", "", 401)
	hostRequest(t, app, http.MethodPost, "/api/host/shutdown", "desktop", "", 202)
	closeApp()
	if _, err := runtime.ReadHostState(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("host state survived shutdown: %v", err)
	}
}

func TestDaemonDesktopBridgeAndRendererRegistration(t *testing.T) {
	app, err := NewDaemon(sharedTestConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	startSharedTestApp(t, app)
	state, err := runtime.ReadDaemonState()
	if err != nil || state.Managed || state.DesktopToken == "" {
		t.Fatalf("missing explicit daemon Desktop credentials: %v", err)
	}
	if app.host.browser.Available() {
		t.Fatal("browser bridge available before Desktop registration")
	}

	browserToken := strings.Repeat("ab", 32)
	browser := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/automation" || r.Header.Get("Authorization") != "Bearer "+browserToken {
			t.Error("invalid request sent to browser bridge")
		}
		_, _ = w.Write([]byte(`{"output":{"ready":true}}`))
	}))
	defer browser.Close()
	port := browser.Listener.Addr().(*net.TCPAddr).Port
	renderer := t.TempDir()
	if err := os.WriteFile(filepath.Join(renderer, "index.html"), []byte("installed Desktop renderer"), 0600); err != nil {
		t.Fatal(err)
	}

	const bridgePath = "/api/desktop/browser-bridge"
	hostRequest(t, app, http.MethodPut, bridgePath, "cli", `{}`, 401)
	hostRequest(t, app, http.MethodDelete, bridgePath, "cli", "", 401)
	hostRequest(t, app, http.MethodPost, "/api/host/shutdown", "desktop", "", 404)
	for _, token := range []string{state.Token, strings.ToUpper(state.DesktopToken)} {
		body := fmt.Sprintf(`{"port":%d,"token":%q}`, port, token)
		hostRequest(t, app, http.MethodPut, bridgePath, "desktop", body, 400)
	}
	lease := leasePayload("desktop-client", "desktop", os.Getpid())
	hostRequest(t, app, http.MethodPost, "/api/host/clients", "desktop", lease, 200)
	body, err := json.Marshal(map[string]any{
		"port": port, "token": browserToken, "clientId": "desktop-client", "rendererPath": renderer,
	})
	if err != nil {
		t.Fatal(err)
	}
	hostRequest(t, app, http.MethodPut, bridgePath, "desktop", string(body), 204)
	if !app.host.browser.Available() {
		t.Fatal("bridge registration did not make the browser available")
	}
	result, err := app.host.browser.BrowserAction(t.Context(), "session", "status", nil)
	if err != nil || result.Output != `{"ready":true}` {
		t.Fatalf("browser action = %+v, %v", result, err)
	}
	if rec := hostRequest(t, app, http.MethodGet, "/", "desktop", "", 200); rec.Body.String() != "installed Desktop renderer" {
		t.Fatalf("unexpected Desktop renderer: %s", rec.Body)
	}
	hostRequest(t, app, http.MethodGet, "/", "cli", "", 404)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+state.DesktopToken)
	rec := httptest.NewRecorder()
	app.httpServer.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("remote renderer status: %d", rec.Code)
	}
	hostRequest(t, app, http.MethodPost, "/api/update/apply", "cli", "{}", 404)
	hostRequest(t, app, http.MethodDelete, bridgePath+"?clientId=old-client", "desktop", "", 204)
	if !app.host.browser.Available() {
		t.Fatal("a previous Desktop registration removed the current bridge")
	}
	hostRequest(t, app, http.MethodDelete, bridgePath+"?clientId=desktop-client", "desktop", "", 204)
	if app.host.browser.Available() {
		t.Fatal("browser remained available after Desktop detached")
	}
}

func leasePayload(id, kind string, pid int) string {
	return fmt.Sprintf(`{"clientId":%q,"kind":%q,"pid":%d}`, id, kind, pid)
}

func hostRequest(t *testing.T, app *App, method, path, kind, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:11000"
	if kind == "desktop" {
		req.Header.Set("Authorization", "Bearer "+app.desktopToken)
	} else if kind == "cli" {
		req.Header.Set("X-CLI-Token", app.cliToken)
	}
	res := httptest.NewRecorder()
	app.httpServer.Handler.ServeHTTP(res, req)
	if res.Code != want {
		t.Fatalf("%s %s (%s) = %d, want %d. %s", method, path, kind, res.Code, want, res.Body)
	}
	return res
}

func TestManagedHostWaitsForOtherClientsAndWebSocket(t *testing.T) {
	const grace = 100 * time.Millisecond
	app, err := newSharedApp(sharedTestConfig(t), "host", grace)
	if err != nil {
		t.Fatal(err)
	}
	closeApp := startSharedTestApp(t, app)
	const clients = "/api/host/clients"
	desktop := leasePayload("first", "desktop", os.Getpid())
	cli := leasePayload("second", "cli", os.Getpid())
	hostRequest(t, app, http.MethodPost, clients, "desktop", desktop, 200)
	hostRequest(t, app, http.MethodPost, clients, "cli", cli, 200)
	hostRequest(t, app, http.MethodDelete, clients+"/first", "desktop", "", 204)
	assertHostRunning(t, app, 2*grace)
	hostRequest(t, app, http.MethodPost, clients, "cli", cli, 200)

	headers := http.Header{"X-Cli-Token": {app.cliToken}}
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+app.Addr()+"/ws/chat", headers)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	hostRequest(t, app, http.MethodDelete, clients+"/second", "cli", "", 204)
	assertHostRunning(t, app, 2*grace)
	_ = conn.Close()
	select {
	case <-app.host.stopping:
	case <-time.After(3 * time.Second):
		t.Fatal("managed host did not stop after its last WebSocket closed")
	}
	closeApp()
	if _, err := runtime.ReadHostState(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("host state survived idle shutdown: %v", err)
	}
}

func assertHostRunning(t *testing.T, app *App, duration time.Duration) {
	t.Helper()
	select {
	case <-app.host.stopping:
		t.Fatal("host stopped while still in use")
	case <-time.After(duration):
	}
}

func TestManagedHostChecksExpiredLeasesAndActiveWork(t *testing.T) {
	app, err := newSharedApp(sharedTestConfig(t), "host", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close(context.Background()) })
	h := app.host
	now := time.Now()
	h.leases["alive"] = clientLease{PID: os.Getpid(), seen: now}
	h.leases["expired"] = clientLease{PID: os.Getpid(), seen: now.Add(-h.leaseTimeout)}
	h.leases["dead"] = clientLease{PID: 1 << 30, seen: now}
	h.checkIdle(now, func() bool { return false })
	if len(h.leases) != 1 || h.leases["alive"].PID != os.Getpid() {
		t.Fatal("lease cleanup failed")
	}
	delete(h.leases, "alive")
	h.checkIdle(now.Add(2*time.Second), func() bool { return true })
	h.checkIdle(now.Add(4*time.Second), func() bool { return true })
	if h.closing || !h.idleSince.IsZero() {
		t.Fatal("active work did not prevent idle shutdown")
	}
	h.checkIdle(now.Add(5*time.Second), func() bool { return false })
	if h.closing {
		t.Fatal("idle grace period was skipped")
	}
	h.checkIdle(now.Add(6*time.Second), func() bool { return false })
	if !h.closing {
		t.Fatal("idle host did not stop after the grace period")
	}
}
