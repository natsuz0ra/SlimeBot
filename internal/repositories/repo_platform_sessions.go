package repositories

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (r *Repository) ActivePlatformSession(ctx context.Context, conversation string) (domain.PlatformSession, error) {
	var entry domain.PlatformSession
	err := r.dbWithContext(ctx).Where("conversation = ? AND active = 1", conversation).Take(&entry).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return entry, apperrors.ErrNotFound
	}
	return entry, err
}

func (r *Repository) FindActivePlatformSessionByRoute(ctx context.Context, platform, configID, chatID, threadID string) (domain.PlatformSession, error) {
	return findActivePlatformSessionByRoute(r.dbWithContext(ctx), platform, configID, chatID, threadID)
}

func findActivePlatformSessionByRoute(db *gorm.DB, platform, configID, chatID, threadID string) (domain.PlatformSession, error) {
	query := db.Model(&domain.PlatformSession{}).Select("platform_sessions.*").
		Joins("JOIN sessions ON sessions.id = platform_sessions.session_id").
		Where("platform = ? AND chat_id = ? AND active = 1 AND sessions.deleted_at IS NULL", platform, chatID)
	// A different bot or topic does not share this delivery's history.
	if configID != "" {
		query = query.Where("config_id = ?", configID)
	}
	if threadID != "" {
		query = query.Where("thread_id = ?", threadID)
	}
	var entry domain.PlatformSession
	err := query.Order("last_active_at DESC, session_id").Take(&entry).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = apperrors.ErrNotFound
	}
	return entry, err
}

func (r *Repository) AddMessageToActivePlatformSession(ctx context.Context, platform, configID, chatID, threadID string, input domain.AddMessageInput) error {
	return r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		entry, err := findActivePlatformSessionByRoute(tx, platform, configID, chatID, threadID)
		if err != nil {
			return err
		}
		input.SessionID = entry.SessionID
		// Import the scheduled message on the next turn without invalidating an active context run.
		_, err = addMessage(tx, input, true)
		return err
	})
}

func (r *Repository) CreatePlatformSession(ctx context.Context, conversation, platform, name string) (domain.PlatformSession, error) {
	name = strings.TrimSpace(name)
	locked := name != ""
	if !locked {
		name = "New Chat"
	}
	id := constants.MessagePlatformSessionPrefix + url.PathEscape(platform) + ":" + uuid.NewString()
	entry := domain.PlatformSession{SessionID: id, Conversation: conversation, Platform: platform, Active: true, Revision: 1}
	err := r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := deactivatePlatformSession(tx, conversation); err != nil {
			return err
		}
		if err := tx.Create(&domain.Session{ID: id, Name: name, IsTitleLocked: locked}).Error; err != nil {
			return err
		}
		return tx.Create(&entry).Error
	})
	return entry, err
}

func (r *Repository) RenamePlatformSession(ctx context.Context, sessionID, name string) error {
	return r.RenameSessionByUser(ctx, sessionID, name)
}

func (r *Repository) UpdatePlatformSessionRoute(ctx context.Context, sessionID string, route domain.ScheduledTaskDeliveryOrigin) error {
	return r.dbWithContext(ctx).Model(&domain.PlatformSession{}).Where("session_id = ?", sessionID).
		Updates(map[string]any{
			"platform": route.Platform, "config_id": route.ConfigID, "chat_id": route.ChatID,
			"thread_id": route.ThreadID, "last_active_at": time.Now().UTC(),
		}).Error
}

func (r *Repository) GetPlatformSessionBySessionID(ctx context.Context, sessionID string) (domain.PlatformSession, error) {
	var entry domain.PlatformSession
	err := r.dbWithContext(ctx).Where("session_id = ?", sessionID).Take(&entry).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = apperrors.ErrNotFound
	}
	return entry, err
}

func (r *Repository) ListRecentPlatformChats(ctx context.Context, limit int) ([]domain.PlatformSessionEntry, error) {
	return r.listRecentPlatformChats(ctx, "", "", limit)
}

func (r *Repository) ListRecentPlatformChatsForConfig(ctx context.Context, platform, configID string, limit int) ([]domain.PlatformSessionEntry, error) {
	return r.listRecentPlatformChats(ctx, platform, configID, limit)
}

func (r *Repository) listRecentPlatformChats(ctx context.Context, platform, configID string, limit int) ([]domain.PlatformSessionEntry, error) {
	var entries []domain.PlatformSessionEntry
	if limit <= 0 {
		return entries, nil
	}
	partition := "conversation"
	recent := r.dbWithContext(ctx).Model(&domain.PlatformSession{}).
		Joins("JOIN sessions ON sessions.id = platform_sessions.session_id").
		Where("platform <> '' AND chat_id <> '' AND last_active_at IS NOT NULL AND sessions.deleted_at IS NULL")
	if configID != "" {
		partition = "chat_id"
		recent = recent.Where("platform = ? AND config_id = ?", platform, configID)
	}
	recent = recent.Select("platform_sessions.*, sessions.name, ROW_NUMBER() OVER (PARTITION BY " + partition + " ORDER BY last_active_at DESC, active DESC, session_id) AS route_rank")
	err := r.dbWithContext(ctx).Table("(?) AS recent", recent).Where("route_rank = 1").
		Order("last_active_at DESC, session_id").Limit(limit).Scan(&entries).Error
	return entries, err
}

func (r *Repository) ListPlatformSessions(ctx context.Context, conversation string) ([]domain.PlatformSessionEntry, error) {
	var entries []domain.PlatformSessionEntry
	err := r.dbWithContext(ctx).Model(&domain.PlatformSession{}).
		Select("platform_sessions.*, sessions.name").Joins("JOIN sessions ON sessions.id = platform_sessions.session_id").
		Where("conversation = ? AND sessions.deleted_at IS NULL", conversation).
		Order("active DESC, sessions.updated_at DESC, sessions.id ASC").Scan(&entries).Error
	return entries, err
}

func (r *Repository) ActivatePlatformSession(ctx context.Context, conversation, sessionID string) error {
	return r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := deactivatePlatformSession(tx, conversation); err != nil {
			return err
		}
		result := tx.Model(&domain.PlatformSession{}).Where("conversation = ? AND session_id = ?", conversation, sessionID).
			Updates(map[string]any{"active": true, "revision": gorm.Expr("revision + 1")})
		if result.Error == nil && result.RowsAffected == 0 {
			return apperrors.ErrNotFound
		}
		return result.Error
	})
}

func deactivatePlatformSession(tx *gorm.DB, conversation string) error {
	return tx.Model(&domain.PlatformSession{}).Where("conversation = ? AND active = 1", conversation).
		Update("active", false).Error
}

func (r *Repository) SetPlatformSessionPreferences(ctx context.Context, entry domain.PlatformSession) error {
	return r.dbWithContext(ctx).Model(&entry).Updates(map[string]any{
		"model_id": entry.ModelID, "thinking_level": entry.ThinkingLevel, "revision": gorm.Expr("revision + 1"),
	}).Error
}

func (r *Repository) LatestPlatformUserMessage(ctx context.Context, sessionID string) (domain.Message, error) {
	var message domain.Message
	err := r.dbWithContext(ctx).Where("session_id = ? AND role = 'user'", sessionID).
		Order("seq DESC, created_at DESC, id DESC").Take(&message).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return message, apperrors.ErrNotFound
	}
	return message, err
}
