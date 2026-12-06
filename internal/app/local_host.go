package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"slimebot/internal/auth"
	"slimebot/internal/config"
	"slimebot/internal/constants"
	"slimebot/internal/runtime"
)

const (
	localHostIdleTimeout = 30 * time.Second
	leaseTimeout         = 30 * time.Second
)

type clientLease struct {
	ID   string `json:"clientId"`
	Kind string `json:"kind"`
	PID  int    `json:"pid"`
	seen time.Time
}

type localHost struct {
	core         *Core
	browser      browserBridgeSlot
	desktopToken string
	cliToken     string
	managed      bool
	idleTimeout  time.Duration
	leaseTimeout time.Duration

	mu        sync.Mutex
	leases    map[string]clientLease
	requests  int
	idleSince time.Time
	closing   bool
	stopping  chan struct{}
	drained   chan struct{}
}

func newSharedApp(cfg config.Config, mode string, idleTimeout time.Duration) (*App, error) {
	dbPath, err := filepath.Abs(cfg.DBPath)
	if err != nil {
		return nil, fmt.Errorf("resolve local host database path: %w", err)
	}
	cfg.DBPath = dbPath
	host := &localHost{
		managed: mode == "host", idleTimeout: idleTimeout, leaseTimeout: leaseTimeout,
		leases: make(map[string]clientLease), stopping: make(chan struct{}), drained: make(chan struct{}),
	}
	return newApp(cfg, mode, auth.GenerateCLIToken(), nil, host)
}

// RunLocalHost owns the shared database until shutdown is requested or the host
// has been idle without any connected clients.
func RunLocalHost(ctx context.Context) error {
	if err := runtime.EnsureAndLoadEnv(); err != nil {
		return err
	}
	cfg, err := config.LoadValidated()
	if err != nil {
		return err
	}
	app, err := newSharedApp(cfg, "host", localHostIdleTimeout)
	if err != nil {
		return err
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
		defer cancel()
		app.Close(shutdown)
	}()
	if err := app.Start(ctx); err != nil {
		return fmt.Errorf("start local host: %w", err)
	}
	select {
	case <-ctx.Done():
	case <-app.host.stopping:
	}
	return nil
}

// Chat and terminal WebSocket handlers stay on the request stack until their
// connections close, so the same counter covers both HTTP and WebSocket work.
func (h *localHost) trackRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		if h.closing {
			h.mu.Unlock()
			http.Error(w, "Local host is shutting down.", http.StatusServiceUnavailable)
			return
		}
		h.requests++
		h.idleSince = time.Time{}
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			h.requests--
			if h.closing && h.requests == 0 {
				close(h.drained)
			}
			h.mu.Unlock()
		}()
		next.ServeHTTP(w, r)
	})
}

func (h *localHost) stopAccepting() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopLocked()
}

func (h *localHost) stopLocked() {
	if h.closing {
		return
	}
	h.closing = true
	close(h.stopping)
	if h.requests == 0 {
		close(h.drained)
	}
}

func (h *localHost) watch(ctx context.Context, cancel context.CancelFunc, busy func() bool) {
	interval := 5 * time.Second
	if h.managed {
		interval = min(interval, h.idleTimeout/5)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.stopping:
			cancel()
			return
		case <-ticker.C:
			h.checkIdle(time.Now(), busy)
		}
	}
}

func (h *localHost) checkIdle(now time.Time, busy func() bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLeases(now)
	if !h.managed || h.closing {
		return
	}
	if len(h.leases) != 0 || h.requests != 0 || busy() {
		h.idleSince = time.Time{}
		return
	}
	if h.idleSince.IsZero() {
		h.idleSince = now
	}
	if now.Sub(h.idleSince) >= h.idleTimeout {
		h.stopLocked()
	}
}

func (h *localHost) pruneLeases(now time.Time) {
	for id, lease := range h.leases {
		if now.Sub(lease.seen) >= h.leaseTimeout || !runtime.IsPIDAlive(lease.PID) {
			delete(h.leases, id)
			if lease.Kind == "desktop" {
				h.browser.unregister(id)
			}
		}
	}
}

func (h *localHost) DesktopAttached() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLeases(time.Now())
	for _, lease := range h.leases {
		if lease.Kind == "desktop" {
			return true
		}
	}
	return h.browser.Available()
}

var validClientID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func clientKind(r *http.Request) string {
	if constants.ClientSurfaceFromContext(r.Context()) == constants.ClientSurfaceWeb {
		return "desktop"
	}
	return "cli"
}

func (h *localHost) Heartbeat(w http.ResponseWriter, r *http.Request) {
	var lease clientLease
	if !readHostJSON(w, r, &lease) {
		return
	}
	if !validClientID.MatchString(lease.ID) || lease.Kind != clientKind(r) || lease.PID <= 0 || lease.PID > 1<<31-1 {
		http.Error(w, "Invalid client lease.", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		http.Error(w, "Local host is shutting down.", http.StatusServiceUnavailable)
		return
	}
	if previous, exists := h.leases[lease.ID]; exists && (previous.Kind != lease.Kind || previous.PID != lease.PID) {
		http.Error(w, "Client lease belongs to another client.", http.StatusConflict)
		return
	}
	lease.seen = time.Now()
	h.leases[lease.ID] = lease
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		OK                bool `json:"ok"`
		BrowserRegistered bool `json:"browserRegistered,omitempty"`
	}{true, lease.Kind == "desktop" && h.browser.registeredTo(lease.ID)})
}

func (h *localHost) Release(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "clientId")
	h.mu.Lock()
	defer h.mu.Unlock()
	if lease, ok := h.leases[id]; ok && lease.Kind == clientKind(r) {
		delete(h.leases, id)
		if lease.Kind == "desktop" {
			h.browser.unregister(id)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *localHost) RegisterBrowser(w http.ResponseWriter, r *http.Request) {
	var input struct {
		browserStartup
		ClientID     string `json:"clientId"`
		RendererPath string `json:"rendererPath"`
	}
	if !readHostJSON(w, r, &input) {
		return
	}
	if strings.EqualFold(input.Token, h.desktopToken) || strings.EqualFold(input.Token, h.cliToken) {
		http.Error(w, "The browser token must be independent.", http.StatusBadRequest)
		return
	}
	bridge, err := newBrowserBridge(input.browserStartup)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		http.Error(w, "Local host is shutting down.", http.StatusServiceUnavailable)
		return
	}
	if input.ClientID != "" && h.leases[input.ClientID].Kind != "desktop" {
		http.Error(w, "Register a Desktop client lease first.", http.StatusConflict)
		return
	}
	var renderer *os.Root
	if input.RendererPath != "" {
		renderer, err = openDesktopRenderer(input.RendererPath)
		if err != nil {
			http.Error(w, "The desktop renderer directory is unavailable.", http.StatusBadRequest)
			return
		}
	}
	h.browser.replace(bridge, renderer, input.ClientID)
	w.WriteHeader(http.StatusNoContent)
}

func openDesktopRenderer(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("renderer path must be absolute")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	index, err := root.Stat("index.html")
	if err != nil || !index.Mode().IsRegular() {
		_ = root.Close()
		return nil, fmt.Errorf("renderer index is unavailable")
	}
	return root, nil
}

func (h *localHost) UnregisterBrowser(w http.ResponseWriter, r *http.Request) {
	h.browser.unregister(r.URL.Query().Get("clientId"))
	w.WriteHeader(http.StatusNoContent)
}

func (h *localHost) Shutdown(w http.ResponseWriter, r *http.Request) {
	if !h.managed {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	h.stopAccepting()
}

func readHostJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<10))
	if err != nil || json.Unmarshal(raw, dst) != nil {
		http.Error(w, "Invalid request payload.", http.StatusBadRequest)
		return false
	}
	return true
}
