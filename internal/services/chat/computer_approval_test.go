package chat

import (
	"strings"
	"testing"

	"slimebot/internal/constants"
	llmsvc "slimebot/internal/services/llm"
)

func TestComputerToolApprovalClassification(t *testing.T) {
	cases := []struct {
		command string
		params  map[string]any
		reason  string
	}{
		{command: "observe"},
		{command: "list_windows"},
		{command: "list_apps"},
		{command: "wait"},
		{command: "setup", params: map[string]any{"action": "status"}},
		{command: "setup", params: map[string]any{"action": "doctor"}},
		{command: "setup", params: map[string]any{"action": "install"}, reason: "install cua-driver from github.com/trycua/cua"},
		{command: "setup", params: map[string]any{"action": "update"}, reason: "update cua-driver from github.com/trycua/cua"},
		{command: "click", reason: "desktop UI automation"},
		{command: "drag", reason: "desktop UI automation"},
		{command: "type", reason: "desktop UI automation"},
		{command: "key", reason: "desktop UI automation"},
		{command: "scroll", reason: "desktop UI automation"},
		{command: "set_value", reason: "desktop UI automation"},
		{command: "focus_app", reason: "foreground focus switch"},
		{command: "click", params: map[string]any{"delivery_mode": "foreground"}, reason: "foreground focus switch"},
		{command: "type", params: map[string]any{"bring_to_front": true}, reason: "foreground focus switch"},
	}
	for _, mode := range []string{constants.ApprovalModeStandard, constants.ApprovalModeAutoReview} {
		for _, tc := range cases {
			inv, err := resolveToolInvocation(llmsvc.ToolCallInfo{Name: "computer__" + tc.command}, nil, mode)
			if err != nil {
				t.Fatal(err)
			}
			result := applyAutoReviewClassification(inv, mode, tc.params, "")
			if result.requiresApproval != (tc.reason != "") || !strings.Contains(result.flaggedReason, tc.reason) {
				t.Errorf("%s %s %v: got %+v, expected reason %q", mode, tc.command, tc.params, result, tc.reason)
			}
			if tc.reason == "" && result.approvalPolicy != toolApprovalPolicyNone {
				t.Errorf("%s %s: read-only action required approval", mode, tc.command)
			}
		}
	}
}
