package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

type fakeMCPClient struct {
	tools []Tool
	err   error
}

func (f *fakeMCPClient) ListTools(context.Context) ([]Tool, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.tools, nil
}

func (f *fakeMCPClient) CallTool(context.Context, string, map[string]any) (*CallResult, error) {
	return &CallResult{}, nil
}

func (f *fakeMCPClient) Close() error {
	return nil
}

func addFakeClient(manager *Manager, name string, tool Tool) {
	item := domain.MCPConfig{ID: "config-1", Name: name, Config: `{"command":"fake"}`, IsEnabled: true}
	client := newManagedClient(item)
	client.client = &fakeMCPClient{tools: []Tool{tool}}
	manager.clients[item.ID] = client
}

func TestBuildMCPFuncName_LengthBounded(t *testing.T) {
	serverAlias := "mcp_" + strings.Repeat("a", 60)
	toolName := strings.Repeat("very_long_tool_name_", 5)

	name := BuildFuncName(serverAlias, toolName)
	if len(name) > constants.MCPFuncNameMaxLen {
		t.Fatalf("expected len <= %d, got %d: %s", constants.MCPFuncNameMaxLen, len(name), name)
	}
	if !strings.Contains(name, "__") {
		t.Fatalf("expected tool function name to contain separator '__': %s", name)
	}
}

func TestBuildMCPFuncName_StableAndDifferent(t *testing.T) {
	serverAlias := "mcp_server_123"

	nameA1 := BuildFuncName(serverAlias, "tool_alpha")
	nameA2 := BuildFuncName(serverAlias, "tool_alpha")
	if nameA1 != nameA2 {
		t.Fatalf("expected stable func name, got %s vs %s", nameA1, nameA2)
	}

	nameB := BuildFuncName(serverAlias, "tool_beta")
	if nameA1 == nameB {
		t.Fatalf("expected different tools to have different func names, both got %s", nameA1)
	}
}

func TestLoadToolsMetadataIncludesInternalAndDisplayNames(t *testing.T) {
	manager := NewManager()
	addFakeClient(manager, "github", Tool{Name: "search_repositories", Description: "Search repositories", InputSchema: map[string]any{"type": "object"}})

	metas, defs, warnings := manager.LoadTools(context.Background(), []domain.MCPConfig{{
		ID:        "config-1",
		Name:      "github",
		Config:    `{"command":"fake"}`,
		IsEnabled: true,
	}})
	if len(warnings) > 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if len(metas) != 1 || len(defs) != 1 {
		t.Fatalf("expected one meta and one def, got metas=%d defs=%d", len(metas), len(defs))
	}

	meta := metas[0]
	if meta.FuncName == "" || meta.FuncName != BuildFuncName("mcp_config_1", "search_repositories") {
		t.Fatalf("unexpected FuncName: %#v", meta)
	}
	if meta.ServerAlias != "mcp_config_1" {
		t.Fatalf("ServerAlias = %q, want mcp_config_1", meta.ServerAlias)
	}
	if meta.ServerName != "github" {
		t.Fatalf("ServerName = %q, want github", meta.ServerName)
	}
	if meta.ToolName != "search_repositories" {
		t.Fatalf("ToolName = %q, want search_repositories", meta.ToolName)
	}
}

func TestListToolsForConfigReturnsFunctionNames(t *testing.T) {
	manager := NewManager()
	addFakeClient(manager, "github", Tool{Name: "search_repositories", Description: "Search repositories", InputSchema: map[string]any{"type": "object"}})

	metas, tools, err := manager.ListToolsForConfig(context.Background(), domain.MCPConfig{
		ID:        "config-1",
		Name:      "github",
		Config:    `{"command":"fake"}`,
		IsEnabled: true,
	})
	if err != nil {
		t.Fatalf("ListToolsForConfig failed: %v", err)
	}
	if len(metas) != 1 || len(tools) != 1 {
		t.Fatalf("expected one meta and one tool, got metas=%d tools=%d", len(metas), len(tools))
	}
	if metas[0].FuncName != BuildFuncName("mcp_config_1", "search_repositories") {
		t.Fatalf("unexpected func name: %#v", metas[0])
	}
	if tools[0].InputSchema == nil || tools[0].InputSchema["type"] != "object" {
		t.Fatalf("expected schema to be preserved: %#v", tools[0].InputSchema)
	}
}

func TestListToolsForConfigDefaultsEmptySchema(t *testing.T) {
	manager := NewManager()
	addFakeClient(manager, "local", Tool{Name: "ping"})

	_, tools, err := manager.ListToolsForConfig(context.Background(), domain.MCPConfig{
		ID:        "config-1",
		Name:      "local",
		Config:    `{"command":"fake"}`,
		IsEnabled: true,
	})
	if err != nil {
		t.Fatalf("ListToolsForConfig failed: %v", err)
	}
	if tools[0].InputSchema == nil || tools[0].InputSchema["type"] != "object" {
		t.Fatalf("expected default object schema, got %#v", tools[0].InputSchema)
	}
}

func TestLoadToolsKeepsHealthyServersOnListAndInitFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	manager := NewManager()
	t.Cleanup(manager.CloseAll)
	healthyChecked := make(chan struct{})
	healthyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(healthyChecked)
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","result":{"tools":[{"name":"ping"}]}}`)
	}))
	defer healthyServer.Close()
	healthy := domain.MCPConfig{ID: "healthy", Name: "Healthy", Config: fmt.Sprintf(`{"url":%q}`, healthyServer.URL), IsEnabled: true}

	failedList := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-healthyChecked:
			http.Error(w, "discovery offline", http.StatusServiceUnavailable)
		case <-r.Context().Done():
		}
	}))
	defer failedList.Close()
	unavailable := domain.MCPConfig{
		ID: "bad-http", Name: "Unavailable HTTP", Config: fmt.Sprintf(`{"url":%q,"timeout":3}`, failedList.URL), IsEnabled: true,
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(ServerConfig{
		Command: executable, Args: []string{"-test.run=^TestHangingMCPStdioHelper$"}, Timeout: 1,
		Env: map[string]string{"SLIMEBOT_MCP_TEST_HANG": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	hanging := domain.MCPConfig{ID: "bad-stdio", Name: "Hanging stdio", Config: string(config), IsEnabled: true}
	metas, defs, warnings := manager.LoadTools(ctx, []domain.MCPConfig{unavailable, hanging, healthy})
	if len(metas) != 1 || metas[0].ToolName != "ping" || len(defs) != 1 {
		t.Fatalf("unexpected tools: metas=%v defs=%v", metas, defs)
	}
	if len(warnings) != 2 ||
		warnings[0].ConfigID != unavailable.ID || !strings.Contains(warnings[0].Error, "discovery offline") ||
		warnings[1].ConfigID != hanging.ID || warnings[1].ServerName != hanging.Name ||
		!strings.Contains(warnings[1].Error, "initialize") || !strings.Contains(warnings[1].Error, "deadline exceeded") || ctx.Err() != nil {
		t.Fatalf("unexpected warnings: %v (test context: %v)", warnings, ctx.Err())
	}
	for _, item := range []domain.MCPConfig{hanging, unavailable} {
		status, ok := manager.Status(item)
		if !ok || status.Status != "error" || status.Error == "" || status.CheckedAt.IsZero() || status.ToolCount != 0 {
			t.Fatalf("unexpected status for %s: %+v", item.Name, status)
		}
	}
	status, ok := manager.Status(healthy)
	if !ok || status.Status != "ok" || status.ToolCount != 1 {
		t.Fatalf("unexpected healthy status: %+v", status)
	}
}

func TestHangingMCPStdioHelper(t *testing.T) {
	if os.Getenv("SLIMEBOT_MCP_TEST_HANG") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		// Keep the subprocess alive without responding to initialize.
	}
	os.Exit(0)
}

func TestMCPStatusTracksListsAndCallsAndClearsOnConfigChange(t *testing.T) {
	var offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			http.Error(w, "temporarily offline", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","result":{"tools":[{"name":"ping"}],"content":[{"text":"pong"}]}}`)
	}))
	defer server.Close()
	manager := NewManager()
	t.Cleanup(manager.CloseAll)
	item := domain.MCPConfig{ID: "http", Name: "HTTP", Config: fmt.Sprintf(`{"url":%q}`, server.URL), IsEnabled: true}
	configs := []domain.MCPConfig{item}

	_, _, err := manager.ListToolsForConfig(t.Context(), item)
	if err != nil {
		t.Fatal(err)
	}
	listed, ok := manager.Status(item)
	if !ok || listed.Status != "ok" || listed.ToolCount != 1 || listed.CheckedAt.IsZero() {
		t.Fatalf("unexpected listing status: %+v", listed)
	}

	offline.Store(true)
	_, err = manager.Execute(t.Context(), configs, "mcp_http", "ping", nil)
	failed, ok := manager.Status(item)
	if err == nil || !ok || failed.Status != "error" || !strings.Contains(failed.Error, "offline") ||
		failed.ToolCount != 1 || failed.CheckedAt.Before(listed.CheckedAt) {
		t.Fatalf("unexpected execution status: %+v, %v", failed, err)
	}

	offline.Store(false)
	result, err := manager.Execute(t.Context(), configs, "mcp_http", "ping", nil)
	recovered, ok := manager.Status(item)
	if err != nil || result.Output != "pong" || !ok || recovered.Status != "ok" || recovered.Error != "" || recovered.ToolCount != 1 {
		t.Fatalf("unexpected recovery: %+v, %+v, %v", result, recovered, err)
	}

	updated := item
	updated.Name = "Renamed"
	if _, ok := manager.Status(updated); ok {
		t.Fatal("stale status returned for updated config")
	}
	disabled := item
	disabled.IsEnabled = false
	manager.LoadTools(t.Context(), []domain.MCPConfig{disabled})
	if _, ok := manager.Status(item); ok {
		t.Fatal("cached status survived disabling the config")
	}
}

func TestInvalidateCancelsInFlightProbeAndClearsStatus(t *testing.T) {
	started := make(chan struct{})
	released := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
		case <-released:
		}
	}))
	defer server.Close()
	defer close(released)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	manager := NewManager()
	t.Cleanup(manager.CloseAll)
	item := domain.MCPConfig{ID: "http", Config: fmt.Sprintf(`{"url":%q}`, server.URL), IsEnabled: true}
	probeDone := make(chan error, 1)
	go func() {
		_, _, err := manager.ListToolsForConfig(ctx, item)
		probeDone <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("probe did not start")
	}
	manager.Invalidate(item.ID)
	if err := <-probeDone; err == nil || ctx.Err() != nil {
		t.Fatalf("probe did not stop on invalidation: %v", err)
	}
	if _, ok := manager.Status(item); ok {
		t.Fatal("invalidated probe published a status")
	}
}
