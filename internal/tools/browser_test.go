package tools

import (
	"context"
	"strings"
	"testing"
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
