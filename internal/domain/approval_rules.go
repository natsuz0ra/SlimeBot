package domain

// ApprovalAllowRule defines a user-configured auto-approval rule for tool calls.
// Rules never bypass interactive user prompts (ask_questions, request_secret) or
// sandbox escalation / high-risk flags.
type ApprovalAllowRule struct {
	ID        string `json:"id"`
	Tool      string `json:"tool"`
	Pattern   string `json:"pattern,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Enabled   bool   `json:"enabled"`
}
