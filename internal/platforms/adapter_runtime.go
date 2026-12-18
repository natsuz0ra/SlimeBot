package platforms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"slimebot/internal/logging"
)

const noticeTimeout = 8 * time.Second

// AdapterRuntime owns one adapter generation's cancellation, dispatch slots and deduplication.
type AdapterRuntime struct {
	Deps     AdapterDeps
	Policy   AccessPolicy
	name     string
	dedup    *Deduplicator
	mu       sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc
	active   sync.WaitGroup
	done     chan struct{}
	turns    chan struct{}
	commands chan struct{}
	controls chan struct{}
	notices  chan struct{}
}

func NewAdapterRuntime(name, raw string, config any, deps AdapterDeps) (*AdapterRuntime, error) {
	if err := json.Unmarshal([]byte(raw), config); err != nil {
		return nil, PublicConnectionError("Invalid message platform configuration.")
	}
	policy, err := ParseAccessPolicy(raw)
	if err != nil {
		return nil, PublicConnectionError("Invalid message platform access policy.")
	}
	return &AdapterRuntime{
		Deps: deps, Policy: policy, name: name, dedup: NewDeduplicator(0, 0),
		turns: make(chan struct{}, 8), commands: make(chan struct{}, 8), controls: make(chan struct{}, 8), notices: make(chan struct{}, 2),
	}, nil
}

func (a *AdapterRuntime) Platform() string { return a.name }

func (a *AdapterRuntime) Start(ctx context.Context) error {
	return a.StartWorker(ctx, nil)
}

// StartWorker runs the transport for the lifetime of the adapter.
func (a *AdapterRuntime) StartWorker(ctx context.Context, run func(context.Context)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.ctx != nil {
		return PublicConnectionError("Message platform has already started.")
	}
	a.ctx, a.cancel = context.WithCancel(ctx)
	a.done = make(chan struct{})
	if run != nil {
		a.active.Add(1)
		go func() {
			defer a.active.Done()
			run(a.ctx)
		}()
	}
	go func() {
		<-a.ctx.Done()
		// Synchronize with launch so no jobs are added after waiting begins.
		a.mu.Lock()
		a.mu.Unlock()
		a.active.Wait()
		close(a.done)
	}()
	return nil
}

func (a *AdapterRuntime) Stop(ctx context.Context) error {
	a.mu.Lock()
	cancel, done := a.cancel, a.done
	a.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *AdapterRuntime) Connected(err error) {
	if a.Deps.ReportConnection != nil {
		a.Deps.ReportConnection(err)
	}
}

// Seen keys include the room because some providers issue IDs scoped to a room.
func (a *AdapterRuntime) Seen(chat, id string) bool {
	return id != "" && a.dedup.Seen(chat+"\x00"+id)
}

func (a *AdapterRuntime) launch(slots chan struct{}, job func(context.Context)) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx == nil || a.ctx.Err() != nil {
		return false
	}
	select {
	case slots <- struct{}{}:
	default:
		return false
	}
	a.active.Add(1)
	go func() {
		defer a.active.Done()
		defer func() { <-slots }()
		job(a.ctx)
	}()
	return true
}

// Dispatch accepts a normalized message and optionally loads attachments inside a turn slot.
func (a *AdapterRuntime) Dispatch(message InboundMessage, sender ContextualSender, prepare func(context.Context, *InboundMessage) error) {
	a.dispatch(message, sender, prepare, false)
}

// TryDispatch returns false when a durable source should keep the message
// pending and retry later because all turn slots are busy or shutdown began.
func (a *AdapterRuntime) TryDispatch(message InboundMessage, sender ContextualSender) bool {
	return a.dispatch(message, sender, nil, true)
}

func (a *AdapterRuntime) dispatch(message InboundMessage, sender ContextualSender, prepare func(context.Context, *InboundMessage) error, retry bool) bool {
	if a.Deps.Dispatcher == nil || message.ChatID == "" || message.SenderID == "" || !a.Policy.AllowsSender(message.SenderID) {
		return true
	}
	message.Platform = a.name
	message.ConfigID = a.Deps.ConfigID
	message.ShowToolProgress = a.Policy.ShowToolProgress
	a.Policy.SetCommandAccess(&message)
	if !retry && a.Seen(message.ChatID, message.MessageID) {
		return true
	}
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	if reply, handled := a.Deps.Dispatcher.prepareSecretReply(message, sender); handled {
		if reply != nil {
			a.launch(a.commands, func(ctx context.Context) {
				if err := reply(ctx); err != nil {
					logging.Warn("platform_secret_reply_failed", "platform", a.name, "err", err)
				}
			})
		}
		return true
	}
	if !a.Policy.Allows(message) {
		return true
	}
	slots := a.turns
	if _, approval := ApprovalCommand(message.Text); approval {
		slots = a.commands
	} else if IsControlCommand(message.Text) || a.Deps.Dispatcher.HasRunningTurn(message) {
		slots = a.controls
	}
	if a.launch(slots, func(ctx context.Context) {
		if retry && a.Seen(message.ChatID, message.MessageID) {
			return
		}
		if err := a.Deps.Dispatcher.HandleInboundPrepared(ctx, message, sender, prepare); err != nil {
			message.LogDispatchError(err)
			var handled interface{ SuppressDispatchNotice() }
			if ctx.Err() == nil && !errors.As(err, &handled) {
				a.notice(ctx, message, sender, a.Deps.Dispatcher.FormatDispatchError(ctx, err))
			}
		}
	}) {
		return true
	}
	if !retry {
		a.launch(a.notices, func(ctx context.Context) {
			a.notice(ctx, message, sender, a.Deps.Dispatcher.Translate(ctx, "系统繁忙，请稍后重试。", "System is busy. Please try again later."))
		})
	}
	return false
}

func (message InboundMessage) LogDispatchError(err error) {
	sessionID := message.SessionID
	var dispatchErr *platformDispatchError
	if errors.As(err, &dispatchErr) {
		sessionID = dispatchErr.sessionID
	}
	fields := []any{"platform", message.Platform, "chat_id", message.ChatID, "session_id", sessionID, "err", err}
	var rejection *PlatformResponseError
	if errors.As(err, &rejection) {
		fields = append(fields, "http_status", int(rejection.Status), "provider_code", rejection.Code, "provider_message", rejection.BodySnippet)
	}
	logging.Warn("platform_dispatch_failed", fields...)
}

// FormatDispatchError formats a sanitized, user-facing error notice for messaging platforms.
func (d *Dispatcher) FormatDispatchError(ctx context.Context, err error) string {
	detail := formatDispatchErrorDetail(err)
	if detail == "" {
		return d.Translate(ctx, "消息处理失败，请稍后重试。", "Failed to process the message. Please try again later.")
	}
	return d.Translate(ctx, "消息处理失败："+detail, "Failed to process the message: "+detail)
}

func formatDispatchErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	var rejection *PlatformResponseError
	if errors.As(err, &rejection) {
		var parts []string
		if rejection.Status != 0 {
			parts = append(parts, fmt.Sprintf("HTTP %d", int(rejection.Status)))
		}
		if rejection.Code != 0 {
			parts = append(parts, fmt.Sprintf("code %d", rejection.Code))
		}
		snippet := SanitizePlatformDiagnostic(rejection.BodySnippet)
		if snippet != "" {
			if len(parts) > 0 {
				return strings.Join(parts, ", ") + ": " + snippet
			}
			return snippet
		}
		if len(parts) > 0 {
			return strings.Join(parts, ", ")
		}
	}
	return SanitizePlatformDiagnostic(err.Error())
}

func (a *AdapterRuntime) notice(ctx context.Context, message InboundMessage, sender ContextualSender, text string) {
	if ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, noticeTimeout)
	defer cancel()
	_ = sender.SendTextWithContext(ctx, message.ChatID, text, message.Metadata)
}

// Approve runs independently of turn slots so a waiting turn can always be resumed.
func (a *AdapterRuntime) Approve(chat, sender, id, data string) {
	a.ApproveInThread(chat, "", sender, id, data)
}

func (a *AdapterRuntime) ApproveInThread(chat, thread, sender, id, data string) {
	if chat == "" || sender == "" || data == "" || a.Deps.Dispatcher == nil || !a.Policy.AllowsSender(sender) {
		return
	}
	if !a.Seen(chat, id) {
		_, _ = a.Deps.Dispatcher.HandleMessageApproval(InboundMessage{Platform: a.name, ConfigID: a.Deps.ConfigID, ChatID: chat, ThreadID: thread}, data)
	}
}

// Control schedules protocol acknowledgments independently of chat turns.
func (a *AdapterRuntime) Control(job func(context.Context)) {
	a.launch(a.commands, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, noticeTimeout)
		defer cancel()
		job(ctx)
	})
}

// AdapterSender supplies the plain and context-aware sender entry points.
type AdapterSender struct {
	Send        func(context.Context, string, string, map[string]string) error
	SendButtons func(context.Context, string, string, string, string, map[string]string) error
}

// ChunksOutboundText marks runtime adapters that format and split outgoing text.
func (a *AdapterRuntime) ChunksOutboundText() {}

func (s AdapterSender) SendText(chat, text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.SendTextWithContext(ctx, chat, text, nil)
}

func (s AdapterSender) SendTextWithContext(ctx context.Context, chat, text string, meta map[string]string) error {
	return s.Send(ctx, chat, text, meta)
}

func (s AdapterSender) SendApprovalKeyboard(chat, text, approve, reject string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.SendApprovalWithContext(ctx, chat, text, approve, reject, nil)
}

func (s AdapterSender) SendApprovalWithContext(ctx context.Context, chat, text, approve, reject string, meta map[string]string) error {
	if s.SendButtons != nil {
		return s.SendButtons(ctx, chat, text, approve, reject, meta)
	}
	return s.SendTextWithContext(ctx, chat, text+ApprovalText(ctx, "\n请回复 /approve 同意，或回复 /deny 拒绝。", "\nReply /approve to approve or /deny to reject."), meta)
}

func WebhookMethod(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, method := range methods {
		if r.Method == method {
			return true
		}
		w.Header().Add("Allow", method)
	}
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	return false
}
