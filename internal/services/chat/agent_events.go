package chat

import (
	"context"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/mcp"
	sandboxpolicy "slimebot/internal/sandbox"
	contextsvc "slimebot/internal/services/context"
	llmsvc "slimebot/internal/services/llm"
	"slimebot/internal/tools"
)

// ApprovalRequest is sent to the client for tool-call approval.
type ApprovalRequest struct {
	relayed          bool
	ToolCallID       string         `json:"toolCallId"`
	ToolName         string         `json:"toolName"`
	Command          string         `json:"command"`
	ModelFuncName    string         `json:"-"`
	Params           map[string]any `json:"params"`
	RequiresApproval bool           `json:"requiresApproval"`
	ReviewStatus     string         `json:"reviewStatus,omitempty"`
	ReviewRisk       string         `json:"reviewRisk,omitempty"`
	ReviewReason     string         `json:"reviewReason,omitempty"`
	Preamble         string         `json:"preamble,omitempty"`
	ParentToolCallID string         `json:"parentToolCallId,omitempty"`
	SubagentRunID    string         `json:"subagentRunId,omitempty"`
	TeamRunID        string         `json:"teamRunId,omitempty"`
	MemberRunID      string         `json:"memberRunId,omitempty"`
}

// ApprovalResponse is the client's approval decision.
type ApprovalResponse struct {
	ToolCallID string              `json:"toolCallId"`
	Approved   bool                `json:"approved"`
	Answers    string              `json:"answers,omitempty"` // JSON-encoded answers for ask_questions tool
	Secrets    tools.SecretPayload `json:"-"`
	// SecretDone optionally acknowledges the file write to the submitting platform.
	SecretDone chan<- bool `json:"-"`
}

type ApprovalReviewDecision string

const (
	ApprovalReviewDecisionApprove ApprovalReviewDecision = "approve"
	ApprovalReviewDecisionAskUser ApprovalReviewDecision = "ask_user"

	ApprovalReviewStatusReviewing ApprovalReviewStatus = "reviewing"
	ApprovalReviewStatusApproved  ApprovalReviewStatus = "approved"
	ApprovalReviewStatusNeedsUser ApprovalReviewStatus = "needs_user"
)

type ApprovalReviewStatus string

type ApprovalReviewRequest struct {
	StatedReason     string
	ToolCallID       string
	ToolName         string
	Command          string
	Params           map[string]any
	Preamble         string
	WorkingDirectory string
	FlaggedReason    string
	WindowsHost      bool
}

type ApprovalReviewResult struct {
	Decision ApprovalReviewDecision `json:"decision"`
	Risk     string                 `json:"risk"`
	Reason   string                 `json:"reason"`
}

type ApprovalReviewEvent struct {
	ToolCallID       string `json:"toolCallId"`
	ToolName         string `json:"toolName"`
	Command          string `json:"command"`
	ReviewStatus     string `json:"reviewStatus"`
	ReviewRisk       string `json:"reviewRisk,omitempty"`
	ReviewReason     string `json:"reviewReason,omitempty"`
	ParentToolCallID string `json:"parentToolCallId,omitempty"`
	SubagentRunID    string `json:"subagentRunId,omitempty"`
	TeamRunID        string `json:"teamRunId,omitempty"`
	MemberRunID      string `json:"memberRunId,omitempty"`
}

// ToolCallResult is pushed to the client after tool execution.
type ToolCallResult struct {
	ToolCallID       string `json:"toolCallId"`
	ToolName         string `json:"toolName"`
	Command          string `json:"command"`
	ModelFuncName    string `json:"-"`
	RequiresApproval bool   `json:"requiresApproval"`
	Status           string `json:"status"`
	Output           string `json:"output"`
	Error            string `json:"error"`
	Metadata         any    `json:"metadata,omitempty"`
	ParentToolCallID string `json:"parentToolCallId,omitempty"`
	SubagentRunID    string `json:"subagentRunId,omitempty"`
	TeamRunID        string `json:"teamRunId,omitempty"`
	MemberRunID      string `json:"memberRunId,omitempty"`
}

type TodoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
}

type TodoUpdate struct {
	Items []TodoItem `json:"items"`
	Note  string     `json:"note,omitempty"`
}

type ThinkingEventMeta struct {
	ParentToolCallID string
	SubagentRunID    string
	TeamRunID        string
	MemberRunID      string
}

type AgentEventMeta struct {
	ParentToolCallID string `json:"parentToolCallId,omitempty"`
	SubagentRunID    string `json:"subagentRunId,omitempty"`
	TeamRunID        string `json:"teamRunId,omitempty"`
	MemberRunID      string `json:"memberRunId,omitempty"`
}

type ModelRetryEvent struct {
	Attempt     int
	MaxAttempts int
	DelayMs     int64
	Reason      string
	StatusCode  int
	NextRetryAt string
	Meta        AgentEventMeta
	ModelRetryRollback
}

type ModelRetryRollback struct {
	ResetStream      bool `json:"resetStream,omitempty"`
	DiscardTextUTF16 int  `json:"discardTextUtf16,omitempty"`
	DiscardThinking  bool `json:"discardThinking,omitempty"`
}

type ContextLayerUsage struct {
	Layer  string `json:"layer"`
	Tokens int    `json:"tokens"`
}

type ContextUsage struct {
	SessionID              string              `json:"sessionId"`
	ModelConfigID          string              `json:"modelConfigId"`
	UsedTokens             int                 `json:"usedTokens"`
	TotalTokens            int                 `json:"totalTokens"`
	UsedPercent            int                 `json:"usedPercent"`
	AvailablePercent       int                 `json:"availablePercent"`
	IsCompacted            bool                `json:"isCompacted"`
	CompactedUntilSeq      int64               `json:"compactedUntilSeq,omitempty"`
	CompactedAt            string              `json:"compactedAt,omitempty"`
	InputBudget            int                 `json:"inputBudget,omitempty"`
	OutputReserve          int                 `json:"outputReserve,omitempty"`
	CompactionBeforeTokens int                 `json:"compactionBeforeTokens,omitempty"`
	CompactionAfterTokens  int                 `json:"compactionAfterTokens,omitempty"`
	CompactionReason       string              `json:"compactionReason,omitempty"`
	CompactionDurationMs   int64               `json:"compactionDurationMs,omitempty"`
	CompactionFailure      string              `json:"compactionFailure,omitempty"`
	Layers                 []ContextLayerUsage `json:"layers,omitempty"`
	Source                 string              `json:"source,omitempty"`
	State                  string              `json:"state,omitempty"`
}

// AgentCallbacks wires the agent loop to the outside world (streaming, approval, results).
type AgentCallbacks struct {
	OnTurnStarted func(turnID string) error
	OnUserMessage func(domain.Message) error
	OnPrivacy     func(llmsvc.PrivacySummary) error
	TitlePrefix   string
	OnChunk       func(chunk string) error
	OnModelRetry  func(ModelRetryEvent) error
	OnMCPWarning  func([]mcp.LoadWarning) error
	// OnModelStepDone runs after a successful model step, before tool execution.
	OnModelStepDone        func(AgentEventMeta) error
	OnSteeringApplied      func(change SteeringMessage) error
	OnContextUsage         func(usage ContextUsage) error
	OnContextCompacted     func(usage ContextUsage) error
	OnMessageEdited        func(messageID, content string, createdAt time.Time) error
	OnToolCallStart        func(req ApprovalRequest) error
	OnToolApprovalReview   func(event ApprovalReviewEvent) error
	OnToolApprovalRequired func(req ApprovalRequest) error
	WaitApproval           func(ctx context.Context, toolCallID string) (*ApprovalResponse, error)
	OnToolCallResult       func(result ToolCallResult) error
	OnTeamStart            func(run domain.TeamRun) error
	OnTeamMemberQueued     func(member domain.TeamMemberRun) error
	OnTeamDone             func(run domain.TeamRun) error
	OnSubagentStart        func(meta AgentEventMeta, title, task string) error
	OnSubagentChunk        func(meta AgentEventMeta, chunk string) error
	OnSubagentDone         func(meta AgentEventMeta, runErr error) error
	OnThinkingStart        func(meta ThinkingEventMeta) error
	OnThinkingChunk        func(chunk string, meta ThinkingEventMeta) error
	OnThinkingDone         func(meta ThinkingEventMeta) error
	OnTodoUpdate           func(update TodoUpdate) error
	OnPlanStart            func() error
	OnPlanChunk            func(chunk string) error
	OnPlanBody             func(planBody string) error
	OnTitleGenerated       func(sessionID, title string)
	OnPromptSuggestion     func(sessionID, suggestion string)
	turnRecordingError     func() error
}

// AgentLoopOptions configures nested agent execution.
type AgentLoopOptions struct {
	allowBrowser   bool
	PlatformOrigin *domain.ScheduledTaskDeliveryOrigin
	Cooperative    *cooperativeLoop
	MaxIterations  int
	ContextRun     *contextsvc.Run
	OnPrepared     func(contextsvc.Prepared) error
	// PrepareWireMessages builds the request copy sent to the provider (replayed images, ...).
	// It must not mutate the messages it receives; nil sends them unchanged.
	PrepareWireMessages  func([]llmsvc.ChatMessage) []llmsvc.ChatMessage
	steering             *turnInbox
	onBackgroundWake     func(backgroundWake) bool
	Depth                int
	ApprovalMode         string
	ApprovalAllowRules   []domain.ApprovalAllowRule
	PlanMode             bool
	PlanStarted          *bool
	PlanComplete         *bool
	SubagentModelID      string
	LatestUsage          *llmsvc.TokenUsage
	onGeneration         func(time.Duration, *llmsvc.TokenUsage)
	OnProviderUsage      func(usage llmsvc.TokenUsage) error
	SandboxPolicy        *sandboxpolicy.Policy
	AllowedToolFunctions map[string]struct{}
	teamRuntime          *teamRuntime
}
