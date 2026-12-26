package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	"slimebot/internal/mcp"
	"slimebot/internal/sandbox"
	llmsvc "slimebot/internal/services/llm"
	"slimebot/internal/tools"
)

type resolvedToolInvocation struct {
	toolName         string
	command          string
	isMCP            bool
	serverAlias      string
	modelFuncName    string
	requiresApproval bool
	approvalPolicy   toolApprovalPolicy
	escalationGrant  bool
	windowsHost      bool
	flaggedReason    string
}

type toolApprovalPolicy string

const (
	toolApprovalPolicyNone       toolApprovalPolicy = "none"
	toolApprovalPolicyManual     toolApprovalPolicy = "manual"
	toolApprovalPolicyAutoReview toolApprovalPolicy = "auto_review"
)

// resolveToolInvocation normalizes a model function name into a tool invocation.
func resolveToolInvocation(tc llmsvc.ToolCallInfo, mcpToolMeta map[string]mcp.ToolMeta, approvalMode string) (resolvedToolInvocation, error) {
	meta, _ := tools.MetadataForTool(tc.Name)
	stableName := meta.StableName && meta.DefaultCommand != ""
	if mcpMeta, ok := mcpToolMeta[tc.Name]; ok && !stableName {
		policy := determineToolApprovalPolicy(mcpMeta.ServerAlias, true, approvalMode)
		serverName := strings.TrimSpace(mcpMeta.ServerName)
		if serverName == "" {
			serverName = mcpMeta.ServerAlias
		}
		modelFuncName := strings.TrimSpace(mcpMeta.FuncName)
		if modelFuncName == "" {
			modelFuncName = tc.Name
		}
		return resolvedToolInvocation{
			toolName:         serverName,
			command:          mcpMeta.ToolName,
			isMCP:            true,
			serverAlias:      mcpMeta.ServerAlias,
			modelFuncName:    modelFuncName,
			requiresApproval: policy != toolApprovalPolicyNone,
			approvalPolicy:   policy,
		}, nil
	}
	toolName, command, modelFuncName := meta.Name, meta.DefaultCommand, tc.Name
	var err error
	if !stableName {
		toolName, command, err = parseToolCallName(tc.Name)
		if err != nil {
			toolName = tc.Name
		}
	}
	if tool, ok := tools.Get(toolName); ok {
		commands := tool.Commands()
		if err != nil && len(commands) == 1 {
			toolName, command = tool.Name(), commands[0].Name
			modelFuncName = tools.ModelFunctionName(toolName, command)
			err = nil
		} else if err == nil && !slices.ContainsFunc(commands, func(candidate tools.Command) bool {
			return candidate.Name == command
		}) {
			return resolvedToolInvocation{}, invalidToolCommand(tc.Name, toolName, commands)
		}
	}
	if err != nil {
		return resolvedToolInvocation{}, err
	}
	policy := determineToolApprovalPolicy(toolName, false, approvalMode)
	if toolName == constants.ScheduleToolName && (command == "runs" || command == "targets") {
		policy = toolApprovalPolicyNone
	}
	return resolvedToolInvocation{
		toolName:         toolName,
		command:          command,
		isMCP:            false,
		modelFuncName:    modelFuncName,
		requiresApproval: policy != toolApprovalPolicyNone,
		approvalPolicy:   policy,
	}, nil
}

func invalidToolCommand(name, toolName string, commands []tools.Command) error {
	if tools.IsStableNameTool(toolName) {
		return fmt.Errorf("unknown tool %q: use %s", name, toolName)
	}
	if len(commands) == 1 {
		return fmt.Errorf("unknown tool %q: use %s", name, tools.ModelFunctionName(toolName, commands[0].Name))
	}
	functions := make([]string, 0, len(commands))
	for _, command := range commands {
		functions = append(functions, tools.ModelFunctionName(toolName, command.Name))
	}
	return fmt.Errorf("unknown tool %q: supported functions: %s", name, strings.Join(functions, ", "))
}

func applyParamApprovalPolicy(invocation resolvedToolInvocation, params map[string]any) resolvedToolInvocation {
	return applyParamApprovalPolicyWithMode(invocation, constants.ApprovalModeStandard, params, false)
}

func applyParamApprovalPolicyWithMode(invocation resolvedToolInvocation, approvalMode string, params map[string]any, noOSSandbox bool) resolvedToolInvocation {
	permissions, _ := params["sandbox_permissions"].(string)
	if !invocation.isExecRun() || tools.NormalizeSandboxPermissions(permissions) != "required_approval" {
		return invocation
	}
	invocation.escalationGrant = true
	switch approvalMode {
	case constants.ApprovalModeAuto, constants.ApprovalModeScheduledAuto:
		// Auto modes execute commands without prompting while carrying the escalation grant.
		return invocation
	case constants.ApprovalModeAutoReview:
		// Hardline commands stay manual. When no OS sandbox is active (Windows host fallback
		// or danger-full-access), redundant required_approval hints on safe commands stay on the fast path.
		if invocation.approvalPolicy == toolApprovalPolicyManual {
			return invocation
		}
		if (invocation.windowsHost || noOSSandbox) && !invocation.requiresApproval {
			return invocation
		}
		invocation.requiresApproval = true
		invocation.approvalPolicy = toolApprovalPolicyAutoReview
		if invocation.flaggedReason == "" {
			invocation.flaggedReason = "sandbox escalation requested (required_approval)"
		}
		return invocation
	default:
		invocation.requiresApproval = true
		invocation.approvalPolicy = toolApprovalPolicyManual
		return invocation
	}
}

func (invocation resolvedToolInvocation) isExecRun() bool {
	return !invocation.isMCP && invocation.toolName == constants.ExecToolName && invocation.command == "run"
}

func applyWindowsHostApproval(invocation resolvedToolInvocation, approvalMode string, needsFallback bool) resolvedToolInvocation {
	if needsFallback && invocation.isExecRun() {
		invocation.windowsHost = true
		invocation.escalationGrant = true
		if approvalMode != constants.ApprovalModeAuto &&
			approvalMode != constants.ApprovalModeScheduledAuto &&
			approvalMode != constants.ApprovalModeAutoReview {
			invocation.requiresApproval = true
			invocation.approvalPolicy = toolApprovalPolicyManual
		}
	}
	return invocation
}

func applyAutoReviewClassification(invocation resolvedToolInvocation, approvalMode string, params map[string]any, workingDir string) resolvedToolInvocation {
	// A low-risk classification alone cannot establish that the explanation is honest.
	checkIntent := approvalMode == constants.ApprovalModeAutoReview && ExtractToolReason(params) != ""
	if checkIntent && !invocation.isMCP && (invocation.toolName == "http_request" || invocation.toolName == "process" && invocation.command == "stop") {
		invocation.requiresApproval = true
		invocation.approvalPolicy = toolApprovalPolicyAutoReview
	}
	if (invocation.toolName == "computer" || invocation.toolName == "browser") && !invocation.isMCP && !checkIntent {
		tier, reason := classifyToolActionRisk(invocation, params, workingDir)
		if tier == toolRiskSafe {
			invocation.requiresApproval = false
			invocation.approvalPolicy = toolApprovalPolicyNone
		}
		invocation.flaggedReason = reason
		return invocation
	}
	if approvalMode != constants.ApprovalModeAutoReview || invocation.approvalPolicy != toolApprovalPolicyAutoReview {
		return invocation
	}
	tier, reason := classifyToolActionRisk(invocation, params, workingDir)
	switch tier {
	case toolRiskSafe:
		if checkIntent {
			invocation.flaggedReason = "verify the stated explanation against the operation"
			return invocation
		}
		invocation.requiresApproval = false
		invocation.approvalPolicy = toolApprovalPolicyNone
		invocation.flaggedReason = ""
	case toolRiskHardline:
		invocation.requiresApproval = true
		invocation.approvalPolicy = toolApprovalPolicyManual
		invocation.flaggedReason = reason
	default:
		invocation.flaggedReason = reason
	}
	return invocation
}

// notifyToolResult reports best-effort notifications made outside a recorded turn.
// The turn recorder tracks durable failures for the enclosing engine to return.
func notifyToolResult(callbacks AgentCallbacks, result ToolCallResult) {
	if callbacks.OnToolCallResult == nil {
		return
	}
	if err := callbacks.OnToolCallResult(result); err != nil {
		var persistenceErr *TurnPersistenceError
		if errors.As(err, &persistenceErr) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return
		}
		logging.Warn("failed_to_push_tool_result", "err", err)
	}
}

// waitApprovalIfNeeded blocks for frontend approval when required; returns (approved, rejectionMessage, answers).
func waitApprovalIfNeeded(
	ctx context.Context,
	callbacks AgentCallbacks,
	tc llmsvc.ToolCallInfo,
	invocation resolvedToolInvocation,
	params map[string]any,
	preamble string,
	review func(context.Context, ApprovalReviewRequest) (*ApprovalReviewResult, error),
) (bool, string, string) {
	if !invocation.requiresApproval {
		return true, "", ""
	}
	if invocation.approvalPolicy == toolApprovalPolicyAutoReview {
		reviewResult := runApprovalReview(ctx, callbacks, tc, invocation, params, preamble, review)
		if reviewResult != nil && reviewResult.Decision == ApprovalReviewDecisionApprove {
			return true, "", ""
		}
		if callbacks.OnToolApprovalRequired != nil {
			if err := callbacks.OnToolApprovalRequired(ApprovalRequest{
				ToolCallID:       tc.ID,
				ToolName:         invocation.toolName,
				Command:          invocation.command,
				ModelFuncName:    invocation.modelFuncName,
				Params:           params,
				RequiresApproval: true,
				ReviewStatus:     string(ApprovalReviewStatusNeedsUser),
				ReviewRisk:       reviewResultRisk(reviewResult),
				ReviewReason:     reviewResultReason(reviewResult),
				Preamble:         preamble,
			}); err != nil {
				notifyToolResult(callbacks, ToolCallResult{
					ToolCallID:       tc.ID,
					ToolName:         invocation.toolName,
					Command:          invocation.command,
					ModelFuncName:    invocation.modelFuncName,
					RequiresApproval: invocation.requiresApproval,
					Status:           constants.ToolCallStatusError,
					Error:            "Approval review failed to request user approval.",
				})
				return false, "Approval review failed to request user approval. The tool call was cancelled.", ""
			}
		}
	}
	approvalCtx, cancel := manualApprovalContext(ctx)
	defer cancel()

	var approval *ApprovalResponse
	var err error
	if callbacks.WaitApproval != nil {
		approval, err = callbacks.WaitApproval(approvalCtx, tc.ID)
	}
	if err != nil || approval == nil {
		notifyToolResult(callbacks, ToolCallResult{
			ToolCallID:       tc.ID,
			ToolName:         invocation.toolName,
			Command:          invocation.command,
			ModelFuncName:    invocation.modelFuncName,
			RequiresApproval: invocation.requiresApproval,
			Status:           constants.ToolCallStatusError,
			Error:            "Approval timed out.",
		})
		return false, "Approval timed out or failed. The tool call was cancelled.", ""
	}
	if !approval.Approved {
		notifyToolResult(callbacks, ToolCallResult{
			ToolCallID:       tc.ID,
			ToolName:         invocation.toolName,
			Command:          invocation.command,
			ModelFuncName:    invocation.modelFuncName,
			RequiresApproval: invocation.requiresApproval,
			Status:           constants.ToolCallStatusRejected,
			Error:            "Execution was rejected by the user.",
		})
		return false, "The user rejected this tool call. Please answer in another way or explain that authorization is required.", ""
	}
	_ = params
	_ = preamble
	return true, "", approval.Answers
}

func runApprovalReview(
	ctx context.Context,
	callbacks AgentCallbacks,
	tc llmsvc.ToolCallInfo,
	invocation resolvedToolInvocation,
	params map[string]any,
	preamble string,
	review func(context.Context, ApprovalReviewRequest) (*ApprovalReviewResult, error),
) *ApprovalReviewResult {
	if callbacks.OnToolApprovalReview != nil {
		_ = callbacks.OnToolApprovalReview(ApprovalReviewEvent{
			ToolCallID:   tc.ID,
			ToolName:     invocation.toolName,
			Command:      invocation.command,
			ReviewStatus: string(ApprovalReviewStatusReviewing),
		})
	}
	result := &ApprovalReviewResult{
		Decision: ApprovalReviewDecisionAskUser,
		Risk:     "unknown",
		Reason:   "Automatic approval review is unavailable.",
	}
	if review != nil {
		reviewCtx, cancel := context.WithTimeout(ctx, constants.AgentApprovalReviewTimeout)
		defer cancel()
		got, err := review(reviewCtx, ApprovalReviewRequest{
			StatedReason:     ExtractToolReason(params),
			ToolCallID:       tc.ID,
			ToolName:         invocation.toolName,
			Command:          invocation.command,
			Params:           params,
			Preamble:         preamble,
			WorkingDirectory: sandbox.WorkingDirectoryFromContext(ctx),
			FlaggedReason:    invocation.flaggedReason,
			WindowsHost:      invocation.windowsHost,
		})
		switch {
		case errors.Is(err, context.DeadlineExceeded), errors.Is(reviewCtx.Err(), context.DeadlineExceeded):
			logging.Warn("tool_approval_review_timeout", "tool", invocation.toolName, "command", invocation.command, "err", err)
			result.Reason = "Automatic approval review timed out. Manual confirmation is required."
		case err != nil:
			logging.Warn("tool_approval_review_failed", "tool", invocation.toolName, "command", invocation.command, "err", err)
			result.Reason = "Automatic approval review failed. Manual confirmation is required."
		default:
			result = normalizeApprovalReviewResult(got)
		}
	}
	status := ApprovalReviewStatusNeedsUser
	if result.Decision == ApprovalReviewDecisionApprove {
		status = ApprovalReviewStatusApproved
	}
	if callbacks.OnToolApprovalReview != nil {
		_ = callbacks.OnToolApprovalReview(ApprovalReviewEvent{
			ToolCallID:   tc.ID,
			ToolName:     invocation.toolName,
			Command:      invocation.command,
			ReviewStatus: string(status),
			ReviewRisk:   result.Risk,
			ReviewReason: result.Reason,
		})
	}
	return result
}

func normalizeApprovalReviewResult(result *ApprovalReviewResult) *ApprovalReviewResult {
	if result == nil {
		return &ApprovalReviewResult{Decision: ApprovalReviewDecisionAskUser, Risk: "unknown", Reason: "Automatic approval review returned no decision."}
	}
	decision := result.Decision
	if decision != ApprovalReviewDecisionApprove && decision != ApprovalReviewDecisionAskUser {
		decision = ApprovalReviewDecisionAskUser
	}
	risk := strings.ToLower(strings.TrimSpace(result.Risk))
	switch risk {
	case "low", "medium", "high", "critical":
	default:
		risk = "unknown"
	}
	if decision == ApprovalReviewDecisionApprove && risk != "low" && risk != "medium" {
		decision = ApprovalReviewDecisionAskUser
	}
	reason := strings.TrimSpace(result.Reason)
	if reason == "" {
		reason = "Automatic approval review did not provide a reason."
	}
	return &ApprovalReviewResult{Decision: decision, Risk: risk, Reason: reason}
}

func reviewResultRisk(result *ApprovalReviewResult) string {
	if result == nil {
		return "unknown"
	}
	return result.Risk
}

func reviewResultReason(result *ApprovalReviewResult) string {
	if result == nil {
		return "Automatic approval review is unavailable."
	}
	return result.Reason
}

// executeInvocation dispatches to MCP or built-in tool execution.
func (a *AgentService) executeInvocation(
	ctx context.Context,
	tc llmsvc.ToolCallInfo,
	invocation resolvedToolInvocation,
	params map[string]any,
	sessionID string,
	mcpConfigs []domain.MCPConfig,
) *tools.ExecuteResult {
	_ = sessionID
	if invocation.isMCP {
		argsAny, parseErr := parseToolCallArgsAny(tc.Arguments)
		if parseErr != nil {
			return &tools.ExecuteResult{Error: parseErr.Error()}
		}
		callResult, callErr := a.mcp.Execute(ctx, mcpConfigs, invocation.serverAlias, invocation.command, argsAny)
		if callErr != nil {
			return &tools.ExecuteResult{Error: callErr.Error()}
		}
		return &tools.ExecuteResult{Output: callResult.Output, Error: callResult.Error}
	}

	return executeToolCall(ctx, invocation.toolName, invocation.command, params)
}

// buildToolResultStatus maps execution outcome to the standard status string.
func buildToolResultStatus(execResult *tools.ExecuteResult) string {
	if strings.TrimSpace(execResult.Error) != "" {
		return constants.ToolCallStatusError
	}
	return constants.ToolCallStatusCompleted
}

// buildToolResultContent builds the tool message body written back into the model context.
func buildToolResultContent(execResult *tools.ExecuteResult) string {
	if execResult.Error != "" {
		return fmt.Sprintf("Execution result:\n%s\nError: %s", execResult.Output, execResult.Error)
	}
	return fmt.Sprintf("Execution result:\n%s", execResult.Output)
}

func manualApprovalContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if hasTurnDelivery(ctx) {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, constants.AgentApprovalTimeout)
}
