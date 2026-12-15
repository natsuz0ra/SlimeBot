package tools

import (
	"context"
	"strings"
	"testing"

	"slimebot/internal/sandbox"
)

type browserTestService func(context.Context, string, string, map[string]any) (*ExecuteResult, error)

func (f browserTestService) BrowserAction(ctx context.Context, id, command string, params map[string]any) (*ExecuteResult, error) {
	return f(ctx, id, command, params)
}

func TestBrowserUsesOnlyTheTurnSession(t *testing.T) {
	tool, ok := Get("browser")
	if !ok {
		t.Fatal("browser tool is unavailable from the registry")
	}
	unavailable, err := tool.Execute(t.Context(), "status", nil)
	if err != nil || unavailable == nil || !strings.Contains(unavailable.Error, "unavailable") {
		t.Fatalf("headless result: %+v, %v", unavailable, err)
	}
	ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{
		SessionID: "owned-session",
		Browser: browserTestService(func(_ context.Context, id, command string, args map[string]any) (*ExecuteResult, error) {
			if id != "owned-session" || command != "snapshot" || args["screenshot"] != true || args["sessionId"] != nil {
				t.Fatalf("unexpected target: %s %s %v", id, command, args)
			}
			return &ExecuteResult{Output: "page", ImageURL: "data:image/jpeg;base64,YQ=="}, nil
		}),
	})
	if result, err := tool.Execute(ctx, "snapshot", map[string]any{"sessionId": "another-session"}); err == nil && (result == nil || result.Error == "") {
		t.Fatal("model was able to set a session parameter")
	}
	result, err := tool.Execute(ctx, "snapshot", map[string]any{"screenshot": true})
	if err != nil || result.ImageURL == "" {
		t.Fatalf("snapshot: %+v, %v", result, err)
	}
}

func TestBrowserRevealExistingPage(t *testing.T) {
	ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{
		SessionID: "current",
		Browser: browserTestService(func(_ context.Context, id, command string, args map[string]any) (*ExecuteResult, error) {
			if id != "current" || command != "open" || args["show"] != true || args["size"] != "wide" || len(args) != 2 {
				t.Fatalf("unexpected reveal: %s %s %v", id, command, args)
			}
			return &ExecuteResult{Output: "shown"}, nil
		}),
	})
	result, err := (browserTool{}).Execute(ctx, "open", map[string]any{"show": true, "size": "wide"})
	if err != nil || result == nil || result.Output != "shown" {
		t.Fatalf("reveal: %+v, %v", result, err)
	}
}

func TestBrowserToolSchemas(t *testing.T) {
	defs := make(map[string]bool)
	for _, def := range BuildRegistryToolDefs() {
		if strings.HasPrefix(def.Name, "browser__") {
			defs[def.Name] = true
			if strings.Contains(def.Description, "sessionId") {
				t.Fatal("model schema exposes a session parameter")
			}
		}
	}
	for _, command := range strings.Fields("open status navigate snapshot click type press scroll evaluate wait_for close") {
		if !defs["browser__"+command] {
			t.Errorf("missing %s", command)
		}
	}
}

func TestBrowserEnforcesSandboxNetwork(t *testing.T) {
	tool := browserTool{}
	for _, tc := range []struct {
		command, url string
		enabled bool
		wantError string
	}{
		{command: "status", wantError: "network is disabled"},
		{command: "evaluate", wantError: "network is disabled"},
		{command: "open", url: "other.example", enabled: true, wantError: "not allowlisted"},
		{command: "navigate", url: "https://other.example/next", enabled: true, wantError: "not allowlisted"},
		{command: "open", url: "allowed.example:8080/path", enabled: true},
		{command: "navigate", url: "HTTPS://allowed.example/next", enabled: true},
		{command: "status", enabled: true},
	} {
		t.Run(tc.command+"/"+tc.url+"/"+tc.wantError, func(t *testing.T) {
			policy, err := sandbox.NewPolicy(sandbox.Config{CWD: t.TempDir(), Network: sandbox.NetworkPolicy{
				Enabled: tc.enabled, AllowedDomains: []string{"allowed.example"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			called := false
			ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{
				SessionID: "test-session", SandboxPolicy: policy,
				Browser: browserTestService(func(_ context.Context, _, _ string, _ map[string]any) (*ExecuteResult, error) {
					called = true
					return &ExecuteResult{Output: "ok"}, nil
				}),
			})
			params := map[string]any{}
			if tc.url != "" {
				params["url"] = tc.url
			}
			result, err := tool.Execute(ctx, tc.command, params)
			if err != nil || called != (tc.wantError == "") || !strings.Contains(result.Error, tc.wantError) {
				t.Fatalf("dispatched=%v result=%+v err=%v", called, result, err)
			}
		})
	}
}
