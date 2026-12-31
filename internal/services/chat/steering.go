package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"slimebot/internal/domain"
)

var ErrTurnBusy = errors.New("a turn is already running for this session")
var ErrStaleTurn = errors.New("the target turn has ended or is no longer accepting changes")

type SteeringMessage struct {
	SubmissionID string    `json:"submissionId"`
	MessageID    string    `json:"messageId"`
	TurnID       string    `json:"turnId"`
	Content      string    `json:"content"`
	CreatedAt    time.Time `json:"createdAt"`
	messageSeq   int64
}

type turnInbox struct {
	mu                sync.Mutex
	id                string
	closed            bool
	ready             bool
	pending           []SteeringMessage
	pendingBackground []backgroundWake
	accepted          map[string]SteeringMessage
	changed           chan struct{}
	backgroundChanged chan struct{}
	finished          bool
	delivered         <-chan struct{}
	done              chan struct{}
}
type turnInboxKey struct{}

func (s *ChatService) beginTurn(ctx context.Context, sessionID, requestID string) (context.Context, func(), error) {
	release, err := s.acquireTurnWithContext(ctx, sessionID)
	if err != nil {
		return ctx, nil, err
	}
	delivered, _ := ctx.Value(deliveryKey{}).(<-chan struct{})
	inbox := &turnInbox{delivered: delivered, id: requestID, accepted: map[string]SteeringMessage{}, changed: make(chan struct{}), done: make(chan struct{})}
	for {
		previous, loaded := s.turnInboxes.LoadOrStore(sessionID, inbox)
		if !loaded {
			break
		}
		old := previous.(*turnInbox)
		select {
		case <-old.done:
			if old.delivered != nil {
				select {
				case <-old.delivered:
				default:
					release()
					return ctx, nil, ErrTurnBusy
				}
			}
			s.turnInboxes.CompareAndDelete(sessionID, old)
		default:
			release()
			return ctx, nil, ErrTurnBusy
		}
	}
	stop := func() {}
	if s.lifetime != nil {
		turnCtx, cancel := context.WithCancel(ctx)
		stopLifetime := context.AfterFunc(s.lifetime, cancel)
		if s.lifetime.Err() != nil {
			cancel()
		}
		stop = func() { stopLifetime(); cancel() }
		ctx = turnCtx
	}
	return context.WithValue(ctx, turnInboxKey{}, inbox), func() {
		stop()
		inbox.mu.Lock()
		if inbox.finished {
			inbox.mu.Unlock()
			return
		}
		inbox.finished = true
		inbox.closed = true
		unconsumed := inbox.pendingBackground
		inbox.pendingBackground = nil
		release()
		close(inbox.done)
		inbox.mu.Unlock()
		if len(unconsumed) > 0 {
			s.requeueBackgroundWakes(sessionID, unconsumed)
		}
		remove := func() { s.turnInboxes.CompareAndDelete(sessionID, inbox) }
		if inbox.delivered == nil {
			remove()
		} else {
			go func() { <-inbox.delivered; remove() }()
		}

	}, nil
}

// CancelActiveTurns ends turns detached from a client connection during shutdown.
func (s *ChatService) CancelActiveTurns() {
	if s.stopTurns != nil {
		s.stopTurns()
	}
}

// Steer durably accepts a text message for exactly one active turn. Submission
// IDs make retries idempotent; an old turn can never steer a replacement turn.
func (s *ChatService) Steer(ctx context.Context, sessionID, turnID, submissionID, content string) (SteeringMessage, error) {
	content = strings.TrimSpace(content)
	if sessionID == "" || turnID == "" || submissionID == "" || len(submissionID) > 128 || content == "" || len(content) > 64<<10 || !utf8.ValidString(content) {
		return SteeringMessage{}, errors.New("a session, active turn, submission ID and text (up to 64 KiB) are required")
	}
	value, ok := s.turnInboxes.Load(sessionID)
	if !ok {
		return SteeringMessage{}, ErrStaleTurn
	}
	inbox := value.(*turnInbox)
	inbox.mu.Lock()
	defer inbox.mu.Unlock()
	if inbox.id != turnID {
		return SteeringMessage{}, ErrStaleTurn
	}
	if previous, ok := inbox.accepted[submissionID]; ok {
		if previous.Content != content {
			return SteeringMessage{}, errors.New("submission ID was already used for different text")
		}
		return previous, nil
	}
	if inbox.closed || !inbox.ready {
		return SteeringMessage{}, ErrStaleTurn
	}
	if len(inbox.accepted) >= 64 {
		return SteeringMessage{}, errors.New("too many changes for one turn")
	}
	now := time.Now()
	message, err := s.store.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: sessionID, Role: "user", Content: content, CreatedAt: now, IsSteering: true,
	})
	if err != nil {
		return SteeringMessage{}, err
	}
	accepted := SteeringMessage{SubmissionID: submissionID, MessageID: message.ID, TurnID: turnID, Content: content, CreatedAt: now, messageSeq: message.Seq}
	if len(inbox.pending) == 0 {
		close(inbox.changed)
	}
	inbox.pending = append(inbox.pending, accepted)
	inbox.accepted[submissionID] = accepted
	return accepted, nil
}

func (i *turnInbox) open() { i.mu.Lock(); i.ready = true; i.mu.Unlock() }

func (i *turnInbox) hasPending() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.pending) > 0
}

func (i *turnInbox) enqueueBackground(wake backgroundWake) bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || !i.ready {
		return false
	}
	i.pendingBackground = append(i.pendingBackground, wake)
	if i.backgroundChanged != nil {
		close(i.backgroundChanged)
		i.backgroundChanged = nil
	}
	return true
}

// An idle wait must not consume inputs or cancel an approval when another
// background command finishes. The loop drains both queues on its next step.
func (i *turnInbox) waitForProgress(ctx context.Context, done <-chan struct{}, limit time.Duration) {
	i.mu.Lock()
	if i.closed || !i.ready || len(i.pending) > 0 || len(i.pendingBackground) > 0 {
		i.mu.Unlock()
		return
	}
	if i.backgroundChanged == nil {
		i.backgroundChanged = make(chan struct{})
	}
	changed, background := i.changed, i.backgroundChanged
	i.mu.Unlock()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-changed:
	case <-background:
	case <-done:
	case <-timer.C:
	}
}

func (i *turnInbox) removeBackground(taskID string) bool {
	if i == nil || taskID == "" {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if len(i.pendingBackground) == 0 {
		return false
	}
	removed := false
	filtered := i.pendingBackground[:0]
	for _, wake := range i.pendingBackground {
		if wake.taskID == taskID {
			removed = true
			continue
		}
		filtered = append(filtered, wake)
	}
	if len(filtered) == 0 {
		i.pendingBackground = nil
	} else {
		i.pendingBackground = filtered
	}
	return removed
}

func (i *turnInbox) clearBackground() {
	if i == nil {
		return
	}
	i.mu.Lock()
	i.pendingBackground = nil
	i.mu.Unlock()
}

// seal and acceptance share the same lock: every acknowledged message or
// background completion is either consumed by the loop or handled on exit.
func (i *turnInbox) drainTurnInputs(seal bool) ([]SteeringMessage, []backgroundWake) {
	if i == nil {
		return nil, nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	items := i.pending
	i.pending = nil
	wakes := i.pendingBackground
	i.pendingBackground = nil
	if len(items) > 0 {
		i.changed = make(chan struct{})
	}
	if len(items) == 0 && len(wakes) == 0 && seal {
		i.closed = true
	}
	return items, wakes
}

func (i *turnInbox) drain(seal bool) []SteeringMessage {
	items, _ := i.drainTurnInputs(seal)
	return items
}

func (i *turnInbox) approvalContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	i.mu.Lock()
	changed := i.changed
	i.mu.Unlock()
	go func() {
		select {
		case <-changed:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
