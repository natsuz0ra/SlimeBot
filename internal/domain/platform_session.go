package domain

import (
	"context"
	"time"
)

// PlatformSession binds a conversation's history entry to its local chat session.
type PlatformSession struct {
	SessionID     string `gorm:"primaryKey"`
	Conversation  string `gorm:"not null;index;uniqueIndex:idx_platform_active,where:active = 1"`
	Active        bool   `gorm:"not null"`
	ModelID       string
	ThinkingLevel string
	Revision      uint64     `gorm:"not null;default:1"`
	Platform      string     `gorm:"size:32;index;not null;default:''"`
	ConfigID      string     `gorm:"size:36;not null;default:''"`
	ChatID        string     `gorm:"size:256;not null;default:''"`
	ThreadID      string     `gorm:"size:128;not null;default:''"`
	LastActiveAt  *time.Time `gorm:"index"`
}

type PlatformSessionEntry struct {
	PlatformSession
	Name string
}

type DeliverablePlatformTarget struct {
	Platform          string                    `json:"platform"`
	Name              string                    `json:"name"`
	Status            MessagePlatformStatus     `json:"status"`
	ProactivePushMode string                    `json:"proactivePushMode"`
	HasHomeChannel    bool                      `json:"hasHomeChannel"`
	RecentChats       []DeliverablePlatformChat `json:"recentChats"`
}

type DeliverablePlatformChat struct {
	ChatID       string     `json:"chatId"`
	ThreadID     string     `json:"threadId,omitempty"`
	Name         string     `json:"name"`
	LastActiveAt *time.Time `json:"lastActiveAt"`
}

type PlatformDeliveryTargetLister interface {
	ListDeliverableTargets(context.Context) ([]DeliverablePlatformTarget, error)
}

type PlatformSessionStore interface {
	ActivePlatformSession(ctx context.Context, conversation string) (PlatformSession, error)
	CreatePlatformSession(ctx context.Context, conversation, platform, name string) (PlatformSession, error)
	UpdatePlatformSessionRoute(ctx context.Context, sessionID string, route ScheduledTaskDeliveryOrigin) error
	ListPlatformSessions(ctx context.Context, conversation string) ([]PlatformSessionEntry, error)
	ActivatePlatformSession(ctx context.Context, conversation, sessionID string) error
	SetPlatformSessionPreferences(ctx context.Context, session PlatformSession) error
	LatestPlatformUserMessage(ctx context.Context, sessionID string) (Message, error)
}
