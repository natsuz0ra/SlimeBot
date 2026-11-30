package platforms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"slimebot/internal/constants"
	chatsvc "slimebot/internal/services/chat"
)

var (
	ErrNoPendingApproval = errors.New("no pending approval for this chat")
	errApprovalExpired   = errors.New("approval expired")
	errApprovalNotFound  = errors.New("approval context not found")
)

type approvalKey struct {
	platform   string
	toolCallID string
}

type pendingApproval struct {
	key      approvalKey
	chatID   string
	token    string
	expires  time.Time
	order    uint64
	done     chan struct{}
	response *chatsvc.ApprovalResponse
	err      error
}

type approvalBroker struct {
	mu         sync.Mutex
	byToolCall map[approvalKey]*pendingApproval
	byToken    map[string]*pendingApproval
	nextOrder  uint64
	now        func() time.Time
}

func NewApprovalBroker() *approvalBroker {
	return &approvalBroker{byToolCall: make(map[approvalKey]*pendingApproval), byToken: make(map[string]*pendingApproval), now: time.Now}
}

func newApprovalKey(platform, toolCallID string) approvalKey {
	return approvalKey{platform: strings.ToLower(strings.TrimSpace(platform)), toolCallID: strings.TrimSpace(toolCallID)}
}

func (b *approvalBroker) Register(toolCallID, chatID string, ttl time.Duration) (string, string, error) {
	return b.RegisterForPlatform(constants.TelegramPlatformName, toolCallID, chatID, ttl)
}

func (b *approvalBroker) RegisterForPlatform(platform, toolCallID, chatID string, ttl time.Duration) (string, string, error) {
	key := newApprovalKey(platform, toolCallID)
	chatID = strings.TrimSpace(chatID)
	if key.platform == "" || key.toolCallID == "" || chatID == "" || ttl <= 0 {
		return "", "", errors.New("platform, toolCallID, chatID and positive approval TTL are required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.cleanupExpired(now)
	var random [16]byte
	rand.Read(random[:])
	token := hex.EncodeToString(random[:])

	if old := b.byToolCall[key]; old != nil {
		b.remove(old, errApprovalNotFound)
	}
	b.nextOrder++
	entry := &pendingApproval{key: key, chatID: chatID, token: token, expires: now.Add(ttl), order: b.nextOrder, done: make(chan struct{})}
	b.byToolCall[key] = entry
	b.byToken[token] = entry
	return "ap:" + token, "rj:" + token, nil
}

func (b *approvalBroker) Wait(ctx context.Context, toolCallID string) (*chatsvc.ApprovalResponse, error) {
	return b.WaitForPlatform(ctx, constants.TelegramPlatformName, toolCallID)
}

func (b *approvalBroker) WaitForPlatform(ctx context.Context, platform, toolCallID string) (*chatsvc.ApprovalResponse, error) {
	key := newApprovalKey(platform, toolCallID)
	b.mu.Lock()
	entry := b.byToolCall[key]
	if entry == nil {
		b.mu.Unlock()
		return nil, errApprovalNotFound
	}
	remaining := entry.expires.Sub(b.now())
	b.mu.Unlock()

	timer := time.NewTimer(remaining)
	defer timer.Stop()
	var err error
	select {
	case <-entry.done:
	case <-ctx.Done():
		err = ctx.Err()
	case <-timer.C:
		err = errApprovalExpired
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.byToolCall[key] == entry {
		b.remove(entry, err)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return entry.response, entry.err
}

func (b *approvalBroker) ResolveByCallback(chatID, callbackData string) (bool, error) {
	return b.ResolveByPlatformCallback(constants.TelegramPlatformName, chatID, callbackData)
}

func (b *approvalBroker) ResolveByPlatformCallback(platform, chatID, callbackData string) (bool, error) {
	action, token, ok := strings.Cut(strings.TrimSpace(callbackData), ":")
	action, token = strings.TrimSpace(action), strings.TrimSpace(token)
	if !ok || token == "" || (action != "ap" && action != "rj") {
		return false, errors.New("invalid approval callback data")
	}
	platform = newApprovalKey(platform, "").platform
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cleanupExpired(b.now())
	entry := b.byToken[token]
	if entry == nil {
		return false, errors.New("approval token is invalid or expired")
	}
	if entry.key.platform != platform || entry.chatID != strings.TrimSpace(chatID) {
		return false, errors.New("approval token does not belong to this platform and chat")
	}
	return b.resolve(entry, action == "ap"), nil
}

func (b *approvalBroker) ResolveLatestForChat(platform, chatID string, approved bool) (bool, error) {
	platform = newApprovalKey(platform, "").platform
	chatID = strings.TrimSpace(chatID)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cleanupExpired(b.now())

	var latest *pendingApproval
	for _, entry := range b.byToken {
		if entry.key.platform == platform && entry.chatID == chatID && (latest == nil || latest.order < entry.order) {
			latest = entry
		}
	}
	if latest == nil {
		return false, ErrNoPendingApproval
	}
	return b.resolve(latest, approved), nil
}

func (b *approvalBroker) Remove(toolCallID string) {
	b.RemoveForPlatform(constants.TelegramPlatformName, toolCallID)
}

func (b *approvalBroker) RemoveForPlatform(platform, toolCallID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if entry := b.byToolCall[newApprovalKey(platform, toolCallID)]; entry != nil {
		b.remove(entry, errApprovalNotFound)
	}
}

// Keep resolved entries until Wait consumes the result, including when a reply
// arrives before the dispatcher has started waiting.
func (b *approvalBroker) resolve(entry *pendingApproval, approved bool) bool {
	delete(b.byToken, entry.token)
	entry.response = &chatsvc.ApprovalResponse{ToolCallID: entry.key.toolCallID, Approved: approved}
	close(entry.done)
	return approved
}

func (b *approvalBroker) remove(entry *pendingApproval, err error) {
	delete(b.byToolCall, entry.key)
	if entry.response == nil {
		delete(b.byToken, entry.token)
		entry.err = err
		close(entry.done)
	}
}

func (b *approvalBroker) cleanupExpired(now time.Time) {
	for _, entry := range b.byToolCall {
		if !now.Before(entry.expires) {
			b.remove(entry, errApprovalExpired)
		}
	}
}
