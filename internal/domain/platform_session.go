package domain

import "context"

// PlatformSession binds a conversation's history entry to its local chat session.
type PlatformSession struct {
	SessionID     string `gorm:"primaryKey"`
	Conversation  string `gorm:"not null;index;uniqueIndex:idx_platform_active,where:active = 1"`
	Active        bool   `gorm:"not null"`
	ModelID       string
	ThinkingLevel string
	Revision      uint64 `gorm:"not null;default:1"`
}

type PlatformSessionEntry struct {
	PlatformSession
	Name string
}

type PlatformSessionStore interface {
	ActivePlatformSession(ctx context.Context, conversation string) (PlatformSession, error)
	CreatePlatformSession(ctx context.Context, conversation, platform, name string) (PlatformSession, error)
	ListPlatformSessions(ctx context.Context, conversation string) ([]PlatformSessionEntry, error)
	ActivatePlatformSession(ctx context.Context, conversation, sessionID string) error
	SetPlatformSessionPreferences(ctx context.Context, session PlatformSession) error
	LatestPlatformUserMessage(ctx context.Context, sessionID string) (Message, error)
}
