package chat

import (
	"context"
	"strings"
	"testing"

	"slimebot/internal/constants"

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
	if p.calls == 2 || p.calls == 4 {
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
	enabled   bool
}

func (s *recordingBrowserService) Available() bool { return s.enabled }

func (s *recordingBrowserService) BrowserAction(_ context.Context, sessionID, command string, _ map[string]any) (*tools.ExecuteResult, error) {
	s.sessionID, s.command = sessionID, command
	return &tools.ExecuteResult{Output: "browser ready"}, nil
}

func TestExistingSessionReceivesAndExecutesNewBrowserTool(t *testing.T) {
	repo := newTestRepo(t)
	provider := &browserUpgradeProvider{}
	service := NewChatServiceWithDeps(ChatServiceDeps{Store: repo, ContextStore: repo, ProviderFactory: llmsvc.NewFactory(provider)})
	browser := &recordingBrowserService{}
	service.SetBrowserService(browser)
	first := turnTestRequest(t, repo)
	first.Surface = constants.ClientSurfaceWeb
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
	browser.enabled = true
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

	for _, surface := range []string{constants.ClientSurfaceCLI, constants.ClientSurfaceMessaging, constants.ClientSurfaceScheduled} {
		browser.command = ""
		next := second
		next.RequestID = surface + "-turn"
		next.Surface = surface
		firstCall := len(provider.defs)
		if _, err := service.RunTurn(context.Background(), next, AgentCallbacks{}); err != nil {
			t.Fatal(err)
		}
		if containsToolName(provider.defs[firstCall], "browser__status") || browser.command != "" {
			t.Fatalf("%s turn exposed or dispatched a previously pinned browser tool", surface)
		}
	}

	browser.enabled = false
	detached := second
	detached.RequestID = "browser-detached-turn"
	firstCall := len(provider.defs)
	if _, err := service.RunTurn(context.Background(), detached, AgentCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if containsToolName(provider.defs[firstCall], "browser__status") || browser.command != "" {
		t.Fatal("Desktop turn exposed or dispatched the browser after detach")
	}
}

func TestBrowserApprovalClassification(t *testing.T) {
	for _, mode := range []string{constants.ApprovalModeStandard, constants.ApprovalModeAutoReview} {
		for _, command := range strings.Fields("status snapshot wait_for open navigate click type press scroll evaluate close") {
			inv, err := resolveToolInvocation(llmsvc.ToolCallInfo{Name: "browser__" + command}, nil, mode)
			if err != nil {
				t.Fatal(err)
			}
			classified := applyAutoReviewClassification(inv, mode, nil, "")
			readOnly := command == "status" || command == "snapshot" || command == "wait_for"
			if classified.requiresApproval == readOnly || (classified.flaggedReason == "") != readOnly {
				t.Errorf("%s %s: %+v", mode, command, classified)
			}
		}
	}
}
