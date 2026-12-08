package platforms

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"slimebot/internal/domain"
)

type ConfigSource interface {
	ListMessagePlatformConfigs(ctx context.Context) ([]domain.MessagePlatformConfig, error)
}

type managedRunner struct {
	configID   string
	configHash [sha256.Size]byte
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	adapter    RuntimeAdapter
	stopErr    error
}

type Manager struct {
	source   ConfigSource
	deps     AdapterDeps
	updateMu sync.Mutex
	mu       sync.RWMutex
	ctx      context.Context
	cancel   context.CancelFunc
	registry map[string]AdapterFactory
	runners  map[string]*managedRunner
	tails    map[string]*managedRunner
	statuses map[string]PlatformStatus
}

func NewManager(source ConfigSource, deps AdapterDeps) *Manager {
	return &Manager{
		source: source, deps: deps, registry: make(map[string]AdapterFactory),
		runners: make(map[string]*managedRunner), tails: make(map[string]*managedRunner),
		statuses: make(map[string]PlatformStatus),
	}
}

func (m *Manager) Register(platform string, factory AdapterFactory) error {
	spec, ok := findPlatformSpec(platform)
	if !ok || factory == nil {
		return errors.New("invalid message platform registration")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.registry[spec.ID]; exists {
		return errors.New("message platform adapter is already registered")
	}
	m.registry[spec.ID] = factory
	return nil
}

func (m *Manager) Start(ctx context.Context) error {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	if m.ctx == nil {
		m.ctx, m.cancel = context.WithCancel(ctx)
	}
	return m.reconcile(ctx)
}

func (m *Manager) Reconcile(ctx context.Context) error {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	return m.reconcile(ctx)
}

func (m *Manager) reconcile(ctx context.Context) error {
	if m.ctx == nil || m.ctx.Err() != nil {
		return nil
	}
	configs, err := m.source.ListMessagePlatformConfigs(ctx)
	if err != nil {
		return errors.New("could not load message platform configurations")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	current := make(map[string]bool, len(configs))
	for _, cfg := range configs {
		platform := strings.ToLower(strings.TrimSpace(cfg.Platform))
		current[platform] = true
		factory := m.registry[platform]
		previous := m.runners[platform]
		// Preserve a running connection when only presentation settings change.
		hash := configFingerprint(platform, cfg.AuthConfigJSON)
		if cfg.IsEnabled && previous != nil && previous.configID == cfg.ID && previous.configHash == hash {
			continue
		}
		m.retireLocked(platform)
		switch {
		case !cfg.IsEnabled:
			m.statuses[platform] = PlatformStatus{Platform: platform, State: PlatformDisabled}
		case factory == nil:
			m.statuses[platform] = PlatformStatus{Platform: platform, State: PlatformStopped}
		default:
			ctx, cancel := context.WithCancel(m.ctx)
			runner := &managedRunner{configID: cfg.ID, configHash: hash, ctx: ctx, cancel: cancel, done: make(chan struct{})}
			predecessor := m.tails[platform]
			m.runners[platform], m.tails[platform] = runner, runner
			m.statuses[platform] = PlatformStatus{Platform: platform, State: PlatformConnecting}
			go m.run(ctx, platform, cfg.ID, cfg.AuthConfigJSON, runner, predecessor, factory)
		}
	}
	for platform := range m.statuses {
		if !current[platform] {
			m.retireLocked(platform)
			delete(m.statuses, platform)
		}
	}
	return nil
}

func configFingerprint(platform, raw string) [sha256.Size]byte {
	if values, err := decodeAuthConfig(platform, raw); err == nil {
		// Proactive delivery reads this setting from storage for each send.
		delete(values, "homeChannel")
		// JSON object order and whitespace do not change the adapter configuration.
		normalized, _ := json.Marshal(values)
		return sha256.Sum256(normalized)
	}
	return sha256.Sum256([]byte(raw))
}

func (m *Manager) retireLocked(platform string) {
	if runner := m.runners[platform]; runner != nil {
		delete(m.runners, platform)
		runner.cancel()
	}
}

func (m *Manager) run(ctx context.Context, platform, configID, raw string, runner, predecessor *managedRunner, factory AdapterFactory) {
	defer func() {
		m.mu.Lock()
		if ctx.Err() != nil && m.runners[platform] == runner {
			delete(m.runners, platform)
			m.setStateLocked(platform, PlatformStopped, "")
		}
		if m.tails[platform] == runner {
			delete(m.tails, platform)
		}
		close(runner.done)
		m.mu.Unlock()
	}()
	if predecessor != nil {
		<-predecessor.done
	}
	if ctx.Err() != nil {
		return
	}
	if err := ValidateAuthConfig(platform, raw); err != nil {
		m.setRunnerState(platform, runner, PlatformError, err.Error())
		return
	}

	backoff := time.Second
	for ctx.Err() == nil {
		attempt, cancel := context.WithCancel(ctx)
		m.setRunnerState(platform, runner, PlatformConnecting, "")
		deps := m.deps
		deps.ConfigID = configID
		deps.ReportConnection = func(err error) {
			m.reportConnection(attempt, platform, runner, err)
		}
		adapter, err := factory(raw, deps)
		if err == nil && adapter.Platform() != platform {
			err = PublicConnectionError("Message platform factory returned an adapter for a different platform.")
		}
		if err == nil {
			err = adapter.Start(attempt)
			if err == nil && attempt.Err() == nil {
				m.attachRunner(platform, runner, adapter)
				<-attempt.Done()
			}
			cancel()
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
			if stopErr := adapter.Stop(stopCtx); stopErr != nil && ctx.Err() != nil {
				runner.stopErr = errors.New(connectionErrorMessage(stopErr))
			}
			stopCancel()
		} else {
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		m.setRunnerState(platform, runner, PlatformError, connectionErrorMessage(err))
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(2*backoff, 30*time.Second)
	}
}

func (m *Manager) setRunnerState(platform string, runner *managedRunner, state, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runners[platform] != runner {
		return
	}
	runner.adapter = nil
	m.setStateLocked(platform, state, message)
}

func (m *Manager) attachRunner(platform string, runner *managedRunner, adapter RuntimeAdapter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runners[platform] == runner {
		runner.adapter = adapter
		if m.statuses[platform].State == PlatformConnecting {
			m.setStateLocked(platform, PlatformConnected, "")
		}
	}
}

func (m *Manager) reportConnection(ctx context.Context, platform string, runner *managedRunner, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runners[platform] != runner || ctx.Err() != nil {
		return
	}
	if err != nil {
		m.setStateLocked(platform, PlatformError, connectionErrorMessage(err))
	} else {
		m.setStateLocked(platform, PlatformConnected, "")
	}
}

func (m *Manager) setStateLocked(platform, state, message string) {
	status := PlatformStatus{Platform: platform, State: state, LastError: message}
	if state == PlatformConnected {
		status.ConnectedAt = m.statuses[platform].ConnectedAt
		if status.ConnectedAt == nil {
			now := time.Now().UTC()
			status.ConnectedAt = &now
		}
	}
	m.statuses[platform] = status
}

func (m *Manager) StopAll(ctx context.Context) error {
	m.updateMu.Lock()
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.ctx, m.cancel = nil, nil
	}
	for platform := range m.runners {
		m.retireLocked(platform)
		m.statuses[platform] = PlatformStatus{Platform: platform, State: PlatformStopped}
	}
	tails := make([]*managedRunner, 0, len(m.tails))
	for _, runner := range m.tails {
		tails = append(tails, runner)
	}
	m.mu.Unlock()
	m.updateMu.Unlock()

	var stopErr error
	for _, runner := range tails {
		select {
		case <-runner.done:
			stopErr = errors.Join(stopErr, runner.stopErr)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return stopErr
}

func (m *Manager) Statuses() map[string]PlatformStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	statuses := make(map[string]PlatformStatus, len(m.statuses))
	for platform, status := range m.statuses {
		if status.ConnectedAt != nil {
			at := *status.ConnectedAt
			status.ConnectedAt = &at
		}
		statuses[platform] = status
	}
	return statuses
}

func (m *Manager) ServeWebhook(platform string, w http.ResponseWriter, r *http.Request) {
	m.mu.RLock()
	runner := m.runners[platform]
	var handler WebhookAdapter
	if runner != nil && runner.ctx.Err() == nil {
		handler, _ = runner.adapter.(WebhookAdapter)
	}
	m.mu.RUnlock()
	if handler == nil {
		http.NotFound(w, r)
		return
	}
	handler.HandleWebhook(w, r)
}

func (m *Manager) TestConnection(ctx context.Context, platform, rawAuthJSON string) error {
	spec, ok := findPlatformSpec(platform)
	if !ok {
		return errors.New("unknown message platform")
	}
	if err := ValidateAuthConfig(spec.ID, rawAuthJSON); err != nil {
		return err
	}
	m.mu.RLock()
	factory := m.registry[spec.ID]
	m.mu.RUnlock()
	if factory == nil {
		return errors.New("message platform adapter is unavailable")
	}
	deps := m.deps
	deps.ReportConnection = func(error) {}
	adapter, err := factory(rawAuthJSON, deps)
	if err != nil {
		return errors.New(connectionErrorMessage(err))
	}
	tester, ok := adapter.(ConnectionTester)
	if !ok {
		return errors.New("message platform does not support connection tests")
	}
	if err := tester.TestConnection(ctx); err != nil {
		return errors.New(connectionErrorMessage(err))
	}
	return nil
}

// PublicConnectionError is for adapter-authored diagnostics that contain no
// credentials, user input, or upstream response bodies.
type PublicConnectionError string

func (e PublicConnectionError) Error() string { return string(e) }

func connectionErrorMessage(err error) string {
	var public PublicConnectionError
	switch {
	case errors.As(err, &public):
		return public.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "Message platform connection timed out."
	case errors.Is(err, context.Canceled):
		return "Message platform connection was canceled."
	default:
		return "Message platform connection failed."
	}
}
