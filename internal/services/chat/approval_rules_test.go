package chat

import (
	"testing"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

func TestApprovalAllowRulesMatchSafeExecPrefixesAndRejectChaining(t *testing.T) {
	rules := []domain.ApprovalAllowRule{
		{ID: "1", Tool: constants.ExecToolName, Pattern: "git status", Enabled: true},
		{ID: "2", Tool: constants.ExecToolName, Pattern: "go test", Workspace: "/repo/app", Enabled: true},
		{ID: "3", Tool: constants.ExecToolName, Pattern: "npm test", Enabled: false},
	}
	base := resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		modelFuncName:    constants.ExecToolName,
		requiresApproval: true,
		approvalPolicy:   toolApprovalPolicyManual,
	}

	got := applyApprovalAllowRules(base, rules, map[string]any{"command": "git status -sb"}, "/any")
	if got.requiresApproval {
		t.Fatal("expected safe git status prefix to auto-approve")
	}

	// Shell chaining must NEVER be bypassed by a prefix rule.
	for _, dangerous := range []string{
		"git status && rm -rf /",
		"git status; cat /etc/passwd",
		"git status | sh",
		"git status $(whoami)",
		"git status > /tmp/out",
	} {
		res := applyApprovalAllowRules(base, rules, map[string]any{"command": dangerous}, "/any")
		if !res.requiresApproval {
			t.Fatalf("dangerous command %q must not auto-approve", dangerous)
		}
	}

	// Workspace-scoped rule only matches within workspace.
	if res := applyApprovalAllowRules(base, rules, map[string]any{"command": "go test ./..."}, "/other"); !res.requiresApproval {
		t.Fatal("workspace-scoped rule matched outside workspace")
	}
	if res := applyApprovalAllowRules(base, rules, map[string]any{"command": "go test ./..."}, "/repo/app/sub"); res.requiresApproval {
		t.Fatal("workspace-scoped rule did not match inside workspace")
	}

	// Disabled rule must not match.
	if res := applyApprovalAllowRules(base, rules, map[string]any{"command": "npm test"}, "/repo/app"); !res.requiresApproval {
		t.Fatal("disabled rule unexpectedly matched")
	}
}

func TestApprovalAllowRulesNeverBypassHighRiskOrInteractiveTools(t *testing.T) {
	rules := []domain.ApprovalAllowRule{
		{ID: "all", Tool: "*", Enabled: true},
	}

	flagged := resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		requiresApproval: true,
		flaggedReason:    "destructive command",
	}
	if res := applyApprovalAllowRules(flagged, rules, map[string]any{"command": "rm -rf build"}, "/repo"); !res.requiresApproval {
		t.Fatal("flagged high-risk command bypassed approval")
	}

	ask := resolvedToolInvocation{
		toolName:         constants.AskQuestionsTool,
		requiresApproval: true,
	}
	if res := applyApprovalAllowRules(ask, rules, nil, "/repo"); !res.requiresApproval {
		t.Fatal("ask_questions bypassed approval")
	}

	secret := resolvedToolInvocation{
		toolName:         constants.RequestSecretTool,
		requiresApproval: true,
	}
	if res := applyApprovalAllowRules(secret, rules, nil, "/repo"); !res.requiresApproval {
		t.Fatal("request_secret bypassed approval")
	}
}

func TestApprovalAllowRulesMatchMCPAndFilePathPrefixes(t *testing.T) {
	rules := []domain.ApprovalAllowRule{
		{ID: "mcp", Tool: "mcp:github:*", Enabled: true},
		{ID: "file", Tool: "file_edit", Pattern: "docs", Enabled: true},
	}
	mcpCall := resolvedToolInvocation{
		toolName:         "mcp:github:list_issues",
		modelFuncName:    "mcp:github:list_issues",
		isMCP:            true,
		requiresApproval: true,
		approvalPolicy:   toolApprovalPolicyManual,
	}
	if res := applyApprovalAllowRules(mcpCall, rules, nil, "/repo"); res.requiresApproval {
		t.Fatal("expected wildcard MCP rule to match")
	}

	fileCall := resolvedToolInvocation{
		toolName:         "file_edit",
		modelFuncName:    "file_edit",
		requiresApproval: true,
		approvalPolicy:   toolApprovalPolicyManual,
	}
	if res := applyApprovalAllowRules(fileCall, rules, map[string]any{"path": "docs/guide.md"}, "/repo"); res.requiresApproval {
		t.Fatal("expected file path prefix rule to match")
	}
	if res := applyApprovalAllowRules(fileCall, rules, map[string]any{"path": "src/main.go"}, "/repo"); !res.requiresApproval {
		t.Fatal("unexpected file path match outside prefix")
	}
}
