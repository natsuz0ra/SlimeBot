package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
)

func (s *Service) normalizeDelivery(ctx context.Context, target, originJSON, sessionID string) (string, string, error) {
	target = strings.TrimSpace(target)
	platform, chatID, explicit := strings.Cut(target, ":")
	platform = strings.ToLower(strings.TrimSpace(platform))
	chatID = strings.TrimSpace(chatID)
	switch {
	case !explicit && (platform == "" || platform == domain.ScheduledTaskDeliveryLocal):
		target = domain.ScheduledTaskDeliveryLocal
	case !explicit && platform == domain.ScheduledTaskDeliveryOriginTarget:
		target = platform
	case s.knownPlatform == nil || !s.knownPlatform(platform) || explicit && chatID == "":
		return "", "", fmt.Errorf("invalid delivery_target: use local, origin, a known platform, or platform:chat_id")
	case explicit:
		target = platform + ":" + chatID
	default:
		target = platform
	}
	if utf8.RuneCountInString(target) > 256 || strings.ContainsAny(target, "\r\n\x00") {
		return "", "", fmt.Errorf("invalid delivery_target length or characters")
	}
	if target == domain.ScheduledTaskDeliveryOriginTarget || originJSON != "" {
		origin, err := s.ResolveDeliveryOrigin(ctx, domain.ScheduledTask{SessionID: sessionID, DeliveryOriginJSON: originJSON})
		if err != nil {
			return "", "", err
		}
		raw, err := json.Marshal(origin)
		if err != nil {
			return "", "", err
		}
		originJSON = string(raw)
	}
	return target, originJSON, nil
}

func normalizeDeliveryThread(thread string) (string, error) {
	thread = strings.TrimSpace(thread)
	if utf8.RuneCountInString(thread) > 128 || strings.ContainsAny(thread, "\r\n\x00") {
		return "", fmt.Errorf("invalid delivery_thread_id length or characters")
	}
	return thread, nil
}

func (s *Service) ResolveDeliveryOrigin(ctx context.Context, task domain.ScheduledTask) (domain.ScheduledTaskDeliveryOrigin, error) {
	var origin domain.ScheduledTaskDeliveryOrigin
	if task.DeliveryOriginJSON != "" {
		if err := json.Unmarshal([]byte(task.DeliveryOriginJSON), &origin); err != nil {
			return origin, fmt.Errorf("invalid scheduled task delivery origin")
		}
	} else if task.SessionID != "" && s.platformSessionLookup != nil {
		entry, err := s.platformSessionLookup(ctx, task.SessionID)
		if err != nil && !errors.Is(err, apperrors.ErrNotFound) {
			return origin, fmt.Errorf("could not look up the scheduled task delivery origin")
		}
		origin = domain.ScheduledTaskDeliveryOrigin{Platform: entry.Platform, ConfigID: entry.ConfigID, ChatID: entry.ChatID, ThreadID: entry.ThreadID}
	}
	origin.Platform = strings.ToLower(strings.TrimSpace(origin.Platform))
	origin.ChatID = strings.TrimSpace(origin.ChatID)
	if origin.ChatID == "" || s.knownPlatform == nil || !s.knownPlatform(origin.Platform) {
		return origin, fmt.Errorf("delivery_target origin requires a messaging platform chat as the task source")
	}
	return origin, nil
}
