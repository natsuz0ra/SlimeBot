package qqbot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"slimebot/internal/constants"
	"slimebot/internal/logging"
	"slimebot/internal/platforms"
)

const (
	replyLifetime = time.Hour
	replyLimit    = 4000
	progressLimit = 400
)

const (
	errReplyExpired = platforms.PublicConnectionError("QQ Bot reply context expired.")
	errReplyQuota   = platforms.PublicConnectionError("QQ Bot passive reply quota exhausted.")
	errReplyClipped = platforms.PublicConnectionError("QQ Bot reply was shortened. See the full conversation in SlimeBot.")
)

type reply struct {
	id         string
	receivedAt time.Time
	sequence   atomic.Uint32

	mu                sync.Mutex
	confirmed         int
	inFlight          int
	uncertain         int
	progressAttempted bool
	refused           error
	settled           chan struct{}
}

func (r *reply) available(limit int) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.availableLocked(limit)
}

func (r *reply) availableLocked(limit int) (int, error) {
	if time.Since(r.receivedAt) >= replyLifetime {
		return 0, errReplyExpired
	}
	if r.refused != nil {
		return 0, r.refused
	}
	remaining := limit - r.confirmed - r.uncertain - r.inFlight
	if remaining <= 0 {
		return 0, errReplyQuota
	}
	return remaining, nil
}

// reserve leaves a slot for an interaction and two slots for the final answer.
func (r *reply) reserve(ctx context.Context, limit int, progress, progressRetry bool) (int, error) {
	for {
		r.mu.Lock()
		remaining, err := r.availableLocked(limit)
		if !progress && err == errReplyQuota && r.refused == nil && r.inFlight > 0 {
			if r.settled == nil {
				r.settled = make(chan struct{})
			}
			settled := r.settled
			r.mu.Unlock()
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-settled:
				continue
			}
		}
		if err != nil || progress && (remaining <= 3 || r.progressAttempted && !progressRetry) {
			r.mu.Unlock()
			return 0, err
		}
		if progress {
			r.progressAttempted = true
		}
		r.inFlight++
		r.mu.Unlock()
		return remaining, nil
	}
}

func (r *reply) settle(err error, rejected *platforms.PlatformResponseError) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inFlight--
	var refusal error
	if rejected != nil {
		refusal = passiveRefusal(rejected)
	}
	switch {
	case err == nil:
		r.confirmed++
	case refusal != nil:
		r.refused = refusal
	case rejected == nil || rejected.Status >= 500:
		// A transport failure or server error can follow an accepted request.
		r.uncertain++
	}
	if r.settled != nil {
		close(r.settled)
		r.settled = nil
	}
}

type replyRoute struct {
	path      string
	reference *reply
	limit     int
	v2        bool
}

func (a *adapter) ReplyPolicy(chat string) constants.ReplyPolicy {
	kind, _, _ := strings.Cut(chat, ":")
	var limit int
	switch kind {
	case "c2c":
		limit = 4
	case "group":
		limit = 5
	default:
		return constants.ReplyPolicy{}
	}
	return constants.ReplyPolicy{PassiveLimit: limit, ProactiveContinuation: a.cfg.AllowProactiveContinuation}
}

func (a *adapter) route(chat string, meta map[string]string, turn bool) (replyRoute, error) {
	path, err := replyPath(chat)
	if err != nil {
		return replyRoute{}, err
	}
	route := replyRoute{path: path, v2: strings.HasPrefix(path, "/v2/")}
	// Scheduled deliveries have their own target and must not inherit a
	// passive reply's lifetime or consume its remaining slots.
	if !turn && route.v2 && meta[platforms.ProactiveMetadataKey] == "true" {
		return route, nil
	}
	if id := meta["messageID"]; id != "" {
		route.reference = a.replies.Get(chat + "\x00" + id)
		if route.reference == nil {
			return route, errReplyExpired
		}
	} else if turn {
		return route, errReplyExpired
	} else {
		route.reference = a.latest.Get(chat)
	}
	if route.v2 && route.reference != nil {
		route.limit = a.ReplyPolicy(chat).PassiveLimit
	}
	return route, nil
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	route, err := a.route(chat, meta, false)
	if err != nil {
		return err
	}
	sent, err := a.sendReply(ctx, route, platforms.TurnReply{Kind: platforms.TurnInteraction, Text: text})
	return platforms.TextDeliveryResult(sent, err)
}

func (a *adapter) SendTurnReply(ctx context.Context, chat string, message platforms.TurnReply, meta map[string]string) (bool, error) {
	if message.Kind == platforms.TurnToolStatus {
		return false, nil
	}
	route, err := a.route(chat, meta, true)
	var sent int
	if err == nil {
		sent, err = a.sendReply(ctx, route, message)
	}
	if message.Kind == platforms.TurnProgress && (errors.Is(err, errReplyQuota) || errors.Is(err, errReplyExpired)) {
		return false, nil
	}
	if message.Kind == platforms.TurnFinal && err != nil {
		delivery := finalDeliveryError{sent: sent, reason: deliveryReason(err)}
		logging.Warn("qqbot_final_delivery_incomplete", "chat_id", chat, "sent_fragments", sent, "reason", delivery.reason)
		return false, delivery
	}
	return sent > 0 && err == nil, err
}

type finalDeliveryError struct {
	sent   int
	reason string
}

func (e finalDeliveryError) Error() string {
	return fmt.Sprintf("QQ Bot delivered %d final reply fragments: %s", e.sent, e.reason)
}

func (finalDeliveryError) SuppressDispatchNotice() {}

func deliveryReason(err error) string {
	var rejection *platforms.PlatformResponseError
	switch {
	case errors.Is(err, errReplyQuota), errors.Is(err, errReplyExpired), errors.Is(err, errReplyClipped):
		return err.Error()
	case errors.As(err, &rejection):
		return fmt.Sprintf("Provider rejected the request (HTTP %d, code %d).", rejection.Status, rejection.Code)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err.Error()
	default:
		return "Delivery could not be confirmed."
	}
}

type fragment struct {
	text      string
	narration bool
	finalOnly string
}

func (a *adapter) sendReply(ctx context.Context, route replyRoute, message platforms.TurnReply) (int, error) {
	markdown := route.v2 && a.cfg.MarkdownSupport
	split := func(text string) []string {
		if markdown {
			return platforms.SplitMarkdownText(a.Platform(), text)
		}
		return platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, false))
	}
	final := message.Kind == platforms.TurnFinal
	progress := message.Kind == platforms.TurnProgress
	if progress && utf8.RuneCountInString(message.Text) > progressLimit {
		return 0, nil
	}
	pending := prepareFragments(message, split)
	if progress && len(pending) != 1 {
		return 0, nil
	}
	proactive := final && message.Text != "" && a.cfg.AllowProactiveContinuation
	tryMarkdown := markdown
	progressRetry := false
	sent := 0
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		if markdown && !tryMarkdown && platforms.StripMarkdown(pending[0].text, false) == "" {
			pending = pending[1:]
			continue
		}
		passive := route.reference
		remaining := 0
		var err error
		if route.limit > 0 {
			available, _ := passive.available(route.limit)
			if final && message.Text != "" && len(pending) > available {
				pending = prioritizeConclusion(pending)
				if len(pending) == 0 {
					break
				}
			}
			remaining, err = passive.reserve(ctx, route.limit, progress, progressRetry)
			if err != nil {
				if !proactive || !(errors.Is(err, errReplyQuota) || errors.Is(err, errReplyExpired)) {
					return sent, err
				}
				// Send without a passive reference and discard any remaining narration.
				pending = prioritizeConclusion(pending)
				if len(pending) == 0 {
					break
				}
				passive = nil
			} else if progress && remaining == 0 {
				return 0, nil
			}
		} else if progress && !progressRetry && passive != nil {
			passive.mu.Lock()
			attempted := passive.progressAttempted
			passive.progressAttempted = true
			passive.mu.Unlock()
			if attempted {
				return 0, nil
			}
		}

		head := &pending[0]
		useMarkdown := tryMarkdown
		clipped := final && !proactive && remaining == 1 && len(pending) > 1
		content := head.text
		if markdown && (!useMarkdown || clipped) {
			content = platforms.StripMarkdown(content, false)
		}
		if clipped {
			useMarkdown = false
			content = addTruncationNotice(content, message.Chinese)
		}

		payload := a.replyPayload(content, passive, route.v2)
		if useMarkdown {
			delete(payload, "content")
			payload["msg_type"] = 2
			payload["markdown"] = map[string]string{"content": content}
		}
		err = a.deliver(ctx, route.path, payload)
		if progress {
			progressRetry = true
		}
		var rejected *platforms.PlatformResponseError
		errors.As(err, &rejected)
		if remaining > 0 {
			passive.settle(err, rejected)
		}
		if err == nil {
			sent++
			if clipped {
				return sent, errReplyClipped
			}
			pending = pending[1:]
			continue
		}
		if rejected == nil || route.limit > 0 && passive == nil {
			return sent, err
		}
		if refusal := passiveRefusal(rejected); refusal != nil {
			if proactive && route.limit > 0 {
				// settle recorded the explicit quota or expiry rejection.
				// Reserve will switch this unsent fragment to proactive delivery.
				continue
			}
			return sent, refusal
		}
		if isLengthRejection(rejected) {
			if progress {
				return sent, err
			}
			if head.finalOnly != "" {
				head.text, head.finalOnly = head.finalOnly, ""
				continue
			}
			left, right := platforms.BisectMessageText(head.text, useMarkdown)
			size := utf8.RuneCountInString(head.text)
			if size > 200 && left != "" && right != "" &&
				utf8.RuneCountInString(left) < size && utf8.RuneCountInString(right) < size {
				part := fragment{text: right, narration: head.narration}
				head.text = left
				pending = append([]fragment{*head, part}, pending[1:]...)
				continue
			}
			return sent, err
		}
		if useMarkdown && canFallbackToText(rejected) {
			tryMarkdown = false
			continue
		}
		if !useMarkdown && isLinkRejection(rejected) {
			if defanged := defangLinks(head.text); defanged != head.text {
				head.text = defanged
				continue
			}
		}
		return sent, err
	}
	return sent, nil
}

func prepareFragments(message platforms.TurnReply, split func(string) []string) []fragment {
	narration := split(strings.Join(message.Narration, "\n\n"))
	conclusion := split(message.Text)
	pending := make([]fragment, 0, len(narration)+len(conclusion))
	for _, text := range narration {
		pending = append(pending, fragment{text: text, narration: len(conclusion) > 0})
	}
	if len(pending) != 0 && len(conclusion) != 0 {
		last := &pending[len(pending)-1]
		if joined := last.text + "\n\n" + conclusion[0]; utf8.RuneCountInString(joined) <= replyLimit {
			*last = fragment{text: joined, finalOnly: conclusion[0]}
			conclusion = conclusion[1:]
		}
	}
	for _, text := range conclusion {
		pending = append(pending, fragment{text: text})
	}
	return pending
}

func prioritizeConclusion(parts []fragment) []fragment {
	kept := parts[:0]
	for _, part := range parts {
		if !part.narration {
			if part.finalOnly != "" {
				part.text, part.finalOnly = part.finalOnly, ""
			}
			kept = append(kept, part)
		}
	}
	return kept
}

func addTruncationNotice(text string, chinese bool) string {
	notice := "\n\n[Reply shortened. Open this conversation in SlimeBot to read the full answer.]"
	if chinese {
		notice = "\n\n[回复已截断。请在 SlimeBot 中打开此会话查看完整答复。]"
	}
	runes := []rune(text)
	length := min(len(runes), replyLimit-utf8.RuneCountInString(notice))
	return strings.TrimSpace(string(runes[:length])) + notice
}

// Match explicit reply policy diagnostics by structured QQ error code or message text.
// A generic 429 can be an endpoint rate limit.
func passiveRefusal(rejected *platforms.PlatformResponseError) error {
	switch rejected.Code {
	case 40034005, 304103, 40034024:
		return errReplyExpired
	case 40034128:
		return errReplyQuota
	}
	switch rejected.Status {
	case 0, http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity, http.StatusTooManyRequests:
	default:
		return nil
	}
	message := strings.TrimRight(strings.ToLower(strings.TrimSpace(rejected.BodySnippet)), ".。")
	switch message {
	case "被动回复次数超限", "被动回复次数超过限制", "passive reply quota exceeded", "passive reply count limit exceeded":
		return errReplyQuota
	case "被动回复已过期", "msg_id has expired", "passive reply has expired":
		return errReplyExpired
	}
	return nil
}
