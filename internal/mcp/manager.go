package mcp

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
)

// ToolMeta maps function-call metadata to an MCP server's real tool name.
type ToolMeta struct {
	FuncName    string
	ServerAlias string
	ServerName  string
	ToolName    string
}

type LoadWarning struct {
	ConfigID   string `json:"configId"`
	ServerName string `json:"serverName"`
	Error      string `json:"error"`
}

type ServerStatus struct {
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	ToolCount int       `json:"toolCount"`
}

// Manager owns MCP client connections and exposes tool loading and execution.
type Manager struct {
	mu      sync.Mutex
	clients map[string]*managedClient
}

type managedClient struct {
	item   domain.MCPConfig
	cfg    *ServerConfig
	cfgErr error
	alias  string
	ctx    context.Context
	cancel context.CancelFunc
	gate   chan struct{}
	client Client       // protected by gate
	status ServerStatus // protected by Manager.mu
}

func newManagedClient(item domain.MCPConfig) *managedClient {
	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := ParseAndValidateConfig(item.Config)
	return &managedClient{
		item: item, cfg: cfg, cfgErr: err, alias: "mcp_" + sanitizeToken(item.ID),
		ctx: ctx, cancel: cancel, gate: make(chan struct{}, 1),
	}
}

func (e *managedClient) matches(item domain.MCPConfig) bool {
	return e.item.Config == item.Config && e.item.Name == item.Name && e.item.UpdatedAt.Equal(item.UpdatedAt)
}

func (e *managedClient) name() string {
	if name := strings.TrimSpace(e.item.Name); name != "" {
		return name
	}
	return e.alias
}

func (e *managedClient) disconnect() {
	if e.client != nil {
		_ = e.client.Close()
		e.client = nil
	}
}

func (e *managedClient) close() {
	e.cancel()
	e.gate <- struct{}{}
	defer func() { <-e.gate }()
	e.disconnect()
}

// NewManager constructs an MCP manager.
func NewManager() *Manager {
	return &Manager{clients: make(map[string]*managedClient)}
}

// CloseAll closes and clears every managed MCP client.
func (m *Manager) CloseAll() {
	if m == nil {
		return
	}
	m.Reconcile(nil)
}

// Invalidate discards the connection and status after a configuration mutation.
func (m *Manager) Invalidate(id string) {
	m.mu.Lock()
	entry := m.clients[id]
	delete(m.clients, id)
	m.mu.Unlock()
	if entry != nil {
		entry.close()
	}
}

// Status returns the latest completed check for the supplied configuration.
func (m *Manager) Status(item domain.MCPConfig) (ServerStatus, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.clients[item.ID]
	if !item.IsEnabled || entry == nil || !entry.matches(item) || entry.status.Status == "" {
		return ServerStatus{}, false
	}
	return entry.status, true
}

func (m *Manager) clientFor(item domain.MCPConfig) *managedClient {
	m.mu.Lock()
	entry := m.clients[item.ID]
	if entry != nil && entry.matches(item) {
		m.mu.Unlock()
		return entry
	}
	replacement := newManagedClient(item)
	m.clients[item.ID] = replacement
	m.mu.Unlock()
	if entry != nil {
		entry.close()
	}
	return replacement
}

// Reconcile retires clients and statuses that no longer match the config store.
func (m *Manager) Reconcile(configs []domain.MCPConfig) {
	m.mu.Lock()
	retired := m.detachStaleClientsLocked(configs)
	m.mu.Unlock()
	for _, entry := range retired {
		entry.cancel()
	}
	for _, entry := range retired {
		entry.close()
	}
}

func (m *Manager) detachStaleClientsLocked(configs []domain.MCPConfig) map[string]*managedClient {
	enabled := make(map[string]domain.MCPConfig, len(configs))
	for _, item := range configs {
		if item.IsEnabled {
			enabled[item.ID] = item
		}
	}
	retired := make(map[string]*managedClient)
	for id, entry := range m.clients {
		item, ok := enabled[id]
		if !ok || !entry.matches(item) {
			retired[id] = entry
			delete(m.clients, id)
		}
	}
	return retired
}

// LoadTools discovers each enabled server independently and returns tools in
// configuration order, along with warnings for the servers that failed.
func (m *Manager) LoadTools(ctx context.Context, configs []domain.MCPConfig) ([]ToolMeta, []map[string]any, []LoadWarning) {
	type listResult struct {
		metas   []ToolMeta
		tools   []Tool
		warning *LoadWarning
	}
	entries := make([]*managedClient, len(configs))
	m.mu.Lock()
	retired := m.detachStaleClientsLocked(configs)
	for i, item := range configs {
		if !item.IsEnabled {
			continue
		}
		entry := m.clients[item.ID]
		if entry == nil {
			entry = newManagedClient(item)
			m.clients[item.ID] = entry
		}
		entries[i] = entry
	}
	m.mu.Unlock()
	for _, entry := range retired {
		entry.cancel()
	}

	results := make([]listResult, len(configs))
	var wg sync.WaitGroup
	parallelStart := time.Now()
	for i, entry := range entries {
		if entry == nil {
			continue
		}
		previous := retired[entry.item.ID]
		delete(retired, entry.item.ID)
		wg.Go(func() {
			if previous != nil {
				previous.close()
			}
			metas, tools, err := m.listTools(ctx, entry)
			if err != nil {
				results[i].warning = &LoadWarning{ConfigID: entry.item.ID, ServerName: entry.name(), Error: err.Error()}
				return
			}
			results[i] = listResult{metas: metas, tools: tools}
		})
	}
	for _, entry := range retired {
		entry.close()
	}
	wg.Wait()
	logging.Span("mcp_list_tools_parallel", parallelStart)

	var metas []ToolMeta
	var defs []map[string]any
	var warnings []LoadWarning
	for _, result := range results {
		if result.warning != nil {
			warnings = append(warnings, *result.warning)
			continue
		}
		for i, tool := range result.tools {
			meta := result.metas[i]
			defs = append(defs, map[string]any{
				"name":        meta.FuncName,
				"description": fmt.Sprintf("[mcp:%s] %s", meta.ServerName, strings.TrimSpace(tool.Description)),
				"parameters":  tool.InputSchema,
			})
		}
		metas = append(metas, result.metas...)
	}
	return metas, defs, warnings
}

// ListToolsForConfig loads the display tools and model-facing tool names for one server.
func (m *Manager) ListToolsForConfig(ctx context.Context, item domain.MCPConfig) ([]ToolMeta, []Tool, error) {
	if !item.IsEnabled {
		return nil, nil, errors.New("MCP service is disabled")
	}
	return m.listTools(ctx, m.clientFor(item))
}

func (m *Manager) listTools(ctx context.Context, entry *managedClient) ([]ToolMeta, []Tool, error) {
	var tools []Tool
	err := m.withClient(ctx, entry, true, func(ctx context.Context, client Client) (int, error) {
		var err error
		tools, err = client.ListTools(ctx)
		if err != nil {
			return 0, fmt.Errorf("list tools: %w", err)
		}
		return len(tools), nil
	})
	if err != nil {
		return nil, nil, err
	}

	tools = append([]Tool(nil), tools...)
	metas := make([]ToolMeta, 0, len(tools))
	for i := range tools {
		if tools[i].InputSchema == nil {
			tools[i].InputSchema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		metas = append(metas, ToolMeta{
			FuncName:    BuildFuncName(entry.alias, tools[i].Name),
			ServerAlias: entry.alias,
			ServerName:  entry.name(),
			ToolName:    tools[i].Name,
		})
	}
	return metas, tools, nil
}

// withClient serializes calls only for this server. Retiring an entry cancels
// in-flight I/O and prevents it from publishing status for its replacement.
func (m *Manager) withClient(ctx context.Context, entry *managedClient, listing bool, use func(context.Context, Client) (int, error)) error {
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(entry.ctx, cancel)
	defer stop()
	if entry.cfgErr != nil {
		err := fmt.Errorf("initialize: %w", entry.cfgErr)
		m.recordStatus(ctx, entry, listing, 0, err)
		return err
	}
	if listing {
		var cancelList context.CancelFunc
		callCtx, cancelList = context.WithTimeout(callCtx, entry.cfg.requestTimeout())
		defer cancelList()
	}
	select {
	case entry.gate <- struct{}{}:
		defer func() { <-entry.gate }()
	case <-callCtx.Done():
		err := fmt.Errorf("wait for MCP connection: %w", callCtx.Err())
		m.recordStatus(ctx, entry, listing, 0, err)
		return err
	}
	if err := entry.ctx.Err(); err != nil {
		return err
	}
	if err := callCtx.Err(); err != nil {
		m.recordStatus(ctx, entry, listing, 0, err)
		return err
	}

	count, err := entry.call(callCtx, use)
	m.recordStatus(ctx, entry, listing, count, err)
	return err
}

func (m *Manager) recordStatus(ctx context.Context, entry *managedClient, listing bool, count int, err error) {
	if ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.clients[entry.item.ID] != entry {
		return
	}
	status := &entry.status
	status.CheckedAt = time.Now().UTC()
	status.Status, status.Error = "ok", ""
	if err != nil {
		status.Status, status.Error = "error", err.Error()
	}
	if listing {
		status.ToolCount = count
	}
}

func (e *managedClient) call(ctx context.Context, use func(context.Context, Client) (int, error)) (int, error) {
	if e.client == nil {
		if e.cfg.Transport == "stdio" {
			client, err := newStdioClient(ctx, e.cfg)
			if err != nil {
				return 0, fmt.Errorf("initialize: %w", err)
			}
			e.client = client
		} else {
			e.client = newHTTPClient(e.cfg)
		}
	}
	count, err := use(ctx, e.client)
	if err != nil {
		e.disconnect()
	}
	return count, err
}

// Execute resolves the MCP server by alias and runs the named tool.
func (m *Manager) Execute(ctx context.Context, configs []domain.MCPConfig, serverAlias, toolName string, arguments map[string]any) (*CallResult, error) {
	for _, item := range configs {
		if !item.IsEnabled || "mcp_"+sanitizeToken(item.ID) != serverAlias {
			continue
		}
		var result *CallResult
		err := m.withClient(ctx, m.clientFor(item), false, func(ctx context.Context, client Client) (int, error) {
			var err error
			result, err = client.CallTool(ctx, toolName, arguments)
			return 0, err
		})
		return result, err
	}
	return nil, fmt.Errorf("MCP service not found or disabled: %s", serverAlias)
}

// sanitizeToken normalizes identifiers for safe use in function names and aliases.
func sanitizeToken(input string) string {
	if strings.TrimSpace(input) == "" {
		return "x"
	}
	var b strings.Builder
	for _, r := range input {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + 32)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '_' || r == '-':
			b.WriteRune('_')
		default:
			b.WriteRune('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "x"
	}
	return out
}

// BuildFuncName builds a server__tool name; truncates long parts and appends a SHA1 suffix for length/conflict control.
func BuildFuncName(serverAlias, toolName string) string {
	serverToken := sanitizeToken(serverAlias)
	toolToken := sanitizeToken(toolName)
	full := serverToken + "__" + toolToken
	if len(full) <= constants.MCPFuncNameMaxLen {
		return full
	}

	// Keep readable prefixes plus a stable hash within length limits.
	sum := sha1.Sum([]byte(serverToken + "::" + toolToken))
	hash := hex.EncodeToString(sum[:])
	if len(hash) > constants.MCPFuncHashLen {
		hash = hash[:constants.MCPFuncHashLen]
	}

	// Reserve room for "__" and "_<hash>".
	available := constants.MCPFuncNameMaxLen - len("__") - 1 - len(hash)
	if available < 2 {
		available = 2
	}
	serverLen := available / 2
	toolLen := available - serverLen

	shortServer := truncateToken(serverToken, serverLen)
	shortTool := truncateToken(toolToken, toolLen)
	name := shortServer + "__" + shortTool + "_" + hash
	if len(name) <= constants.MCPFuncNameMaxLen {
		return name
	}
	return name[:constants.MCPFuncNameMaxLen]
}

func truncateToken(input string, max int) string {
	if max <= 0 {
		return "x"
	}
	if input == "" {
		return "x"
	}
	if len(input) <= max {
		return input
	}
	return input[:max]
}
