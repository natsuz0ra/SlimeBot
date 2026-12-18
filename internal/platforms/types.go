package platforms

import (
	"context"
	"net/http"

	"slimebot/internal/domain"
	chatsvc "slimebot/internal/services/chat"
)

// InboundMessage is the normalized inbound shape from a platform.
type InboundMessage struct {
	Platform         string
	ConfigID         string
	SessionID        string
	ChatID           string
	SenderID         string
	SenderName       string
	MessageID        string
	ThreadID         string
	IsGroup          bool
	IsMentioned      bool
	Text             string
	Attachments      []InboundAttachment
	AttachmentIDs    []string
	Metadata         map[string]string
	ShowToolProgress bool
	commandAdmin     bool
	canRunCommand    func(string) bool
	choice           *commandChoice
}

// InboundAttachment holds basic metadata for a platform-side attachment.
type InboundAttachment struct {
	Source         string
	ProviderFileID string
	Name           string
	MimeType       string
	SizeBytes      int64
	Category       string
}

// OutboundSender abstracts platform send for reuse inside the dispatcher.
type OutboundSender interface {
	SendText(chatID string, text string) error
	SendApprovalKeyboard(chatID string, text string, approveData string, rejectData string) error
}

type ContextualSender interface {
	OutboundSender
	SendTextWithContext(ctx context.Context, chatID, text string, meta map[string]string) error
	SendApprovalWithContext(ctx context.Context, chatID, text, approveData, rejectData string, meta map[string]string) error
}

type TurnReplyKind uint8

const (
	TurnProgress TurnReplyKind = iota
	TurnToolStatus
	TurnInteraction
	TurnFinal
)

// TurnReply separates the final model answer from text between tool calls.
type TurnReply struct {
	Kind      TurnReplyKind
	Text      string
	Narration []string
	Chinese   bool
}

type TurnReplySender interface {
	// delivered reports whether the text was fully sent. An adapter may skip progress.
	SendTurnReply(ctx context.Context, chatID string, reply TurnReply, meta map[string]string) (delivered bool, err error)
}

type CommandButton struct {
	Label string
	Data  string
}

type CommandMenuSender interface {
	// Empty buttons complete an existing menu interaction.
	SendCommandMenu(ctx context.Context, chatID string, text string, buttons [][]CommandButton, metadata map[string]string) error
}

type platformUsageReader interface {
	Summary(context.Context, domain.UsageQuery) ([]domain.UsageSummary, error)
}

type platformContextCompactor interface {
	CompactContext(context.Context, string, string) (chatsvc.ContextCompactionResult, error)
}

type platformTurnSteerer interface {
	SteerSession(context.Context, string, string, string) (chatsvc.SteeringMessage, error)
}

// Start returns when the adapter is ready. Its context stays valid until shutdown.
// Stop releases resources from a successful or partially failed Start.
type RuntimeAdapter interface {
	Platform() string
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

type WebhookAdapter interface {
	RuntimeAdapter
	HandleWebhook(w http.ResponseWriter, r *http.Request)
}

type ConnectionTester interface {
	TestConnection(ctx context.Context) error
}

type AttachmentRegistrar interface {
	RegisterLocalFiles(sessionID string, files []chatsvc.LocalAttachmentFile) ([]chatsvc.UploadedAttachment, error)
}

type AdapterDeps struct {
	Dispatcher *Dispatcher
	Uploads    AttachmentRegistrar
	ConfigID   string
	// ReportConnection reports changes after Start, for adapters that reconnect in the background.
	ReportConnection func(err error)
}

type AdapterFactory func(rawAuthJSON string, deps AdapterDeps) (RuntimeAdapter, error)

type PlatformStatus = domain.MessagePlatformStatus

const (
	PlatformDisabled   = "disabled"
	PlatformStopped    = "stopped"
	PlatformConnecting = "connecting"
	PlatformConnected  = "connected"
	PlatformError      = "error"
)
