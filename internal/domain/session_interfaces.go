package domain

import (
	"context"
	"time"
)

// SessionStore persists sessions: CRUD, message pagination, and tool-call records.
type SessionStore interface {
	GetSessionByID(ctx context.Context, id string) (*Session, error)
	FindSessionContent(ctx context.Context, sessionID, query string) (SessionContentSearch, error)
	SearchChats(ctx context.Context, query, scope string, limit, offset int) ([]ChatSearchHit, error)
	ListSessions(ctx context.Context, limit int, offset int, query string) ([]Session, error)
	CreateSession(ctx context.Context, name string, workingDirectory ...string) (*Session, error)
	ForkSession(ctx context.Context, sourceSessionID, upToMessageID, customName string) (*Session, error)
	ListSessionHTMLRenderIDs(ctx context.Context, sessionID string) ([]string, error)
	RenameSessionByUser(ctx context.Context, id, name string) error
	SetSessionPinned(ctx context.Context, id string, pinned bool) error
	SetSessionArchived(ctx context.Context, id string, archived bool) error
	ReadSessionExport(ctx context.Context, id string, includeTools, includeThinking bool) (SessionExportSnapshot, error)
	DeleteSession(ctx context.Context, id string) error
	RollbackFromUserMessage(ctx context.Context, sessionID, messageID string) (*Message, error)
	ActiveContextCompactedUntilSeq(ctx context.Context, sessionID string) (int64, error)
	ListSessionMessagesPage(ctx context.Context, sessionID string, limit int, before *time.Time, beforeSeq *int64, after *time.Time, afterSeq *int64) ([]Message, bool, error)
	GetToolCallOutput(ctx context.Context, sessionID, messageID, toolCallID string) (string, error)
	ListHistoryToolCalls(ctx context.Context, sessionID string, messageIDs []string, compact bool) ([]ToolCallRecord, error)
	ListSessionThinkingRecordsByAssistantMessageIDs(ctx context.Context, sessionID string, messageIDs []string) ([]ThinkingRecord, error)
}

type SessionExportSnapshot struct {
	Session   Session
	Messages  []Message
	ToolCalls []ToolCallRecord
	Thinking  []ThinkingRecord
}
