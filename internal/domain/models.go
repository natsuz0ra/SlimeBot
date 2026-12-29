package domain

import (
	"regexp"
	"time"
)

const (
	SessionKindChat     = "chat"
	SessionKindACPDraft = "acp_draft"
	SessionKindTaskRun  = "task_run"
	SessionKindSubagent = "subagent"
)

type Session struct {
	ID                 string     `gorm:"primaryKey;size:36" json:"id"`
	Kind               string     `gorm:"size:16;not null;default:chat;index" json:"kind"`
	Name               string     `gorm:"size:128;not null" json:"name"`
	WorkingDirectory   string     `gorm:"size:2048" json:"workingDirectory"`
	IsTitleLocked      bool       `gorm:"default:false;not null" json:"isTitleLocked"`
	IsPinned           bool       `gorm:"default:false;not null;index" json:"isPinned"`
	PinnedAt           *time.Time `json:"pinnedAt,omitempty"`
	IsArchived         bool       `gorm:"default:false;not null;index" json:"isArchived"`
	ArchivedAt         *time.Time `json:"archivedAt,omitempty"`
	ACPAgentID         *string    `gorm:"size:36;index" json:"acpAgentId,omitempty"`
	ACPRemoteSessionID string     `gorm:"size:128;not null;default:''" json:"-"`
	ModelConfigID      *string    `gorm:"size:36" json:"modelConfigId,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `gorm:"index" json:"updatedAt"`
	DeletedAt          *time.Time `gorm:"index" json:"-"`
}

type ACPConfig struct {
	ID         string    `gorm:"primaryKey;size:36" json:"id"`
	Name       string    `gorm:"size:128;not null" json:"name"`
	Command    string    `gorm:"size:512;not null" json:"command"`
	ArgsJSON   string    `gorm:"type:text;not null;default:'[]'" json:"-"`
	Args       []string  `gorm:"-" json:"args"`
	EnvJSON    string    `gorm:"type:text;not null;default:'{}'" json:"-"`
	EnvKeys    []string  `gorm:"-" json:"envKeys,omitempty"`
	DefaultCwd string    `gorm:"size:2048;not null;default:''" json:"defaultCwd,omitempty"`
	TimeoutSec int       `gorm:"not null;default:300" json:"timeoutSec"`
	IsEnabled  bool      `gorm:"not null" json:"isEnabled"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type Message struct {
	ID        string `gorm:"primaryKey;size:36" json:"id"`
	SessionID string `gorm:"size:36;index;index:idx_messages_session_created,priority:1;index:idx_messages_assistant_request,unique,where:request_id <> '' AND role = 'assistant',priority:1;not null" json:"sessionId"`
	Role      string `gorm:"size:16;index;not null" json:"role"`
	RequestID string `gorm:"size:64;index:idx_messages_assistant_request,priority:2" json:"-"`
	Content   string `gorm:"type:text;not null" json:"content"`
	// IsInterrupted is true if streaming assistant output was cancelled by the user or context.
	IsInterrupted bool `gorm:"not null;default:false" json:"isInterrupted"`
	// IsStopPlaceholder covers interrupt-with-no-body; UI can show i18n placeholder text.
	IsStopPlaceholder bool `gorm:"not null;default:false" json:"isStopPlaceholder"`
	// AttachmentsJSON persists attachment metadata JSON (not file bytes).
	AttachmentsJSON string `gorm:"type:text;not null;default:'[]'" json:"-"`
	// TokenUsageJSON persists provider-reported usage for assistant messages.
	TokenUsageJSON string                 `gorm:"type:text;not null;default:''" json:"-"`
	SkillLearning  *SkillLearningActivity `gorm:"type:text;serializer:json" json:"skillLearning,omitempty"`
	// Attachments is the runtime slice exposed to the frontend for attachment cards.
	Attachments []MessageAttachment `gorm:"-" json:"attachments"`
	// TokenUsage is provider-reported usage decoded from TokenUsageJSON.
	TokenUsage *TokenUsage `gorm:"-" json:"-"`
	CreatedAt  time.Time   `gorm:"index;index:idx_messages_session_created,priority:2" json:"createdAt"`
	Seq        int64       `gorm:"not null;default:0;index:idx_messages_session_created,priority:3" json:"seq"`
}

// SkillLearningActivity records a successful automatic write for an assistant reply.
type SkillLearningActivity struct {
	SkillID   string `json:"skillId"`
	SkillName string `json:"skillName"`
	Action    string `json:"action"`
}

// MessageAttachment is attachment metadata for a message (no raw file bytes).
type MessageAttachment struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Ext       string `json:"ext"`
	SizeBytes int64  `json:"sizeBytes"`
	MimeType  string `json:"mimeType"`
	Category  string `json:"category,omitempty"`
	IconType  string `json:"iconType"`
	// ContentHash is the sha256 of the retained bytes; it identifies the file independently of its name.
	ContentHash string `json:"contentHash,omitempty"`
	// Path is the retained local filesystem path hydrated for desktop inspection; not persisted in AttachmentsJSON.
	Path string `json:"path,omitempty"`
}

// ToolCallRecord persists one tool call lifecycle for history replay.
type ToolCallRecord struct {
	ID                 string     `gorm:"primaryKey;size:36" json:"id"`
	SessionID          string     `gorm:"size:36;index;not null;uniqueIndex:idx_tool_call_request,priority:1" json:"sessionId"`
	RequestID          string     `gorm:"size:36;index;not null;uniqueIndex:idx_tool_call_request,priority:2" json:"requestId"`
	AssistantMessageID *string    `gorm:"size:36;index" json:"assistantMessageId,omitempty"`
	ToolCallID         string     `gorm:"size:128;index;not null;uniqueIndex:idx_tool_call_request,priority:3" json:"toolCallId"`
	ToolName           string     `gorm:"size:128;not null" json:"toolName"`
	Command            string     `gorm:"size:128;not null" json:"command"`
	ModelFuncName      string     `gorm:"size:128" json:"-"`
	ParamsJSON         string     `gorm:"type:text;not null" json:"paramsJson"`
	Status             string     `gorm:"size:32;index;not null" json:"status"`
	RequiresApproval   bool       `gorm:"not null;default:false" json:"requiresApproval"`
	ParentToolCallID   string     `gorm:"size:128;index" json:"parentToolCallId,omitempty"`
	SubagentRunID      string     `gorm:"size:128;index" json:"subagentRunId,omitempty"`
	Output             string     `gorm:"type:text" json:"output,omitempty"`
	OutputDeferred     bool       `gorm:"->;-:migration" json:"-"`
	Error              string     `gorm:"type:text" json:"error,omitempty"`
	MetadataJSON       string     `gorm:"type:text" json:"metadataJson,omitempty"`
	StartedAt          time.Time  `gorm:"index;not null" json:"startedAt"`
	FinishedAt         *time.Time `gorm:"index" json:"finishedAt,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

// ThinkingRecord persists one model thinking block for history replay.
type ThinkingRecord struct {
	ID                 string     `gorm:"primaryKey;size:36" json:"id"`
	SessionID          string     `gorm:"size:36;index;not null;uniqueIndex:idx_thinking_request,priority:1" json:"sessionId"`
	RequestID          string     `gorm:"size:36;index;not null;uniqueIndex:idx_thinking_request,priority:2" json:"requestId"`
	AssistantMessageID *string    `gorm:"size:36;index" json:"assistantMessageId,omitempty"`
	ThinkingID         string     `gorm:"size:128;index;not null;uniqueIndex:idx_thinking_request,priority:3" json:"thinkingId"`
	ParentToolCallID   string     `gorm:"size:128;index" json:"parentToolCallId,omitempty"`
	SubagentRunID      string     `gorm:"size:128;index" json:"subagentRunId,omitempty"`
	Content            string     `gorm:"type:text" json:"content"`
	Status             string     `gorm:"size:32;index;not null" json:"status"`
	StartedAt          time.Time  `gorm:"index;not null" json:"startedAt"`
	FinishedAt         *time.Time `gorm:"index" json:"finishedAt,omitempty"`
	DurationMs         int64      `gorm:"not null;default:0" json:"durationMs"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

type AppSetting struct {
	Key       string    `gorm:"primaryKey;size:64" json:"key"`
	Value     string    `gorm:"type:text;not null" json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type LLMConfig struct {
	ID                 string              `gorm:"primaryKey;size:36" json:"id"`
	ProviderID         string              `gorm:"size:36;index" json:"providerId"`
	ProviderIcon       string              `gorm:"-" json:"providerIcon,omitempty"`
	ProviderPresetID   string              `gorm:"-" json:"providerPresetId,omitempty"`
	ProviderRegionID   string              `gorm:"-" json:"-"`
	Thinking           *ThinkingCapability `gorm:"-" json:"thinking,omitempty"`
	ProviderAuthHeader string              `gorm:"-" json:"-"`
	ProviderHeaders    map[string]string   `gorm:"-" json:"-"`
	ProviderName       string              `gorm:"-" json:"providerName,omitempty"`
	Name               string              `gorm:"size:128;not null" json:"name"`
	Provider           string              `gorm:"size:32;not null;default:'openai'" json:"provider"`
	BaseURL            string              `gorm:"size:512;not null" json:"baseUrl"`
	APIKey             string              `gorm:"size:512;not null" json:"-"`
	Model              string              `gorm:"size:128;not null" json:"model"`
	ContextSize        int                 `gorm:"not null;default:1000000" json:"contextSize"`
	ContextSizeSource  string              `gorm:"size:16;not null;default:'manual'" json:"contextSizeSource"`
	// SupportsVision opts a model out of inline image input; nil keeps the default (images inline).
	SupportsVision *bool     `json:"supportsVision,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// LLMProvider stores a named endpoint shared by its selectable models.
type LLMProvider struct {
	PresetID    string            `gorm:"size:64;not null;default:''" json:"presetId,omitempty"`
	Icon        string            `gorm:"size:64;not null;default:''" json:"icon,omitempty"`
	RegionID    string            `gorm:"size:64;not null;default:''" json:"regionId,omitempty"`
	AuthHeader  string            `gorm:"size:24;not null;default:''" json:"authHeader,omitempty"`
	HeadersJSON string            `gorm:"type:text;not null;default:'{}'" json:"-"`
	Headers     map[string]string `gorm:"-" json:"headers,omitempty"`
	ID          string            `gorm:"primaryKey;size:36" json:"id"`
	Name        string            `gorm:"size:128;not null" json:"name"`
	Protocol    string            `gorm:"size:32;not null" json:"protocol"`
	BaseURL     string            `gorm:"size:512;not null" json:"baseUrl"`
	APIKey      string            `gorm:"size:512" json:"-"`
	HasAPIKey   bool              `gorm:"-" json:"hasApiKey"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   time.Time         `json:"updatedAt"`
}

// SessionContextSummary stores the hidden compacted prefix for one chat session.
type SessionContextSummary struct {
	ID                      string    `gorm:"primaryKey;size:36" json:"id"`
	SessionID               string    `gorm:"size:36;not null;uniqueIndex:idx_context_summary_session_model,priority:1" json:"sessionId"`
	ModelConfigID           string    `gorm:"size:36;not null;default:'';uniqueIndex:idx_context_summary_session_model,priority:2" json:"modelConfigId"`
	Summary                 string    `gorm:"type:text;not null" json:"summary"`
	SummarizedUntilSeq      int64     `gorm:"not null;default:0" json:"summarizedUntilSeq"`
	PreCompactTokenEstimate int       `gorm:"not null;default:0" json:"preCompactTokenEstimate"`
	CreatedAt               time.Time `json:"createdAt"`
	UpdatedAt               time.Time `json:"updatedAt"`
}

type MCPConfig struct {
	ID        string    `gorm:"primaryKey;size:36" json:"id"`
	Name      string    `gorm:"size:128;not null" json:"name"`
	Config    string    `gorm:"type:text;not null" json:"config"`
	IsEnabled bool      `gorm:"default:true;not null" json:"isEnabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// MessagePlatformConfig stores external messaging platform settings.
// AuthConfigJSON is a JSON object for extensible per-platform auth fields.
type MessagePlatformConfig struct {
	ID                string                 `gorm:"primaryKey;size:36" json:"id"`
	Platform          string                 `gorm:"size:32;not null;uniqueIndex" json:"platform"`
	DisplayName       string                 `gorm:"size:64;not null" json:"displayName"`
	AuthConfigJSON    string                 `gorm:"type:text;not null" json:"authConfigJson"`
	IsEnabled         bool                   `gorm:"default:true;not null" json:"isEnabled"`
	ConfiguredSecrets []string               `gorm:"-" json:"configuredSecrets,omitempty"`
	Status            *MessagePlatformStatus `gorm:"-" json:"status,omitempty"`
	CreatedAt         time.Time              `json:"createdAt"`
	UpdatedAt         time.Time              `json:"updatedAt"`
}

type MessagePlatformStatus struct {
	Platform    string     `json:"platform"`
	State       string     `json:"state"`
	LastError   string     `json:"lastError,omitempty"`
	ConnectedAt *time.Time `json:"connectedAt,omitempty"`
}

// Plan is a markdown implementation plan generated by the LLM in plan mode.
type Plan struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	SessionID  string `json:"sessionId"`
	Status     string `json:"status"`
	CreatedAt  string `json:"createdAt"`
	ApprovedAt string `json:"approvedAt,omitempty"`
	Content    string `json:"content"`
}

type Skill struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	RelativePath string    `json:"relativePath"`
	Description  string    `json:"description"`
	Source       string    `json:"source"`
	SourceLabel  string    `json:"sourceLabel"`
	Provider     string    `json:"provider"`
	ReadOnly     bool      `json:"readOnly"`
	Enabled      bool      `json:"enabled"`
	Hidden       bool      `json:"hidden,omitempty"`
	AbsolutePath string    `json:"absolutePath,omitempty"`
	UploadedAt   time.Time `json:"uploadedAt"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// ChatSearchHit identifies either a session title or a visible message match.
type ChatSearchHit struct {
	SessionID        string    `json:"sessionId"`
	SessionName      string    `json:"sessionName"`
	WorkingDirectory string    `json:"workingDirectory,omitempty"`
	IsArchived       bool      `json:"isArchived,omitempty"`
	MessageID        string    `json:"messageId,omitempty"`
	Role             string    `json:"role,omitempty"`
	Content          string    `json:"-"`
	Snippet          string    `json:"snippet"`
	CreatedAt        time.Time `json:"createdAt"`
	Seq              int64     `json:"seq,omitempty"`
}

var contentMarkerRegex = regexp.MustCompile(`\n?<!-- (?:TOOL_CALL:.+?|THINKING:.+?|STEERING:.+?|PLAN_START|PLAN_END) -->\n?|^` + replyReferencePattern + `(?:\r?\n|$)`)

// StripContentMarkers removes internal timeline markers from message text.
func StripContentMarkers(input string) string {
	return contentMarkerRegex.ReplaceAllString(input, "")
}
