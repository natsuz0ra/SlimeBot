package repositories

import (
	"context"
	"errors"
	"net/url"
	"strings"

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

func (r *Repository) CreatePlatformSession(ctx context.Context, conversation, platform, name string) (domain.PlatformSession, error) {
	name = strings.TrimSpace(name)
	locked := name != ""
	if !locked {
		name = "New Chat"
	}
	id := constants.MessagePlatformSessionPrefix + url.PathEscape(platform) + ":" + uuid.NewString()
	entry := domain.PlatformSession{SessionID: id, Conversation: conversation, Active: true, Revision: 1}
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
