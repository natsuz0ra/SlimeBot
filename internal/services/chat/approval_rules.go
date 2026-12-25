package chat

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

// parseApprovalAllowRules decodes persisted approval allowlist rules safely.
func parseApprovalAllowRules(raw string) []domain.ApprovalAllowRule {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var rules []domain.ApprovalAllowRule
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil
	}
	return rules
}

// applyApprovalAllowRules clears approval requirement when a tool invocation
// matches an enabled user allowlist rule without bypassing interactive prompts,
// high-risk flags, or sandbox escalation grants.
func applyApprovalAllowRules(resolved resolvedToolInvocation, rules []domain.ApprovalAllowRule, params map[string]any, workingDir string) resolvedToolInvocation {
	if !resolved.requiresApproval || len(rules) == 0 {
		return resolved
	}
	if resolved.flaggedReason != "" || resolved.escalationGrant || resolved.windowsHost {
		return resolved
	}
	if resolved.toolName == constants.AskQuestionsTool ||
		resolved.toolName == constants.RequestSecretTool ||
		resolved.toolName == constants.PlanStartTool ||
		resolved.toolName == constants.PlanCompleteTool {
		return resolved
	}
	if !matchesApprovalAllowRules(rules, resolved, params, workingDir) {
		return resolved
	}
	resolved.requiresApproval = false
	resolved.approvalPolicy = toolApprovalPolicyNone
	return resolved
}

func matchesApprovalAllowRules(rules []domain.ApprovalAllowRule, resolved resolvedToolInvocation, params map[string]any, workingDir string) bool {
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if !matchesRuleWorkspace(rule.Workspace, workingDir) {
			continue
		}
		if !matchesRuleTool(rule.Tool, resolved) {
			continue
		}
		if matchesRulePattern(rule.Tool, rule.Pattern, resolved, params, workingDir) {
			return true
		}
	}
	return false
}

func matchesRuleWorkspace(ruleWorkspace, workingDir string) bool {
	ruleWorkspace = strings.TrimSpace(ruleWorkspace)
	if ruleWorkspace == "" {
		return true
	}
	workingDir = strings.TrimSpace(workingDir)
	if workingDir == "" {
		return false
	}
	base := filepath.Clean(ruleWorkspace)
	target := filepath.Clean(workingDir)
	if target == base {
		return true
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func matchesRuleTool(ruleTool string, resolved resolvedToolInvocation) bool {
	ruleTool = strings.ToLower(strings.TrimSpace(ruleTool))
	if ruleTool == "" {
		return false
	}
	if ruleTool == "*" {
		return true
	}
	toolName := strings.ToLower(strings.TrimSpace(resolved.toolName))
	modelFunc := strings.ToLower(strings.TrimSpace(resolved.modelFuncName))
	if resolved.isMCP {
		if ruleTool == "mcp:*" || ruleTool == "mcp" {
			return true
		}
		if strings.HasSuffix(ruleTool, "*") {
			prefix := strings.TrimSuffix(ruleTool, "*")
			return strings.HasPrefix(modelFunc, prefix) || strings.HasPrefix(toolName, prefix)
		}
		return ruleTool == modelFunc || ruleTool == toolName
	}
	if strings.HasSuffix(ruleTool, "*") {
		prefix := strings.TrimSuffix(ruleTool, "*")
		return strings.HasPrefix(toolName, prefix) || strings.HasPrefix(modelFunc, prefix)
	}
	return ruleTool == toolName || ruleTool == modelFunc
}

func matchesRulePattern(ruleTool, pattern string, resolved resolvedToolInvocation, params map[string]any, workingDir string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return true
	}
	if resolved.toolName == constants.ExecToolName {
		cmd, _ := params["command"].(string)
		return matchesSafeExecPrefix(cmd, pattern)
	}
	if resolved.isMCP {
		if strings.HasSuffix(pattern, "*") {
			prefix := strings.ToLower(strings.TrimSuffix(pattern, "*"))
			return strings.HasPrefix(strings.ToLower(resolved.command), prefix) ||
				strings.HasPrefix(strings.ToLower(resolved.modelFuncName), prefix)
		}
		return strings.EqualFold(resolved.command, pattern) || strings.EqualFold(resolved.modelFuncName, pattern)
	}
	if pathVal, ok := params["path"].(string); ok && strings.TrimSpace(pathVal) != "" {
		return matchesSafePathPrefix(pathVal, pattern, workingDir)
	}
	return strings.EqualFold(resolved.command, pattern)
}

// matchesSafeExecPrefix matches an exec command against a configured prefix only
// when the command has no shell chaining, piping, redirection, or subshell operators.
func matchesSafeExecPrefix(command, prefix string) bool {
	cmd := normalizeExecWhitespace(command)
	pfx := normalizeExecWhitespace(prefix)
	if cmd == "" || pfx == "" {
		return false
	}
	if containsShellControlOperator(cmd) {
		return false
	}
	if cmd == pfx {
		return true
	}
	return strings.HasPrefix(cmd, pfx+" ")
}

func normalizeExecWhitespace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func containsShellControlOperator(cmd string) bool {
	for _, token := range []string{"&&", "||", ";", "|", "`", "$(", "\n", "\r", ">", "<", "&"} {
		if strings.Contains(cmd, token) {
			return true
		}
	}
	return false
}

func matchesSafePathPrefix(rawPath, prefix, workingDir string) bool {
	rawPath = strings.TrimSpace(rawPath)
	prefix = strings.TrimSpace(prefix)
	if rawPath == "" || prefix == "" {
		return false
	}
	cleanPath := filepath.Clean(rawPath)
	if strings.HasPrefix(cleanPath, "..") {
		return false
	}
	cleanPrefix := filepath.Clean(prefix)
	if filepath.IsAbs(cleanPrefix) && !filepath.IsAbs(cleanPath) && workingDir != "" {
		cleanPath = filepath.Join(filepath.Clean(workingDir), cleanPath)
	}
	if cleanPath == cleanPrefix {
		return true
	}
	rel, err := filepath.Rel(cleanPrefix, cleanPath)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
