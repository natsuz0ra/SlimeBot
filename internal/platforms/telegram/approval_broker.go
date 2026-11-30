package telegram

import "slimebot/internal/platforms"

// NewApprovalBroker preserves the Telegram constructor for existing callers.
func NewApprovalBroker() platforms.ApprovalBroker { return platforms.NewApprovalBroker() }
