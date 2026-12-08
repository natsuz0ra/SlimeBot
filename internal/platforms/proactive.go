package platforms

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"slimebot/internal/domain"
)

type ProactiveSendRequest struct {
	Platform string
	ConfigID string
	ChatID   string
	ThreadID string
	Metadata map[string]string
	Text     string
}

const ProactiveMetadataKey = "proactive"

// ProactiveSendError contains only a public diagnostic. Retry is allowed
// before any message block was successfully sent.
type ProactiveSendError struct {
	Message   string
	Transient bool
}

func (e ProactiveSendError) Error() string { return e.Message }

func (m *Manager) SendProactive(ctx context.Context, req ProactiveSendRequest) (string, error) {
	spec, ok := findPlatformSpec(req.Platform)
	if !ok {
		return "", ProactiveSendError{Message: "Unknown message platform."}
	}
	chatID := strings.TrimSpace(req.ChatID)
	resolved := ""
	if chatID != "" {
		resolved = spec.ID + ":" + chatID
	}
	configs, err := m.source.ListMessagePlatformConfigs(ctx)
	if err != nil {
		return resolved, ProactiveSendError{Message: "Could not load message platform configurations."}
	}
	var cfg domain.MessagePlatformConfig
	for _, item := range configs {
		if item.Platform == spec.ID {
			cfg = item
			break
		}
	}
	if !cfg.IsEnabled {
		return resolved, ProactiveSendError{Message: fmt.Sprintf("Platform %s is disabled or not configured.", spec.ID)}
	}
	if req.ConfigID != "" && cfg.ID != req.ConfigID {
		return resolved, ProactiveSendError{Message: fmt.Sprintf("The original configuration for platform %s is unavailable.", spec.ID)}
	}
	if chatID == "" {
		policy, err := ParseAccessPolicy(cfg.AuthConfigJSON)
		if err != nil {
			return "", ProactiveSendError{Message: fmt.Sprintf("Platform %s has an invalid access policy.", spec.ID)}
		}
		chatID = policy.HomeChannel
		if chatID == "" {
			return "", ProactiveSendError{Message: fmt.Sprintf("Platform %s has no homeChannel configured.", spec.ID)}
		}
		resolved = spec.ID + ":" + chatID
	}

	hash := configFingerprint(spec.ID, cfg.AuthConfigJSON)
	m.mu.RLock()
	runner := m.runners[spec.ID]
	state := m.statuses[spec.ID].State
	var sender ContextualSender
	if runner != nil && runner.ctx.Err() == nil && runner.configID == cfg.ID && runner.configHash == hash && state == PlatformConnected {
		sender, _ = runner.adapter.(ContextualSender)
	}
	m.mu.RUnlock()
	if sender == nil {
		return resolved, ProactiveSendError{
			Message: fmt.Sprintf("Platform %s is disconnected.", spec.ID), Transient: state == PlatformConnecting,
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(runner.ctx, cancel)
	defer stop()
	meta := make(map[string]string, len(req.Metadata)+2)
	maps.Copy(meta, req.Metadata)
	meta[ProactiveMetadataKey] = "true"
	if thread := strings.TrimSpace(req.ThreadID); thread != "" {
		switch spec.ID {
		case "telegram":
			if id, err := strconv.ParseInt(thread, 10, 64); err != nil || id <= 0 {
				return resolved, ProactiveSendError{Message: "Telegram topic ID must be a positive integer."}
			}
			meta["message_thread_id"] = thread
		case "slack", "google_chat":
			meta["thread"] = thread
		case "feishu":
			if meta["threadID"] != thread {
				delete(meta, "messageID")
			}
			meta["threadID"] = thread
		case "mattermost":
			meta["root_id"] = thread
		case "discord":
			// Discord sends a thread message using the thread as the channel ID.
			chatID = thread
		case "teams":
			meta["replyTo"] = thread
		case "email":
			if meta["messageId"] == "" {
				meta["messageId"] = thread
			}
		}
	}
	sent := 0
	for _, block := range splitFinalAnswerBlocks(req.Text) {
		for _, chunk := range outboundTextChunks(sender, spec, block) {
			if err := sender.SendTextWithContext(ctx, chatID, chunk, meta); err != nil {
				failure := proactiveSendFailure(err, ctx.Err())
				var partial partialTextDelivery
				if sent > 0 || errors.As(err, &partial) {
					failure.Message = "Only part of the message was delivered. " + failure.Message
					failure.Transient = false
				}
				return resolved, failure
			}
			sent++
		}
	}
	if sent == 0 {
		return resolved, ProactiveSendError{Message: "The message has no text to deliver."}
	}
	return resolved, nil
}

func proactiveSendFailure(err, ctxErr error) ProactiveSendError {
	if ctxErr != nil {
		return ProactiveSendError{Message: connectionErrorMessage(ctxErr)}
	}
	var httpStatus PlatformHTTPError
	if errors.As(err, &httpStatus) {
		return ProactiveSendError{Message: httpStatus.Error(), Transient: httpStatus == http.StatusTooManyRequests || httpStatus >= 500}
	}
	var networkErr net.Error
	transient := errors.Is(err, ErrPlatformUnreachable) || errors.As(err, &networkErr) && networkErr.Timeout()
	var public PublicConnectionError
	if errors.As(err, &public) {
		return ProactiveSendError{Message: public.Error(), Transient: transient}
	}
	return ProactiveSendError{Message: "Message platform delivery failed.", Transient: transient}
}

type recentPlatformChatSource interface {
	ListRecentPlatformChats(context.Context, int) ([]domain.PlatformSessionEntry, error)
}

func (m *Manager) ListRecentChatsForConfig(ctx context.Context, platform, configID string) ([]domain.DeliverablePlatformChat, error) {
	result := []domain.DeliverablePlatformChat{}
	source, ok := m.source.(interface {
		ListRecentPlatformChatsForConfig(context.Context, string, string, int) ([]domain.PlatformSessionEntry, error)
	})
	if !ok {
		return result, nil
	}
	chats, err := source.ListRecentPlatformChatsForConfig(ctx, platform, configID, 10)
	if err != nil {
		return nil, errors.New("Could not load recent message platform chats.")
	}
	for _, chat := range chats {
		result = append(result, deliverablePlatformChat(chat))
	}
	return result, nil
}

func deliverablePlatformChat(chat domain.PlatformSessionEntry) domain.DeliverablePlatformChat {
	return domain.DeliverablePlatformChat{ChatID: chat.ChatID, ThreadID: chat.ThreadID, Name: chat.Name, LastActiveAt: chat.LastActiveAt}
}

func (m *Manager) ListDeliverableTargets(ctx context.Context) ([]domain.DeliverablePlatformTarget, error) {
	configs, err := m.source.ListMessagePlatformConfigs(ctx)
	if err != nil {
		return nil, errors.New("Could not load message platform configurations.")
	}
	var chats []domain.PlatformSessionEntry
	if source, ok := m.source.(recentPlatformChatSource); ok {
		chats, err = source.ListRecentPlatformChats(ctx, 200)
		if err != nil {
			return nil, errors.New("Could not load recent message platform chats.")
		}
	}
	statuses := m.Statuses()
	targets := make([]domain.DeliverablePlatformTarget, 0, len(configs))
	for _, cfg := range configs {
		spec, known := findPlatformSpec(cfg.Platform)
		if !cfg.IsEnabled || !known {
			continue
		}
		policy, _ := ParseAccessPolicy(cfg.AuthConfigJSON)
		status, ok := statuses[spec.ID]
		if !ok {
			status = PlatformStatus{Platform: spec.ID, State: PlatformStopped}
		}
		target := domain.DeliverablePlatformTarget{
			Platform: spec.ID, Name: spec.Name, Status: status, ProactivePushMode: spec.ProactivePushMode,
			HasHomeChannel: policy.HomeChannel != "", RecentChats: []domain.DeliverablePlatformChat{},
		}
		for _, chat := range chats {
			if chat.Platform == spec.ID && chat.ConfigID == cfg.ID {
				target.RecentChats = append(target.RecentChats, deliverablePlatformChat(chat))
				if len(target.RecentChats) == 10 {
					break
				}
			}
		}
		targets = append(targets, target)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Platform < targets[j].Platform })
	return targets, nil
}
