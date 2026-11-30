package platforms

import (
	"context"
	"time"

	chatsvc "slimebot/internal/services/chat"
)

type legacyApprovalBroker interface {
	Register(toolCallID string, chatID string, ttl time.Duration) (string, string, error)
	Wait(ctx context.Context, toolCallID string) (*chatsvc.ApprovalResponse, error)
	ResolveByCallback(chatID string, callbackData string) (bool, error)
	Remove(toolCallID string)
}

// ApprovalBroker registers and resolves tool approvals by platform and chat.
type ApprovalBroker interface {
	legacyApprovalBroker
	RegisterForPlatform(platform, toolCallID, chatID string, ttl time.Duration) (string, string, error)
	WaitForPlatform(ctx context.Context, platform, toolCallID string) (*chatsvc.ApprovalResponse, error)
	ResolveByPlatformCallback(platform, chatID, callbackData string) (bool, error)
	ResolveLatestForChat(platform, chatID string, approved bool) (bool, error)
	RemoveForPlatform(platform, toolCallID string)
}
