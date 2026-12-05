package chat

import (
	"context"
	"strings"
	"testing"

	llmsvc "slimebot/internal/services/llm"
	"slimebot/internal/tools"
)

type browserUpgradeProvider struct {
	calls int
	defs  [][]llmsvc.ToolDef
}

func (p *browserUpgradeProvider) StreamChatWithTools(_ context.Context, _ llmsvc.ModelRuntimeConfig, _ []llmsvc.ChatMessage, defs []llmsvc.ToolDef, callbacks llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	p.calls++
	p.defs = append(p.defs, append([]llmsvc.ToolDef(nil), defs...))
	if p.calls == 2 {
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultToolCalls, ToolCalls: []llmsvc.ToolCallInfo{{ID: "browser-new-tool", Name: "browser__status", Arguments: "{}"}}}, nil
	}
	if callbacks.OnChunk != nil {
		if err := callbacks.OnChunk("done"); err != nil {
			return nil, err
		}
	}
	return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, nil
}

type recordingBrowserService struct {
	sessionID string
	command   string
}

func (s *recordingBrowserService) BrowserAction(_ context.Context, sessionID, command string, _ map[string]any) (*tools.ExecuteResult, error) {
	s.sessionID, s.command = sessionID, command
	return &tools.ExecuteResult{Output: "browser ready"}, nil
}

func TestExistingSessionReceivesAndExecutesNewBrowserTool(t *testing.T) {
	repo := newTestRepo(t)
	provider := &browserUpgradeProvider{}
	service := NewChatServiceWithDeps(ChatServiceDeps{Store: repo, ContextStore: repo, ProviderFactory: llmsvc.NewFactory(provider)})
	first := turnTestRequest(t, repo)
	if _, err := service.RunTurn(context.Background(), first, AgentCallbacks{}); err != nil {
		t.Fatal(err)
	}
	head, err := repo.GetContextHead(context.Background(), first.SessionID)
	if err != nil || strings.Contains(head.PinnedToolsJSON, "browser__status") {
		t.Fatalf("legacy snapshot was not persisted: %v, %s", err, head.PinnedToolsJSON)
	}

	if containsToolName(provider.defs[0], "browser__status") {
		t.Fatal("browser tool was exposed without a desktop browser service")
	}
	browser := &recordingBrowserService{}
	service.SetBrowserService(browser)
	second := first
	second.RequestID = "browser-upgrade-turn"
	second.Content = "read the built-in browser"
	if _, err := service.RunTurn(context.Background(), second, AgentCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if len(provider.defs) != 3 || !containsToolName(provider.defs[1], "browser__status") {
		t.Fatal("new browser tool was not added to the existing session's model request")
	}
	if browser.sessionID != first.SessionID || browser.command != "status" {
		t.Fatalf("browser executed in the wrong session: %q %q", browser.sessionID, browser.command)
	}
}
