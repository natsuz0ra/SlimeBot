package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slimebot/internal/apperrors"
	"strings"
	"time"

	"slimebot/internal/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func encodeMessageAttachments(items []domain.MessageAttachment) string {
	if len(items) == 0 {
		return "[]"
	}
	data, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func decodeMessageAttachments(raw string) []domain.MessageAttachment {
	if raw == "" {
		return []domain.MessageAttachment{}
	}
	var items []domain.MessageAttachment
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return []domain.MessageAttachment{}
	}
	return items
}

func encodeTokenUsage(usage *domain.TokenUsage) string {
	if usage == nil || usage.IsZero() {
		return ""
	}
	data, err := json.Marshal(usage)
	if err != nil {
		return ""
	}
	return string(data)
}

func decodeTokenUsage(raw string) *domain.TokenUsage {
	if raw == "" {
		return nil
	}
	var usage domain.TokenUsage
	if err := json.Unmarshal([]byte(raw), &usage); err != nil || usage.IsZero() {
		return nil
	}
	return &usage
}

func normalizeMessages(items []domain.Message) {
	for idx := range items {
		items[idx].Attachments = decodeMessageAttachments(items[idx].AttachmentsJSON)
		items[idx].TokenUsage = decodeTokenUsage(items[idx].TokenUsageJSON)
	}
}

func (r *Repository) HasLearningSource(ctx context.Context, sessionID, messageID string) (bool, error) {
	var count int64
	err := r.dbWithContext(ctx).Model(&domain.Message{}).
		Where("session_id = ? AND id = ? AND role = ? AND is_interrupted = ?", sessionID, messageID, "assistant", false).
		Where("EXISTS (SELECT 1 FROM sessions WHERE id = ? AND deleted_at IS NULL)", sessionID).
		Count(&count).Error
	return count != 0, err
}

func (r *Repository) SaveSkillLearning(ctx context.Context, sessionID, messageID string, activity domain.SkillLearningActivity) (bool, error) {
	update := r.dbWithContext(ctx).Model(&domain.Message{}).
		Where("session_id = ? AND id = ? AND role = ? AND skill_learning IS NULL", sessionID, messageID, "assistant").
		Where("EXISTS (SELECT 1 FROM sessions WHERE id = ? AND deleted_at IS NULL)", sessionID).
		UpdateColumns(domain.Message{SkillLearning: &activity})
	return update.RowsAffected == 1, update.Error
}

func (r *Repository) ListRecentSkillLearning(ctx context.Context, sessionID string, limit int) ([]domain.Message, error) {
	var items []domain.Message
	err := r.dbWithContext(ctx).Select("id", "request_id", "skill_learning").
		Where("session_id = ? AND skill_learning IS NOT NULL", sessionID).
		Order("seq DESC").Limit(limit).Find(&items).Error
	return items, err
}

func (r *Repository) ListSessionMessagesPage(ctx context.Context, sessionID string, limit int, before *time.Time, beforeSeq *int64, after *time.Time, afterSeq *int64) ([]domain.Message, bool, error) {
	fetchLimit := limit + 1

	base := r.dbWithContext(ctx).Where("session_id = ?", sessionID)
	var messages []domain.Message
	var hasMore bool

	switch {
	case after != nil:
		if err := base.Where("(created_at > ?) OR (created_at = ? AND seq > ?)", *after, *after, *afterSeq).
			Order("created_at asc, seq asc").
			Limit(fetchLimit).
			Find(&messages).Error; err != nil {
			return nil, false, err
		}
		messages, hasMore = FetchWindow(messages, limit)
	default:
		query := base
		if before != nil {
			query = query.Where("(created_at < ?) OR (created_at = ? AND seq < ?)", *before, *before, *beforeSeq)
		}
		if err := query.
			Order("created_at desc, seq desc").
			Limit(fetchLimit).
			Find(&messages).Error; err != nil {
			return nil, false, err
		}
		// Trim oldest from the tail of the newest-first list, then reverse to chronological order.
		messages, hasMore = FetchWindow(messages, limit)
		for left, right := 0, len(messages)-1; left < right; left, right = left+1, right-1 {
			messages[left], messages[right] = messages[right], messages[left]
		}
	}

	if len(messages) == 0 {
		return messages, false, nil
	}
	normalizeMessages(messages)
	return messages, hasMore, nil
}

func (r *Repository) ListRecentSessionMessages(ctx context.Context, sessionID string, limit int) ([]domain.Message, error) {
	if limit <= 0 {
		return []domain.Message{}, nil
	}

	var messages []domain.Message
	err := r.dbWithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("created_at desc, seq desc").
		Limit(limit).
		Find(&messages).
		Error
	if err != nil {
		return nil, err
	}

	for left, right := 0, len(messages)-1; left < right; left, right = left+1, right-1 {
		messages[left], messages[right] = messages[right], messages[left]
	}
	normalizeMessages(messages)
	return messages, nil
}

func (r *Repository) ListAllSessionMessages(ctx context.Context, sessionID string, limit int) ([]domain.Message, error) {
	if limit == 0 {
		limit = 10000
	}
	var messages []domain.Message
	err := r.dbWithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("seq asc").
		Limit(limit).
		Find(&messages).
		Error
	if err != nil {
		return nil, err
	}
	normalizeMessages(messages)
	return messages, nil
}

func (r *Repository) ListSessionUserMessages(ctx context.Context, sessionID string) ([]domain.Message, error) {
	var messages []domain.Message
	err := r.dbWithContext(ctx).
		Select("id, session_id, role, content, attachments_json, seq, created_at").
		Where("session_id = ? AND role = ?", sessionID, "user").
		Order("created_at asc, seq asc").
		Find(&messages).
		Error
	if err != nil {
		return nil, err
	}
	normalizeMessages(messages)
	return messages, nil
}

func (r *Repository) AddMessageWithInput(ctx context.Context, input domain.AddMessageInput) (*domain.Message, error) {
	var message *domain.Message
	err := r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		message, err = addMessage(tx, input, false)
		return err
	})
	return message, err
}

func addMessage(tx *gorm.DB, input domain.AddMessageInput, deferContextImport bool) (*domain.Message, error) {
	message := &domain.Message{
		ID:                uuid.NewString(),
		SessionID:         input.SessionID,
		RequestID:         input.RequestID,
		Role:              input.Role,
		Content:           input.Content,
		IsInterrupted:     input.IsInterrupted,
		IsStopPlaceholder: input.IsStopPlaceholder,
		AttachmentsJSON:   encodeMessageAttachments(input.Attachments),
		TokenUsageJSON:    encodeTokenUsage(input.TokenUsage),
		Attachments:       input.Attachments,
		TokenUsage:        input.TokenUsage,
	}
	if !input.CreatedAt.IsZero() {
		message.CreatedAt = input.CreatedAt
	}
	var last domain.Message
	if err := tx.Model(&domain.Message{}).
		Select("seq").
		Where("session_id = ?", input.SessionID).
		Order("seq desc").
		Limit(1).
		Take(&last).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return message, err
	}
	message.Seq = last.Seq + 1
	if err := tx.Create(message).Error; err != nil {
		return message, err
	}
	// Steering and scheduled deliveries can arrive during an active context run.
	// Leave its revision intact until these messages are imported into context.
	if !input.IsSteering && !deferContextImport {
		if err := bumpContextHistory(tx, input.SessionID); err != nil {
			return message, err
		}
	}
	err := tx.Model(&domain.Session{}).Where("id = ?", input.SessionID).Update("updated_at", time.Now()).Error
	return message, err
}

func (r *Repository) GetSessionMessageSeq(ctx context.Context, sessionID, messageID string) (int64, error) {
	var message domain.Message
	err := r.dbWithContext(ctx).Select("seq").Where("session_id = ? AND id = ?", sessionID, messageID).Take(&message).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, fmt.Errorf("message %s: %w", messageID, apperrors.ErrNotFound)
	}
	return message.Seq, err
}

func (r *Repository) UpdateUserMessageAndPruneAfter(ctx context.Context, sessionID, messageID, content string) (*domain.Message, error) {
	trimmedSessionID := strings.TrimSpace(sessionID)
	trimmedMessageID := strings.TrimSpace(messageID)
	var updated domain.Message
	err := r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var target domain.Message
		if err := tx.
			Where("session_id = ? AND id = ?", trimmedSessionID, trimmedMessageID).
			Take(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("message %s: %w", trimmedMessageID, apperrors.ErrNotFound)
			}
			return err
		}
		if target.Role != "user" {
			return fmt.Errorf("message %s is not editable: %w", trimmedMessageID, apperrors.ErrInvalidInput)
		}
		if err := checkContextMessageEdit(tx, trimmedSessionID, target.Seq); err != nil {
			return err
		}

		var latestUser domain.Message
		if err := tx.
			Where("session_id = ? AND role = ?", trimmedSessionID, "user").
			Order("seq desc").
			Limit(1).
			Take(&latestUser).Error; err != nil {
			return err
		}
		if latestUser.ID != target.ID {
			return fmt.Errorf("message %s is not the latest user message: %w", trimmedMessageID, apperrors.ErrInvalidInput)
		}

		var prunedAssistantIDs []string
		if err := tx.Model(&domain.Message{}).
			Where("session_id = ? AND role = ? AND seq > ?", trimmedSessionID, "assistant", target.Seq).
			Pluck("id", &prunedAssistantIDs).Error; err != nil {
			return err
		}
		if len(prunedAssistantIDs) > 0 {
			var teamRunIDs []string
			if err := tx.Model(&domain.TeamRun{}).
				Where("session_id = ? AND assistant_message_id IN ?", trimmedSessionID, prunedAssistantIDs).
				Pluck("id", &teamRunIDs).Error; err != nil {
				return err
			}
			if len(teamRunIDs) > 0 {
				if err := tx.Where("team_run_id IN ?", teamRunIDs).Delete(&domain.TeamMemberRun{}).Error; err != nil {
					return err
				}
			}
			if err := tx.Where("session_id = ? AND assistant_message_id IN ?", trimmedSessionID, prunedAssistantIDs).
				Delete(&domain.TeamRun{}).Error; err != nil {
				return err
			}
			if err := tx.Where("session_id = ? AND assistant_message_id IN ?", trimmedSessionID, prunedAssistantIDs).
				Delete(&domain.ToolCallRecord{}).Error; err != nil {
				return err
			}
			if err := tx.Where("session_id = ? AND assistant_message_id IN ?", trimmedSessionID, prunedAssistantIDs).
				Delete(&domain.ThinkingRecord{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("session_id = ? AND seq > ?", trimmedSessionID, target.Seq).
			Delete(&domain.Message{}).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id = ?", trimmedSessionID).
			Delete(&domain.SessionContextSummary{}).Error; err != nil {
			return err
		}

		if err := invalidateContext(tx, trimmedSessionID, target.Seq); err != nil {
			return err
		}
		now := time.Now()
		if !now.After(target.CreatedAt) {
			now = target.CreatedAt.Add(time.Nanosecond)
		}
		if err := tx.Model(&domain.Message{}).
			Where("id = ?", target.ID).
			Updates(map[string]any{
				"content":    content,
				"created_at": now,
			}).Error; err != nil {
			return err
		}
		if err := tx.Model(&domain.Session{}).
			Where("id = ?", trimmedSessionID).
			Update("updated_at", now).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", target.ID).Take(&updated).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	items := []domain.Message{updated}
	normalizeMessages(items)
	return &items[0], nil
}

func (r *Repository) RollbackFromUserMessage(ctx context.Context, sessionID, messageID string) (*domain.Message, error) {
	sessionID = strings.TrimSpace(sessionID)
	messageID = strings.TrimSpace(messageID)
	var target domain.Message
	err := r.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("session_id = ? AND id = ?", sessionID, messageID).Take(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("message %s: %w", messageID, apperrors.ErrNotFound)
			}
			return err
		}
		if target.Role != "user" {
			return fmt.Errorf("message %s is not editable: %w", messageID, apperrors.ErrInvalidInput)
		}
		if err := checkContextMessageEdit(tx, sessionID, target.Seq); err != nil {
			return err
		}

		// Use subqueries so long histories do not exceed SQLite's parameter limit.
		assistantIDs := tx.Model(&domain.Message{}).Select("id").
			Where("session_id = ? AND role = ? AND seq > ?", sessionID, "assistant", target.Seq)
		teamRunIDs := tx.Model(&domain.TeamRun{}).Select("id").
			Where("session_id = ? AND assistant_message_id IN (?)", sessionID, assistantIDs)
		if err := tx.Where("team_run_id IN (?)", teamRunIDs).Delete(&domain.TeamMemberRun{}).Error; err != nil {
			return err
		}
		for _, record := range []any{&domain.TeamRun{}, &domain.ToolCallRecord{}, &domain.ThinkingRecord{}} {
			if err := tx.Where("session_id = ? AND assistant_message_id IN (?)", sessionID, assistantIDs).Delete(record).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("session_id = ? AND seq >= ?", sessionID, target.Seq).Delete(&domain.Message{}).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id = ?", sessionID).Delete(&domain.SessionContextSummary{}).Error; err != nil {
			return err
		}
		if err := invalidateContext(tx, sessionID, target.Seq); err != nil {
			return err
		}
		// Clear the remote history binding in the same transaction as the local history.
		return tx.Model(&domain.Session{}).Where("id = ?", sessionID).Updates(map[string]any{
			"updated_at":            time.Now(),
			"acp_remote_session_id": "",
		}).Error
	})
	if err != nil {
		return nil, err
	}
	target.Attachments = decodeMessageAttachments(target.AttachmentsJSON)
	target.TokenUsage = decodeTokenUsage(target.TokenUsageJSON)
	return &target, nil
}
