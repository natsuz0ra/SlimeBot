package platforms

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
	chatsvc "slimebot/internal/services/chat"
)

type platformModelCatalog interface {
	List(context.Context) ([]domain.LLMConfig, error)
	Get(context.Context, string) (*domain.LLMConfig, error)
}

type platformSkillCatalog interface {
	BuildCatalogPrompt() (string, []domain.Skill, error)
}

type platformSessionTitles interface {
	GetSessionByID(context.Context, string) (*domain.Session, error)
	RenamePlatformSession(context.Context, string, string) error
}

func (message InboundMessage) conversationKey() string {
	value := fmt.Sprintf("%q/%q/%q/%q", message.Platform, message.ConfigID, strings.TrimSpace(message.ChatID), strings.TrimSpace(message.ThreadID))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
}

func (message InboundMessage) approvalScope() (platform, chat string) {
	if message.ConfigID == "" {
		return message.Platform, strings.TrimSpace(message.ChatID)
	}
	key := message.conversationKey()
	return message.Platform + ":" + key, key
}

func (message InboundMessage) deliveryOrigin() domain.ScheduledTaskDeliveryOrigin {
	origin := domain.ScheduledTaskDeliveryOrigin{
		Platform: message.Platform, ConfigID: message.ConfigID,
		ChatID: strings.TrimSpace(message.ChatID), ThreadID: strings.TrimSpace(message.ThreadID),
	}
	// Short-lived reply credentials are kept by the running adapters.
	var keys []string
	switch message.Platform {
	case "feishu":
		keys = []string{"messageID", "threadID"}
	case "email":
		keys = []string{"messageId", "references", "subject"}
	case "yuanbao":
		keys = []string{"reference", "privateGroup"}
	}
	for _, key := range keys {
		if value := message.Metadata[key]; value != "" {
			if origin.Metadata == nil {
				origin.Metadata = make(map[string]string)
			}
			origin.Metadata[key] = value
		}
	}
	return origin
}

func (d *Dispatcher) touchActivePlatformSession(ctx context.Context, message InboundMessage) error {
	if d.sessions == nil {
		return nil
	}
	entry, err := d.activePlatformSession(ctx, message.conversationKey())
	if err != nil || entry.SessionID == "" {
		return err
	}
	return d.sessions.UpdatePlatformSessionRoute(ctx, entry.SessionID, message.deliveryOrigin())
}

func (d *Dispatcher) activePlatformSession(ctx context.Context, key string) (domain.PlatformSession, error) {
	entry, err := d.sessions.ActivePlatformSession(ctx, key)
	if errors.Is(err, apperrors.ErrNotFound) {
		return entry, nil
	}
	return entry, err
}

func platformSessionName(name string) string {
	runes := []rune(strings.TrimSpace(name))
	return strings.TrimSpace(string(runes[:min(len(runes), 128)]))
}

func platformSessionLabel(name string, zh bool) string {
	if name = strings.TrimSpace(name); name == "" || name == "New Chat" {
		return tr(zh, "未命名会话", "Untitled session")
	}
	return name
}

func (d *Dispatcher) beginPlatformTurn(ctx context.Context, message InboundMessage) (context.Context, domain.PlatformSession, func(), bool, error) {
	if d.sessions == nil {
		session, err := d.chat.EnsureMessagePlatformSession(ctx, message.Platform)
		if err != nil {
			return ctx, domain.PlatformSession{}, nil, false, err
		}
		return ctx, domain.PlatformSession{SessionID: session.ID}, func() {}, false, nil
	}
	key := message.conversationKey()
	d.mu.Lock()
	defer d.mu.Unlock()
	if running := d.running[key]; running != nil {
		return ctx, domain.PlatformSession{SessionID: running.sessionID}, nil, running.steerable, chatsvc.ErrTurnBusy
	}
	entry, err := d.activePlatformSession(ctx, key)
	if err == nil && message.SessionID != "" && message.SessionID != entry.SessionID {
		err = chatsvc.ErrStaleTurn
	}
	if err == nil && entry.SessionID == "" {
		entry, err = d.sessions.CreatePlatformSession(ctx, key, message.Platform, "")
	}
	if err == nil {
		err = d.sessions.UpdatePlatformSessionRoute(ctx, entry.SessionID, message.deliveryOrigin())
	}
	if err != nil {
		return ctx, entry, nil, false, err
	}
	turnCtx, release := d.reservePlatformTurn(ctx, key, entry.SessionID, true)
	return turnCtx, entry, release, true, nil
}

// reservePlatformTurn requires d.mu and an idle conversation.
func (d *Dispatcher) reservePlatformTurn(ctx context.Context, key, sessionID string, steerable bool) (context.Context, func()) {
	turnCtx, cancel := context.WithCancel(ctx)
	d.running[key] = &platformRunningTurn{cancel: cancel, sessionID: sessionID, steerable: steerable}
	return turnCtx, func() {
		cancel()
		d.mu.Lock()
		delete(d.running, key)
		d.mu.Unlock()
	}
}

func (d *Dispatcher) platformModel(ctx context.Context, entry domain.PlatformSession) (string, error) {
	if entry.ModelID != "" {
		_, err := d.models.Get(ctx, entry.ModelID)
		if !errors.Is(err, apperrors.ErrNotFound) {
			return entry.ModelID, err
		}
	}
	return d.chat.ResolvePlatformModel(ctx)
}

func (d *Dispatcher) turnSettings(ctx context.Context, entry domain.PlatformSession) (model, thinking, approval string, err error) {
	model, err = d.platformModel(ctx, entry)
	if err != nil {
		return
	}
	thinking, approval, err = d.chat.ResolvePlatformRuntimeSettings(ctx)
	if entry.ThinkingLevel != "" {
		thinking = entry.ThinkingLevel
	}
	return
}
