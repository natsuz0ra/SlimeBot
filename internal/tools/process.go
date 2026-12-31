package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var defaultProcessManager = NewProcessManager()

type processRunResult struct {
	Stdout     string
	Stderr     string
	ExitCode   int
	TimedOut   bool
	Error      string
	DurationMs int64
	Truncated  bool
}

type managedProcess struct {
	ID        string
	Command   string
	StartedAt time.Time
	EndedAt   time.Time
	Status    string
	Result    processRunResult
	cancel    context.CancelFunc
	done      chan struct{}
	notify    func(ProcessCompletion)
	notified  bool
}

type ProcessCompletion struct {
	ID               string `json:"processId"`
	Command          string `json:"command"`
	Output           string `json:"-"`
	Status           string `json:"status"`
	ExitCode         int    `json:"exitCode"`
	Shell            string `json:"-"`
	WorkingDirectory string `json:"-"`
	SandboxMode      string `json:"-"`
	TimeoutMs        int    `json:"-"`
	AutoWake         bool   `json:"-"`
}

type BackgroundObserver struct {
	AutoWakeDisabled bool
	Started          func(ProcessCompletion)
	Completed        func(ProcessCompletion)
}
type backgroundObserverKey struct{}

func WithBackgroundObserver(ctx context.Context, observer BackgroundObserver) context.Context {
	return context.WithValue(ctx, backgroundObserverKey{}, observer)
}

// BackgroundObserverFromContext exposes the completion bridge to long-running tools.
func BackgroundObserverFromContext(ctx context.Context) (BackgroundObserver, bool) {
	v, ok := ctx.Value(backgroundObserverKey{}).(BackgroundObserver)
	return v, ok
}

func processCompletion(item *managedProcess, spec ProcessSpec) ProcessCompletion {
	return ProcessCompletion{ID: item.ID, Command: item.Command, Output: formatManagedProcess(*item, true), Status: item.Status, ExitCode: item.Result.ExitCode, Shell: spec.Shell, WorkingDirectory: spec.WorkingDirectory, SandboxMode: spec.SandboxMode, TimeoutMs: spec.TimeoutMs, AutoWake: spec.AutoWake}
}

type ProcessManager struct {
	mu       sync.Mutex
	items    map[string]*managedProcess
	maxItems int
	specs    map[string]ProcessSpec
}

func NewProcessManager() *ProcessManager {
	return &ProcessManager{items: make(map[string]*managedProcess), specs: make(map[string]ProcessSpec), maxItems: 128}
}

type ProcessSpec struct {
	Shell, WorkingDirectory, SandboxMode string
	TimeoutMs                            int
	AutoWake                             bool
	WritableRoots                        []string
}

func (m *ProcessManager) Start(command string, runner func(context.Context) processRunResult) string {
	return m.StartWithSpec(command, ProcessSpec{}, runner)
}

func (m *ProcessManager) StartWithSpec(command string, spec ProcessSpec, runner func(context.Context) processRunResult) string {
	return m.StartWithID("", command, spec, runner)
}

func (m *ProcessManager) StartWithID(id, command string, spec ProcessSpec, runner func(context.Context) processRunResult) string {
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	// Never evict a running process: its cancellation handle and completion must
	// remain reachable. Admission fails when all managed slots are still busy.
	m.trimLocked()
	if len(m.items) >= m.maxItems {
		m.mu.Unlock()
		cancel()
		return ""
	}
	if strings.TrimSpace(id) == "" {
		id = "proc-" + uuid.NewString()
	} else if m.items[id] != nil {
		m.mu.Unlock()
		cancel()
		return ""
	}
	item := &managedProcess{
		ID:        id,
		Command:   strings.TrimSpace(command),
		StartedAt: time.Now(),
		Status:    "running",
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	m.items[id] = item
	m.specs[id] = spec
	m.trimLocked()
	m.mu.Unlock()

	go func() {
		defer close(item.done)
		result := runner(ctx)
		cancel()
		m.mu.Lock()
		var notify func(ProcessCompletion)
		var event ProcessCompletion
		if current := m.items[id]; current != nil {
			current.Result = result
			current.EndedAt = time.Now()
			if current.Status == "stopping" || current.Status == "stopped" {
				current.Status = "stopped"
			} else {
				current.Status = "completed"
			}
			if current.notify != nil && !current.notified {
				current.notified = true
				notify = current.notify
				event = processCompletion(current, spec)
			}
		}
		m.mu.Unlock()
		if notify != nil {
			notify(event)
		}
	}()
	return id
}

// Detach is safe even if the process completed immediately before detaching.
// Exactly one completion is delivered, always outside the manager lock.
func (m *ProcessManager) Detach(id string, notify func(ProcessCompletion)) bool {
	m.mu.Lock()
	item := m.items[id]
	if item == nil {
		m.mu.Unlock()
		return false
	}
	item.notify = notify
	var event ProcessCompletion
	ready := false
	if !item.EndedAt.IsZero() && !item.notified && notify != nil {
		item.notified = true
		event = processCompletion(item, m.specs[id])
		ready = true
	}
	m.mu.Unlock()
	if ready {
		notify(event)
	}
	return true
}

func (m *ProcessManager) Wait(ctx context.Context, id string, duration time.Duration) (processRunResult, bool, error) {
	m.mu.Lock()
	item := m.items[id]
	if item == nil {
		m.mu.Unlock()
		return processRunResult{}, false, fmt.Errorf("managed process not found")
	}
	done := item.done
	m.mu.Unlock()
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		m.Stop(id)
		return processRunResult{}, false, ctx.Err()
	case <-done:
		m.mu.Lock()
		result := item.Result
		m.mu.Unlock()
		return result, true, nil
	case <-timer.C:
		return processRunResult{}, false, nil
	}
}

func (m *ProcessManager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range m.items {
		if item.Status == "running" {
			item.Status = "stopping"
			item.cancel()
		}
	}
}

func (m *ProcessManager) Forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if item := m.items[id]; item != nil && !item.EndedAt.IsZero() && item.notify == nil {
		delete(m.items, id)
		delete(m.specs, id)
	}
}

func (m *ProcessManager) List() []managedProcess {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]managedProcess, 0, len(m.items))
	for _, item := range m.items {
		items = append(items, *item)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].StartedAt.Before(items[j].StartedAt)
	})
	return items
}

func (m *ProcessManager) Get(id string) (managedProcess, bool) {
	item, _, ok := m.snapshot(id)
	return item, ok
}

func (m *ProcessManager) snapshot(id string) (managedProcess, <-chan struct{}, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item := m.items[strings.TrimSpace(id)]
	if item == nil {
		return managedProcess{}, nil, false
	}
	var done <-chan struct{}
	if item.Status == "running" && m.specs[item.ID].AutoWake && item.notify != nil {
		done = item.done
	}
	return *item, done, true
}

func (m *ProcessManager) Stop(id string) (managedProcess, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item := m.items[strings.TrimSpace(id)]
	if item == nil {
		return managedProcess{}, false
	}
	if item.Status == "running" {
		item.Status = "stopped"
		item.cancel()
	}
	return *item, true
}

func (m *ProcessManager) trimLocked() {
	for len(m.items) >= m.maxItems {
		var oldestID string
		var oldest time.Time
		for id, item := range m.items {
			if item.EndedAt.IsZero() {
				continue
			}
			if oldestID == "" || item.StartedAt.Before(oldest) {
				oldestID = id
				oldest = item.StartedAt
			}
		}
		if oldestID == "" {
			return
		}
		delete(m.items, oldestID)
		delete(m.specs, oldestID)
	}
}

type processTool struct{}

func init() {
	Register(&processTool{})
}

func (p *processTool) Name() string { return "process" }

func (p *processTool) Description() string {
	return "List, inspect, and stop background processes started by SlimeBot tools."
}

func (p *processTool) Commands() []Command {
	return withToolReasons([]Command{
		{
			Name:        "inspect",
			Description: "Batch status and file stats, 1-32 targets.",
			Params: []CommandParam{
				{Name: "process_ids", Description: "Session process IDs.", Schema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
				{Name: "paths", Description: "Literal paths.", Schema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
			},
		},
		{Name: "list", Description: "List managed processes."},
		{
			Name:        "status",
			Description: "Status and final output.",
			Params:      []CommandParam{{Name: "process_id", Required: true, Description: "Managed process id.", Example: "proc-1"}},
		},
		{
			Name:        "stop",
			Description: "Cancel a process.",
			Params:      []CommandParam{{Name: "process_id", Required: true, Description: "Managed process id.", Example: "proc-1"}},
		},
	}, "stop")
}

func (p *processTool) Execute(ctx context.Context, command string, params map[string]any) (*ExecuteResult, error) {
	switch command {
	case "inspect":
		return inspectTargets(ctx, params)
	case "list":
		return p.list(ctx, params)
	case "status":
		return p.status(ctx, params)
	case "stop":
		return p.stop(ctx, params)
	default:
		return nil, fmt.Errorf("process tool does not support command: %s", command)
	}
}

func (p *processTool) list(ctx context.Context, _ map[string]any) (*ExecuteResult, error) {
	items := processManagerFromContext(ctx).List()
	if len(items) == 0 {
		return &ExecuteResult{Output: "No managed processes."}, nil
	}
	var out strings.Builder
	for _, item := range items {
		out.WriteString(formatManagedProcess(item, false) + "\n")
	}
	return &ExecuteResult{Output: strings.TrimSpace(out.String())}, nil
}

func (p *processTool) status(ctx context.Context, params map[string]any) (*ExecuteResult, error) {
	id := paramStringTrim(params, "process_id")
	if id == "" {
		return nil, fmt.Errorf("process_id is required")
	}
	item, done, ok := processManagerFromContext(ctx).snapshot(id)
	if !ok {
		return nil, fmt.Errorf("managed process not found: %s", id)
	}
	if done != nil {
		return &ExecuteResult{Output: id + " [running] Completion will be delivered automatically. Do independent work or end this turn. Repeated checks may wait for completion."}, nil
	}
	return &ExecuteResult{Output: formatManagedProcess(item, true)}, nil
}

func (p *processTool) stop(ctx context.Context, params map[string]any) (*ExecuteResult, error) {
	id := paramStringTrim(params, "process_id")
	if id == "" {
		return nil, fmt.Errorf("process_id is required")
	}
	item, ok := processManagerFromContext(ctx).Stop(id)
	if !ok {
		return nil, fmt.Errorf("managed process not found: %s", id)
	}
	return &ExecuteResult{Output: "Stop requested.\n" + formatManagedProcess(item, true)}, nil
}

func formatManagedProcess(item managedProcess, includeOutput bool) string {
	var out strings.Builder
	out.WriteString(fmt.Sprintf("%s [%s] %s", item.ID, item.Status, item.Command))
	if !item.StartedAt.IsZero() {
		out.WriteString(fmt.Sprintf("\nStarted: %s", item.StartedAt.Format(time.RFC3339)))
	}
	if !item.EndedAt.IsZero() {
		out.WriteString(fmt.Sprintf("\nEnded: %s", item.EndedAt.Format(time.RFC3339)))
	}
	if includeOutput && item.Status != "running" && item.Status != "stopping" {
		out.WriteString(fmt.Sprintf("\nExitCode: %d TimedOut: %t DurationMs: %d", item.Result.ExitCode, item.Result.TimedOut, item.Result.DurationMs))
		if item.Result.Stdout != "" {
			out.WriteString("\nStdout:\n" + item.Result.Stdout)
		}
		if item.Result.Stderr != "" {
			out.WriteString("\nStderr:\n" + item.Result.Stderr)
		}
		if item.Result.Error != "" {
			out.WriteString("\nError: " + item.Result.Error)
		}
		if item.Result.Truncated {
			out.WriteString("\nOutput truncated.")
		}
	}
	return out.String()
}

// StopAndWait drains owned commands before a worktree is captured or removed.
func (m *ProcessManager) StopAndWait(ctx context.Context) error {
	m.mu.Lock()
	var done []chan struct{}
	for _, p := range m.items {
		if p.EndedAt.IsZero() {
			if p.Status == "running" {
				p.Status = "stopping"
			}
			p.cancel()
			done = append(done, p.done)
		}
	}
	m.mu.Unlock()
	for _, ch := range done {
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// AutoWakeDone observes completion without taking ownership or cancelling
// the command when the observing turn is interrupted.
func (m *ProcessManager) AutoWakeDone(id string) <-chan struct{} {
	_, done, _ := m.snapshot(id)
	return done
}

// RunningSpecs reports the policies of commands still able to write.
func (m *ProcessManager) RunningSpecs() []ProcessSpec {
	m.mu.Lock()
	defer m.mu.Unlock()
	var specs []ProcessSpec
	for id, item := range m.items {
		if item.EndedAt.IsZero() {
			specs = append(specs, m.specs[id])
		}
	}
	return specs
}

// HasRunning keeps an eviction from detaching processes that still need draining.
func (m *ProcessManager) HasRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range m.items {
		if item.EndedAt.IsZero() {
			return true
		}
	}
	return false
}
