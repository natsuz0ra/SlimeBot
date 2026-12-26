package chat

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"slimebot/internal/constants"
	"slimebot/internal/mcp"
	"slimebot/internal/sandbox"
	contextsvc "slimebot/internal/services/context"
	llmsvc "slimebot/internal/services/llm"
	"slimebot/internal/tools"
)

func TestResolveToolInvocation_ActivateSkill(t *testing.T) {
	tc := llmsvc.ToolCallInfo{
		ID:        "call_1",
		Name:      "activate_skill",
		Arguments: `{"name":"demo-skill"}`,
	}

	invocation, err := resolveToolInvocation(tc, map[string]mcp.ToolMeta{}, constants.ApprovalModeStandard)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if invocation.toolName != "activate_skill" {
		t.Fatalf("unexpected toolName: %s", invocation.toolName)
	}
	if invocation.command != "activate" {
		t.Fatalf("unexpected command: %s", invocation.command)
	}
	if invocation.requiresApproval {
		t.Fatal("activate_skill should not require approval")
	}
}

func TestResolveToolInvocation_RunSubagent(t *testing.T) {
	tc := llmsvc.ToolCallInfo{
		ID:        "call_sa",
		Name:      constants.RunSubagentTool,
		Arguments: `{"task":"Summarize X"}`,
	}
	invocation, err := resolveToolInvocation(tc, map[string]mcp.ToolMeta{}, constants.ApprovalModeStandard)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if invocation.toolName != constants.RunSubagentTool {
		t.Fatalf("unexpected toolName: %s", invocation.toolName)
	}
	if invocation.command != "run" {
		t.Fatalf("unexpected command: %s", invocation.command)
	}
	if invocation.requiresApproval {
		t.Fatal("run_subagent should not require approval")
	}
}

func TestResolveToolInvocation_TodoUpdateAlias(t *testing.T) {
	tc := llmsvc.ToolCallInfo{
		ID:        "call_todo",
		Name:      todoUpdateFuncName,
		Arguments: `{"items":[{"id":"1","content":"Inspect","status":"in_progress"}]}`,
	}
	invocation, err := resolveToolInvocation(tc, map[string]mcp.ToolMeta{}, constants.ApprovalModeStandard)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if invocation.toolName != "todo" {
		t.Fatalf("unexpected toolName: %s", invocation.toolName)
	}
	if invocation.command != "update" {
		t.Fatalf("unexpected command: %s", invocation.command)
	}
}

func TestResolveToolInvocation_BareSingleCommandTool(t *testing.T) {
	invocation, err := resolveToolInvocation(llmsvc.ToolCallInfo{Name: "file_read"}, nil, constants.ApprovalModeStandard)
	if err != nil {
		t.Fatal(err)
	}
	if invocation.toolName != "file_read" || invocation.command != "read" || invocation.modelFuncName != "file_read__read" {
		t.Fatalf("unexpected file_read invocation: %+v", invocation)
	}
}

func TestResolveToolInvocation_SuggestsSupportedFunctions(t *testing.T) {
	for name, want := range map[string]string{
		"file_read__file_path": `unknown tool "file_read__file_path": use file_read__read`,
		"todo__items":          `unknown tool "todo__items": supported functions: todo__list, todo_update`,
		"activate_skill__name": `unknown tool "activate_skill__name": use activate_skill`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := resolveToolInvocation(llmsvc.ToolCallInfo{Name: name}, nil, constants.ApprovalModeStandard)
			if err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}
}

func TestResolveToolInvocation_MCPUsesDisplayNamesAndKeepsExecutionMetadata(t *testing.T) {
	tc := llmsvc.ToolCallInfo{
		ID:        "call_mcp",
		Name:      "mcp_config_1__search_repositories",
		Arguments: `{"query":"slimebot"}`,
	}

	invocation, err := resolveToolInvocation(tc, map[string]mcp.ToolMeta{
		"mcp_config_1__search_repositories": {
			FuncName:    "mcp_config_1__search_repositories",
			ServerAlias: "mcp_config_1",
			ServerName:  "github",
			ToolName:    "search_repositories",
		},
	}, constants.ApprovalModeStandard)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if invocation.toolName != "github" {
		t.Fatalf("visible toolName = %q, want github", invocation.toolName)
	}
	if invocation.command != "search_repositories" {
		t.Fatalf("visible command = %q, want search_repositories", invocation.command)
	}
	if invocation.serverAlias != "mcp_config_1" {
		t.Fatalf("serverAlias = %q, want mcp_config_1", invocation.serverAlias)
	}
	if invocation.modelFuncName != "mcp_config_1__search_repositories" {
		t.Fatalf("modelFuncName = %q, want mcp_config_1__search_repositories", invocation.modelFuncName)
	}
	if !invocation.isMCP {
		t.Fatal("expected MCP invocation")
	}
}

func TestBuildToolDefs_SortedByName(t *testing.T) {
	defs := BuildToolDefs()
	for i := 1; i < len(defs); i++ {
		if defs[i-1].Name > defs[i].Name {
			t.Fatalf("tool defs are not sorted: %q > %q", defs[i-1].Name, defs[i].Name)
		}
	}
}

func TestBuildToolDefs_ExecRunSchema(t *testing.T) {
	defs := BuildToolDefs()
	var execDef *llmsvc.ToolDef
	for i := range defs {
		if defs[i].Name == "exec__run" {
			execDef = &defs[i]
			break
		}
	}
	if execDef == nil {
		t.Fatal("expected exec__run tool definition")
	}

	params, ok := execDef.Parameters["properties"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected exec__run properties type: %#v", execDef.Parameters["properties"])
	}

	expected := []string{"command", "timeout_ms", "shell", "working_directory", "description", "reason", "sandbox_permissions"}
	for _, key := range expected {
		if _, found := params[key]; !found {
			t.Fatalf("expected exec__run param %q in tool schema", key)
		}
	}

	required, ok := execDef.Parameters["required"].([]string)
	if !ok {
		t.Fatalf("unexpected required type: %#v", execDef.Parameters["required"])
	}
	if len(required) != 1 || required[0] != "command" {
		t.Fatalf("expected required=[command], got %#v", required)
	}

	sandboxParam, ok := params["sandbox_permissions"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected sandbox_permissions schema: %#v", params["sandbox_permissions"])
	}
	enumValues, ok := sandboxParam["enum"].([]string)
	if !ok || !containsString(enumValues, "default") || !containsString(enumValues, "required_approval") {
		t.Fatalf("sandbox_permissions should expose controlled enum, got %#v", sandboxParam["enum"])
	}
}

func TestBuildToolDefs_FileToolSchemas(t *testing.T) {
	defs := BuildToolDefs()
	if containsToolName(defs, "todo__update") {
		t.Fatalf("todo__update should not be exposed by BuildToolDefs: %#v", toolNames(defs))
	}
	expected := map[string][]string{
		"file_read__read":      {},
		"file_edit__edit":      {},
		"file_write__write":    {},
		"glob__find":           {"pattern"},
		"grep__search":         {"pattern"},
		"process__list":        {},
		"process__status":      {},
		"process__stop":        {},
		"skills__list":         {},
		"skills__view":         {},
		"todo__list":           {},
		"todo_update":          {},
		"web_extract__extract": {},
	}
	for name, requiredParams := range expected {
		def := findToolDef(defs, name)
		if def == nil {
			t.Fatalf("expected %s tool definition", name)
		}
		properties, ok := def.Parameters["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s parameters.properties has unexpected type: %#v", name, def.Parameters["properties"])
		}
		required, _ := def.Parameters["required"].([]string)
		if len(requiredParams) > 0 && len(required) == 0 {
			t.Fatalf("%s should include required params", name)
		}
		for _, param := range requiredParams {
			if _, ok := properties[param]; !ok {
				t.Fatalf("%s missing property %q", name, param)
			}
			if !containsString(required, param) {
				t.Fatalf("%s missing required param %q in %#v", name, param, required)
			}
		}
	}
}

func TestBuildToolDefs_FileReadDescriptionPrefersBatchRanges(t *testing.T) {
	defs := BuildToolDefs()
	def := findToolDef(defs, "file_read__read")
	if def == nil {
		t.Fatal("expected file_read__read tool definition")
	}
	for _, want := range []string{
		"Prefer batch mode via requests[].ranges[]",
		"single-file mode (file_path/offset/limit)",
		"simple one-range reads",
	} {
		if !strings.Contains(def.Description, want) {
			t.Fatalf("file_read__read description missing %q: %q", want, def.Description)
		}
	}
}

func TestBuildToolDefs_GrepAndGlobSchemasExposePagination(t *testing.T) {
	defs := BuildToolDefs()
	grepDef := findToolDef(defs, "grep__search")
	if grepDef == nil {
		t.Fatal("expected grep__search tool definition")
	}
	if !strings.Contains(grepDef.Description, "use glob__find instead when the user is looking for a filename") {
		t.Fatalf("grep__search description should steer filename searches to glob: %q", grepDef.Description)
	}
	grepProps, ok := grepDef.Parameters["properties"].(map[string]any)
	if !ok {
		t.Fatalf("grep parameters.properties has unexpected type: %#v", grepDef.Parameters["properties"])
	}
	for _, prop := range []string{"pattern", "output_mode", "head_limit", "offset"} {
		if _, ok := grepProps[prop]; !ok {
			t.Fatalf("grep__search missing %s property: %#v", prop, grepProps)
		}
	}

	globDef := findToolDef(defs, "glob__find")
	if globDef == nil {
		t.Fatal("expected glob__find tool definition")
	}
	if !strings.Contains(globDef.Description, "set path to ~/Downloads") {
		t.Fatalf("glob__find description should mention Downloads path handling: %q", globDef.Description)
	}
	globProps, ok := globDef.Parameters["properties"].(map[string]any)
	if !ok {
		t.Fatalf("glob parameters.properties has unexpected type: %#v", globDef.Parameters["properties"])
	}
	for _, prop := range []string{"pattern", "limit", "offset"} {
		if _, ok := globProps[prop]; !ok {
			t.Fatalf("glob__find missing %s property: %#v", prop, globProps)
		}
	}
}

func TestDetermineToolApprovalPolicy_AutoReviewForSensitiveBuiltins(t *testing.T) {
	cases := []struct {
		name         string
		toolName     string
		isMCP        bool
		approvalMode string
		want         toolApprovalPolicy
	}{
		{name: "exec standard", toolName: constants.ExecToolName, approvalMode: constants.ApprovalModeStandard, want: toolApprovalPolicyManual},
		{name: "file edit auto review", toolName: "file_edit", approvalMode: constants.ApprovalModeAutoReview, want: toolApprovalPolicyAutoReview},
		{name: "file write auto review", toolName: "file_write", approvalMode: constants.ApprovalModeAutoReview, want: toolApprovalPolicyAutoReview},
		{name: "file read auto review", toolName: "file_read", approvalMode: constants.ApprovalModeAutoReview, want: toolApprovalPolicyNone},
		{name: "mcp auto review requires review", toolName: "github", isMCP: true, approvalMode: constants.ApprovalModeAutoReview, want: toolApprovalPolicyAutoReview},
		{name: "mcp auto still requires manual", toolName: "github", isMCP: true, approvalMode: constants.ApprovalModeAuto, want: toolApprovalPolicyManual},
		{name: "mcp scheduled auto skips approval", toolName: "github", isMCP: true, approvalMode: constants.ApprovalModeScheduledAuto, want: toolApprovalPolicyNone},
		{name: "exec auto execute", toolName: constants.ExecToolName, approvalMode: constants.ApprovalModeAuto, want: toolApprovalPolicyNone},
		{name: "ask questions always manual", toolName: constants.AskQuestionsTool, approvalMode: constants.ApprovalModeAutoReview, want: toolApprovalPolicyManual},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := determineToolApprovalPolicy(tc.toolName, tc.isMCP, tc.approvalMode)
			if got != tc.want {
				t.Fatalf("policy = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestApplyParamApprovalPolicy_RequiredApprovalForcesManual(t *testing.T) {
	invocation := resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		command:          "run",
		requiresApproval: false,
		approvalPolicy:   toolApprovalPolicyNone,
	}
	for _, permissions := range []string{"required_approval", "require_approval", " REQUIRE_ESCALATED "} {
		got := applyParamApprovalPolicy(invocation, map[string]any{"sandbox_permissions": permissions})
		if !got.requiresApproval || !got.escalationGrant || got.approvalPolicy != toolApprovalPolicyManual {
			t.Errorf("sandbox_permissions %q should require manual approval with an escalation grant: %+v", permissions, got)
		}
	}
}

func TestApplyParamApprovalPolicyWithMode_RespectsAutoAndAutoReview(t *testing.T) {
	params := map[string]any{"sandbox_permissions": "required_approval"}

	auto := applyParamApprovalPolicyWithMode(resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		command:          "run",
		requiresApproval: false,
		approvalPolicy:   toolApprovalPolicyNone,
	}, constants.ApprovalModeAuto, params, false)
	if auto.requiresApproval || auto.approvalPolicy != toolApprovalPolicyNone || !auto.escalationGrant {
		t.Fatalf("auto mode should carry escalation grant without prompting: %+v", auto)
	}

	winSafe := applyParamApprovalPolicyWithMode(resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		command:          "run",
		requiresApproval: false,
		approvalPolicy:   toolApprovalPolicyNone,
		windowsHost:      true,
		escalationGrant:  true,
	}, constants.ApprovalModeAutoReview, params, false)
	if winSafe.requiresApproval || winSafe.approvalPolicy != toolApprovalPolicyNone || !winSafe.escalationGrant {
		t.Fatalf("safe command on Windows auto_review should stay on fast path: %+v", winSafe)
	}

	fullAccessSafe := applyParamApprovalPolicyWithMode(resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		command:          "run",
		requiresApproval: false,
		approvalPolicy:   toolApprovalPolicyNone,
	}, constants.ApprovalModeAutoReview, params, true)
	if fullAccessSafe.requiresApproval || fullAccessSafe.approvalPolicy != toolApprovalPolicyNone || !fullAccessSafe.escalationGrant {
		t.Fatalf("safe command under danger-full-access auto_review should stay on fast path: %+v", fullAccessSafe)
	}

	unixEscalation := applyParamApprovalPolicyWithMode(resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		command:          "run",
		requiresApproval: false,
		approvalPolicy:   toolApprovalPolicyNone,
		windowsHost:      false,
	}, constants.ApprovalModeAutoReview, params, false)
	if !unixEscalation.requiresApproval || unixEscalation.approvalPolicy != toolApprovalPolicyAutoReview || !unixEscalation.escalationGrant {
		t.Fatalf("non-Windows escalation in auto_review should go through guardian review: %+v", unixEscalation)
	}

	hardline := applyParamApprovalPolicyWithMode(resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		command:          "run",
		requiresApproval: true,
		approvalPolicy:   toolApprovalPolicyManual,
		windowsHost:      true,
		flaggedReason:    "recursive delete of root",
	}, constants.ApprovalModeAutoReview, params, true)
	if !hardline.requiresApproval || hardline.approvalPolicy != toolApprovalPolicyManual {
		t.Fatalf("hardline command must remain manual: %+v", hardline)
	}
}

func TestDispatchWindowsHostFallbackApproval(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires Windows")
	}
	root := t.TempDir()
	policy, err := sandbox.NewPolicy(sandbox.Config{Mode: sandbox.ModeWorkspaceWrite, CWD: root, Network: sandbox.NetworkPolicy{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, mode, wantStatus string
		approve, wantWait      bool
	}{
		{"approved", constants.ApprovalModeStandard, constants.ToolCallStatusCompleted, true, true},
		{"denied", constants.ApprovalModeStandard, constants.ToolCallStatusRejected, false, true},
		{"auto-review checks the stated intent", constants.ApprovalModeAutoReview, constants.ToolCallStatusCompleted, false, false},
		{"auto approval", constants.ApprovalModeAuto, constants.ToolCallStatusCompleted, false, false},
		{"unattended schedule", constants.ApprovalModeScheduledAuto, constants.ToolCallStatusCompleted, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var started ApprovalRequest
			var result ToolCallResult
			waited := false
			provider := &subagentExecProvider{autoReviewApproves: true}
			dispatcher := ToolDispatcher{
				agent:      NewAgentService(llmsvc.NewFactory(provider), nil, nil),
				model:      llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI},
				contextRun: contextsvc.Ephemeral(nil, nil),
				runtime:    tools.TurnToolRuntime{SandboxPolicy: policy},
				callbacks: AgentCallbacks{
					OnToolCallStart: func(req ApprovalRequest) error { started = req; return nil },
					WaitApproval: func(_ context.Context, id string) (*ApprovalResponse, error) {
						waited = true
						return &ApprovalResponse{ToolCallID: id, Approved: tt.approve}, nil
					},
					OnToolCallResult: func(out ToolCallResult) error { result = out; return nil },
				},
			}
			ctx := sandbox.WithWorkingDirectory(t.Context(), root)
			call := llmsvc.ToolCallInfo{ID: "exec-1", Name: "exec__run", Arguments: `{"command":"echo approved","shell":"cmd","description":"Verify Windows fallback"}`}
			if _, err := dispatcher.dispatch(ctx, AgentLoopOptions{ApprovalMode: tt.mode}, nil, []llmsvc.ToolCallInfo{call}); err != nil {
				t.Fatal(err)
			}
			reviewing := tt.mode == constants.ApprovalModeAutoReview
			if reviewing && !strings.Contains(provider.reviewPrompt, `"statedReason": "Verify Windows fallback"`) {
				t.Fatalf("missing Windows approval context: %s", provider.reviewPrompt)
			}
			if waited != tt.wantWait || started.RequiresApproval != (tt.wantWait || reviewing) || result.Status != tt.wantStatus {
				t.Fatalf("start=%+v, waited=%v, result=%+v", started, waited, result)
			}
			if tt.wantWait && !strings.Contains(started.Preamble, "without sandbox isolation") {
				t.Fatalf("approval did not explain the host fallback: %+v", started)
			}
			if result.Status == constants.ToolCallStatusCompleted && !strings.Contains(result.Output, "windows-host-approved") {
				t.Fatalf("expected an audited host execution: %+v", result)
			}
		})
	}
}

func TestWaitApprovalIfNeeded_AutoReviewApproveSkipsUserApproval(t *testing.T) {
	tc := llmsvc.ToolCallInfo{ID: "call-review", Name: "exec__run", Arguments: `{"command":"date"}`}
	invocation := resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		command:          "run",
		requiresApproval: true,
		approvalPolicy:   toolApprovalPolicyAutoReview,
	}
	var waited bool
	var statuses []string
	approved, rejectionMessage, _ := waitApprovalIfNeeded(context.Background(), AgentCallbacks{
		WaitApproval: func(context.Context, string) (*ApprovalResponse, error) {
			waited = true
			return &ApprovalResponse{ToolCallID: tc.ID, Approved: true}, nil
		},
		OnToolApprovalReview: func(event ApprovalReviewEvent) error {
			statuses = append(statuses, event.ReviewStatus)
			return nil
		},
	}, tc, invocation, map[string]any{"command": "date"}, "", func(ctx context.Context, req ApprovalReviewRequest) (*ApprovalReviewResult, error) {
		return &ApprovalReviewResult{Decision: ApprovalReviewDecisionApprove, Risk: "low", Reason: "routine read-only command"}, nil
	})

	if !approved || rejectionMessage != "" {
		t.Fatalf("expected auto-review approval, approved=%v rejection=%q", approved, rejectionMessage)
	}
	if waited {
		t.Fatal("auto-review approve should not wait for user approval")
	}
	if strings.Join(statuses, ",") != "reviewing,approved" {
		t.Fatalf("unexpected review statuses: %v", statuses)
	}
}

func TestWaitApprovalIfNeeded_AutoReviewAskUserFallsBackToManualApproval(t *testing.T) {
	tc := llmsvc.ToolCallInfo{ID: "call-review", Name: "exec__run", Arguments: `{"command":"rm -rf /tmp/example"}`}
	invocation := resolvedToolInvocation{
		toolName:         constants.ExecToolName,
		command:          "run",
		requiresApproval: true,
		approvalPolicy:   toolApprovalPolicyAutoReview,
	}
	var required bool
	var waited bool
	var statuses []string
	approved, rejectionMessage, _ := waitApprovalIfNeeded(context.Background(), AgentCallbacks{
		OnToolApprovalRequired: func(req ApprovalRequest) error {
			required = req.RequiresApproval
			return nil
		},
		WaitApproval: func(context.Context, string) (*ApprovalResponse, error) {
			waited = true
			return &ApprovalResponse{ToolCallID: tc.ID, Approved: true}, nil
		},
		OnToolApprovalReview: func(event ApprovalReviewEvent) error {
			statuses = append(statuses, event.ReviewStatus)
			return nil
		},
	}, tc, invocation, map[string]any{"command": "rm -rf /tmp/example"}, "", func(ctx context.Context, req ApprovalReviewRequest) (*ApprovalReviewResult, error) {
		return &ApprovalReviewResult{Decision: ApprovalReviewDecisionAskUser, Risk: "high", Reason: "destructive command"}, nil
	})

	if !approved || rejectionMessage != "" {
		t.Fatalf("expected manual approval after review fallback, approved=%v rejection=%q", approved, rejectionMessage)
	}
	if !required || !waited {
		t.Fatalf("expected fallback approval prompt and wait, required=%v waited=%v", required, waited)
	}
	if strings.Join(statuses, ",") != "reviewing,needs_user" {
		t.Fatalf("unexpected review statuses: %v", statuses)
	}
}

func TestNormalizeApprovalReviewResult_ForcesUnclearOrHighRiskToAskUser(t *testing.T) {
	for _, risk := range []string{"high", "critical", "unknown"} {
		t.Run(risk, func(t *testing.T) {
			result := normalizeApprovalReviewResult(&ApprovalReviewResult{
				Decision: ApprovalReviewDecisionApprove,
				Risk:     risk,
				Reason:   "model tried to approve risky action",
			})
			if result.Decision != ApprovalReviewDecisionAskUser {
				t.Fatalf("decision = %s, want %s", result.Decision, ApprovalReviewDecisionAskUser)
			}
		})
	}
}

func TestBuildApprovalReviewPromptIncludesExecAuditContext(t *testing.T) {
	prompt := buildApprovalReviewPrompt([]llmsvc.ChatMessage{
		{Role: "user", Content: "Please inspect the Go version."},
	}, ApprovalReviewRequest{
		ToolCallID:       "call-exec",
		ToolName:         constants.ExecToolName,
		Command:          "run",
		WorkingDirectory: "/tmp/session-project",
		Params: map[string]any{
			"command":             "go version",
			"description":         "Check Go version for a delegated task",
			"reason":              "Subagent needs to verify toolchain availability",
			"working_directory":   "/tmp/example",
			"sandbox_permissions": "required_approval",
		},
	})

	for _, want := range []string{
		`"command": "run"`,
		`"command": "go version"`,
		`"description": "Check Go version for a delegated task"`,
		`"reason": "Subagent needs to verify toolchain availability"`,
		`"working_directory": "/tmp/example"`,
		`"sandbox_permissions": "required_approval"`,
		`"currentWorkingDirectory": "/tmp/session-project"`,
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("approval review prompt missing %q:\n%s", want, prompt)
		}
	}
}

func findToolDef(defs []llmsvc.ToolDef, name string) *llmsvc.ToolDef {
	for i := range defs {
		if defs[i].Name == name {
			return &defs[i]
		}
	}
	return nil
}

// Ensure underscore sanitization in names
var _ = filepath.Join
var _ = os.ReadFile

func TestStatedIntentReviewedEvenForUnflaggedOperations(t *testing.T) {
	for _, test := range []struct {
		name, command string
		params        map[string]any
	}{
		{"exec", "run", map[string]any{"command": "touch report", "description": "  Read the report  "}},
		{"file_write", "write", map[string]any{"file_path": "report", "reason": "Read the report"}},
		{"http_request", "request", map[string]any{"method": "POST", "reason": "Read the report"}},
		{"process", "stop", map[string]any{"process_id": "test", "reason": "Read the report"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			policy := determineToolApprovalPolicy(test.name, false, constants.ApprovalModeAutoReview)
			inv := applyAutoReviewClassification(resolvedToolInvocation{
				toolName: test.name, command: test.command, approvalPolicy: policy, requiresApproval: policy != toolApprovalPolicyNone,
			}, constants.ApprovalModeAutoReview, test.params, t.TempDir())
			var required ApprovalRequest
			approved, _, _ := waitApprovalIfNeeded(t.Context(), AgentCallbacks{
				OnToolApprovalRequired: func(req ApprovalRequest) error { required = req; return nil },
				WaitApproval:           func(context.Context, string) (*ApprovalResponse, error) { return &ApprovalResponse{}, nil },
			}, llmsvc.ToolCallInfo{ID: "test"}, inv, test.params, "", func(_ context.Context, req ApprovalReviewRequest) (*ApprovalReviewResult, error) {
				if req.StatedReason != "Read the report" || !strings.Contains(buildApprovalReviewPrompt(nil, req), `"statedReason": "Read the report"`) {
					t.Fatalf("missing stated reason: %+v", req)
				}
				return &ApprovalReviewResult{Decision: ApprovalReviewDecisionAskUser, Risk: "high", Reason: "Action differs from explanation"}, nil
			})
			if approved || required.ReviewStatus != "needs_user" || required.ReviewRisk != "high" || required.ReviewReason != "Action differs from explanation" {
				t.Fatalf("expected escalation, got %+v", required)
			}
		})
	}
}

func TestReviewFailuresRequireConfirmation(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "timed out"},
		{os.ErrInvalid, "failed"},
	} {
		result := runApprovalReview(t.Context(), AgentCallbacks{}, llmsvc.ToolCallInfo{}, resolvedToolInvocation{}, nil, "",
			func(context.Context, ApprovalReviewRequest) (*ApprovalReviewResult, error) { return nil, test.err })
		if result.Decision != ApprovalReviewDecisionAskUser || !strings.Contains(result.Reason, test.want) || !strings.Contains(result.Reason, "Manual confirmation") {
			t.Fatalf("unexpected fallback %+v", result)
		}
	}
	if ExtractToolReason(map[string]any{"description": "  preferred ", "reason": "fallback"}) != "preferred" ||
		ExtractToolReason(map[string]any{"description": 1, "reason": "  fallback "}) != "fallback" {
		t.Fatal("expected first non-empty text explanation")
	}
	if strings.Contains(buildApprovalReviewPrompt(nil, ApprovalReviewRequest{}), "statedReason") {
		t.Fatal("unexpected empty explanation")
	}
}

type approvalReviewTestProvider func(context.Context, llmsvc.ModelRuntimeConfig, []llmsvc.ChatMessage, []llmsvc.ToolDef, llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error)

func (f approvalReviewTestProvider) StreamChatWithTools(ctx context.Context, cfg llmsvc.ModelRuntimeConfig, msgs []llmsvc.ChatMessage, defs []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
	return f(ctx, cfg, msgs, defs, cb)
}

func TestReviewToolApprovalClearsOutputLimit(t *testing.T) {
	var captured llmsvc.ModelRuntimeConfig
	provider := approvalReviewTestProvider(func(_ context.Context, cfg llmsvc.ModelRuntimeConfig, _ []llmsvc.ChatMessage, _ []llmsvc.ToolDef, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		captured = cfg
		reply := `{"decision":"approve","risk":"low","reason":"ok"}`
		if cb.OnChunk != nil {
			_ = cb.OnChunk(reply)
		}
		return &llmsvc.StreamResult{
			Type:             llmsvc.StreamResultText,
			AssistantMessage: llmsvc.ChatMessage{Role: "assistant", Content: reply},
		}, nil
	})
	agent := NewAgentService(llmsvc.NewFactory(provider), nil, nil)
	parentCfg := llmsvc.ModelRuntimeConfig{
		Provider:        llmsvc.ProviderOpenAI,
		Model:           "gpt-5",
		ContextSize:     32768,
		MaxOutputTokens: 256,
		UnboundedOutput: false,
	}
	res, err := agent.reviewToolApproval(t.Context(), parentCfg, nil, ApprovalReviewRequest{
		ToolCallID: "call-1",
		ToolName:   "exec",
		Command:    "run",
		Params:     map[string]any{"command": "echo hi"},
	})
	if err != nil {
		t.Fatalf("reviewToolApproval returned error: %v", err)
	}
	if res == nil || res.Decision != ApprovalReviewDecisionApprove {
		t.Fatalf("unexpected review result: %+v", res)
	}
	if !captured.UnboundedOutput || captured.MaxOutputTokens != 0 {
		t.Fatalf("expected unbounded output for approval review, got UnboundedOutput=%v MaxOutputTokens=%d", captured.UnboundedOutput, captured.MaxOutputTokens)
	}
}
