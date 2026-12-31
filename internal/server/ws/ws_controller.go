package ws

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	"slimebot/internal/mcp"
	"slimebot/internal/sandbox"
	"strings"
	"sync"
	"time"

	chatsvc "slimebot/internal/services/chat"
	llmsvc "slimebot/internal/services/llm"
	plansvc "slimebot/internal/services/plan"
	settingssvc "slimebot/internal/services/settings"
	"slimebot/internal/services/terminal"
	"slimebot/internal/tools"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// Controller is the WebSocket handler: upgrades connections, splits read/write, serializes chat and tool approval.
type Controller struct {
	terminal         *terminal.Manager
	terminalSettings func(context.Context) (settingssvc.TerminalSettings, error)
	brokersMu        sync.Mutex
	sessionBrokers   map[string]*approvalBroker
	sessionCancelers sync.Map
	chatService      *chatsvc.ChatService
	planService      *plansvc.PlanService
	upgrader         websocket.Upgrader
}

// chatIncoming is the client WebSocket message shape.
type chatIncoming struct {
	dequeued        func()   `json:"-"`
	TurnID          string   `json:"turnId"`
	SubmissionID    string   `json:"submissionId"`
	Type            string   `json:"type"`           // Message type: chat, ping, tool_approve, etc.
	SessionID       string   `json:"sessionId"`      // Session ID
	MessageID       string   `json:"messageId"`      // Existing user message ID for edit-and-resend
	Content         string   `json:"content"`        // User input text
	DisplayContent  string   `json:"displayContent"` // Optional user-visible text when content is an internal prompt
	ModelID         string   `json:"modelId"`        // LLM config ID
	ACPAgentID      string   `json:"acpAgentId"`
	AttachmentIDs   []string `json:"attachmentIds"`   // Attachment IDs
	ToolCallID      string   `json:"toolCallId"`      // Tool call ID (for approval flow)
	Approved        *bool    `json:"approved"`        // Approval outcome
	Answers         string   `json:"answers"`         // JSON-encoded answers for ask_questions tool
	ThinkingLevel   string   `json:"thinkingLevel"`   // Reasoning effort preference
	PlanMode        bool     `json:"planMode"`        // Plan mode: LLM generates plan instead of executing
	PlanID          string   `json:"planId"`          // Plan ID (for approve/reject)
	SubagentModelID string   `json:"subagentModelId"` // User-selected subagent model override (empty = inherit)
}

type activeChatCanceler struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

func (a *activeChatCanceler) finish() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cancel = nil
}

func (a *activeChatCanceler) stop(notify func()) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel == nil {
		return false
	}
	notify()
	a.cancel()
	a.cancel = nil
	return true
}

func NewController(chatService *chatsvc.ChatService, planService *plansvc.PlanService) *Controller {
	w := &Controller{
		chatService:    chatService,
		planService:    planService,
		sessionBrokers: make(map[string]*approvalBroker),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				if origin == "" {
					return true
				}
				parsed, err := url.Parse(origin)
				if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
					return false
				}
				return parsed.Host == r.Host
			},
		},
	}
	if chatService != nil {
		chatService.SetBackgroundCallbacks(func(sessionID string, publish func(any) bool) (chatsvc.AgentCallbacks, func()) {
			broker, release := w.acquireBroker(sessionID)
			var first time.Time
			return w.buildCallbacks(publish, broker, sessionID, &first, time.Now), release
		})
	}

	return w

}

func (w *Controller) acquireBroker(sessionID string) (*approvalBroker, func()) {
	w.brokersMu.Lock()
	broker := w.sessionBrokers[sessionID]
	if broker == nil {
		broker = newApprovalBroker()
		w.sessionBrokers[sessionID] = broker
	}
	broker.refs++
	w.brokersMu.Unlock()
	return broker, func() {
		w.brokersMu.Lock()
		defer w.brokersMu.Unlock()
		broker.refs--
		if broker.refs == 0 {
			delete(w.sessionBrokers, sessionID)
		}
	}
}

type approvalBroker struct {
	refs     int // Guarded by Controller.brokersMu.
	mu       sync.Mutex
	channels map[string]approvalEntry
}

type approvalEntry struct {
	ch     chan chatsvc.ApprovalResponse
	secret bool
}

func newApprovalBroker() *approvalBroker {
	return &approvalBroker{channels: make(map[string]approvalEntry)}
}

func (b *approvalBroker) Register(toolCallID string) chan chatsvc.ApprovalResponse {
	return b.register(toolCallID, false)
}

func (b *approvalBroker) register(toolCallID string, secret bool) chan chatsvc.ApprovalResponse {
	b.mu.Lock()
	defer b.mu.Unlock()
	if existing := b.channels[toolCallID]; existing.ch != nil {
		return existing.ch
	}
	ch := make(chan chatsvc.ApprovalResponse, 1)
	b.channels[toolCallID] = approvalEntry{ch: ch, secret: secret}
	return ch
}

func (b *approvalBroker) resolve(toolCallID string, resp chatsvc.ApprovalResponse) {
	b.deliver(toolCallID, resp, false)
}

func (b *approvalBroker) deliver(toolCallID string, resp chatsvc.ApprovalResponse, secret bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry := b.channels[toolCallID]
	if entry.secret == secret {
		select {
		case entry.ch <- resp:
			return
		default:
		}
	}
	resp.Secrets.Clear()
}

func (b *approvalBroker) Remove(toolCallID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case resp := <-b.channels[toolCallID].ch:
		resp.Secrets.Clear()
	default:
	}
	delete(b.channels, toolCallID)
}

func (w *Controller) submitSecret(payload []byte, sessionID string, incoming chatIncoming) {
	if sessionID == "" || incoming.ToolCallID == "" || incoming.Approved == nil ||
		len(payload) > 2*tools.MaxSecretFields*tools.MaxSecretBytes {
		return
	}
	w.brokersMu.Lock()
	broker := w.sessionBrokers[sessionID]
	w.brokersMu.Unlock()
	if broker == nil {
		return
	}
	response := chatsvc.ApprovalResponse{ToolCallID: incoming.ToolCallID, Approved: *incoming.Approved}
	if response.Approved {
		// JSON decodes base64 directly into mutable byte slices, never strings.
		var submission struct {
			Secrets tools.SecretPayload `json:"secrets"`
		}
		if err := json.Unmarshal(payload, &submission); err != nil {
			submission.Secrets.Clear()
			return
		}
		response.Secrets = submission.Secrets
	}
	broker.deliver(incoming.ToolCallID, response, true)
}

func watchedControlSession(requested, watched string) string {
	if requested == "" || requested == watched {
		return watched
	}
	return ""
}

func (w *Controller) stopSession(sessionID string) {
	if value, ok := w.sessionCancelers.Load(sessionID); ok {
		if value.(*activeChatCanceler).stop(func() {
			w.chatService.PublishSessionEvent(sessionID, wsStopping{wsSessionEvent{"stopping", sessionID}})
		}) {
			w.chatService.CancelBackground(sessionID)
			return
		}
	}
	w.chatService.StopBackground(sessionID)
}

type runOptions struct {
	approval string
	sandbox  sandbox.Mode
}

// Run uses the existing authenticated chat stream with connection-scoped
// overrides. A disconnected headless client must not leave a turn waiting.
func (w *Controller) Run(wr http.ResponseWriter, req *http.Request) {
	opts := runOptions{sandbox: sandbox.Mode(req.URL.Query().Get("sandbox"))}
	switch req.URL.Query().Get("approval") {
	case "auto":
		opts.approval = constants.ApprovalModeAuto
	case "ask":
		opts.approval = constants.ApprovalModeStandard
	case "read-only":
		opts.approval = constants.ApprovalModeStandard
		opts.sandbox = sandbox.ModeReadOnly
	case "":
	default:
		http.Error(wr, "invalid approval mode", http.StatusBadRequest)
		return
	}
	switch opts.sandbox {
	case "", sandbox.ModeReadOnly, sandbox.ModeWorkspaceWrite, sandbox.ModeDangerFullAccess:
	default:
		http.Error(wr, "invalid sandbox mode", http.StatusBadRequest)
		return
	}
	w.Chat(wr, req.WithContext(context.WithValue(req.Context(), runOptions{}, opts)))
}

// Chat handles a WebSocket: upgrades HTTP, starts read/write loops and chat loop.
func (w *Controller) Chat(wr http.ResponseWriter, req *http.Request) {
	conn, err := w.upgrader.Upgrade(wr, req, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	sessionCtx, cancel := context.WithCancel(req.Context())
	closeSession := func() {
		cancel()
		_ = conn.Close()
	}
	defer closeSession()

	writeCh := make(chan any, constants.WSWriteChannelBuf)
	chatCh := make(chan chatIncoming, constants.WSChatChannelBuf)

	enqueue := func(payload any) bool {
		select {
		case <-sessionCtx.Done():
			return false
		case writeCh <- payload:
			return true
		}
	}

	var watchMu sync.Mutex
	var watched string
	var stopWatch context.CancelFunc
	watch := func(sessionID string) {
		watchMu.Lock()
		defer watchMu.Unlock()
		if sessionID == watched {
			return
		}
		if stopWatch != nil {
			stopWatch()
		}
		watched = sessionID
		if sessionID == "" {
			return
		}
		ctx, stop := context.WithCancel(sessionCtx)
		stopWatch = stop
		events, unsubscribe := w.chatService.SubscribeSessionEvents(sessionID)
		go func() {
			defer unsubscribe()
			for {
				select {
				case <-ctx.Done():
					return
				case event, ok := <-events:
					if !ok {
						if ctx.Err() == nil {
							closeSession()
						}
						return
					}
					if ctx.Err() != nil {
						return
					}
					if !enqueue(event) {
						return
					}
				}
			}
		}()
	}
	currentSession := func() string { watchMu.Lock(); defer watchMu.Unlock(); return watched }
	w.startWriteLoop(sessionCtx, closeSession, conn, writeCh)
	w.startReadLoop(sessionCtx, closeSession, conn, enqueue, chatCh, watch, currentSession)
	w.runChatLoop(sessionCtx, enqueue, chatCh, watch)
	closeSession()
	for incoming := range chatCh {
		if incoming.dequeued != nil {
			incoming.dequeued()
		}
	}
}

// startWriteLoop runs a dedicated writer goroutine for ordered WebSocket sends.
func (w *Controller) startWriteLoop(
	sessionCtx context.Context,
	cancelSession context.CancelFunc,
	conn *websocket.Conn,
	writeCh <-chan any,
) {
	go func() {
		for {
			select {
			case <-sessionCtx.Done():
				return
			case payload := <-writeCh:
				if err := writePayload(conn, payload); err != nil {
					cancelSession()
					return
				}
			}
		}
	}()
}

// startReadLoop parses client messages and routes to chat queue or approval broker.
func (w *Controller) startReadLoop(
	sessionCtx context.Context,
	cancelSession context.CancelFunc,
	conn *websocket.Conn,
	enqueue func(any) bool,
	chatCh chan<- chatIncoming,
	watch func(string),
	currentSession func() string,
) {
	// Read goroutine parses and routes; chat runs serially in the main loop.
	go func() {
		defer close(chatCh)
		for {
			_, payload, err := conn.ReadMessage()
			if err != nil {
				cancelSession()
				return
			}

			var incoming chatIncoming
			if err := json.Unmarshal(payload, &incoming); err != nil {
				clear(payload)
				if !enqueue(wsError{Type: "error", Error: "Invalid message format."}) {
					cancelSession()
					return
				}
				continue
			}
			if incoming.Type == "secret_submit" {
				w.submitSecret(payload, watchedControlSession(strings.TrimSpace(incoming.SessionID), currentSession()), incoming)
				clear(payload)
				continue
			}
			clear(payload)

			if incoming.Type == "chat" || incoming.Type == "chat_edit" {
				incoming.ThinkingLevel = llmsvc.NormalizeThinkingLevel(incoming.ThinkingLevel)
				if incoming.ThinkingLevel == "" {
					incoming.ThinkingLevel = llmsvc.ThinkingLevelOff
				}
			}
			incoming.SessionID = strings.TrimSpace(incoming.SessionID)
			switch incoming.Type {
			case "watch_session":
				watch(incoming.SessionID)
				continue
			case "background_cancel":
				w.chatService.CancelBackground(strings.TrimSpace(incoming.SessionID))
				continue

			case "ping":
				if !enqueue(wsPong{Type: "pong"}) {
					cancelSession()
					return
				}
			case "tool_approve":
				if incoming.ToolCallID != "" && incoming.Approved != nil {
					response := chatsvc.ApprovalResponse{ToolCallID: incoming.ToolCallID, Approved: *incoming.Approved, Answers: incoming.Answers}
					if sessionID := watchedControlSession(incoming.SessionID, currentSession()); sessionID != "" {
						w.brokersMu.Lock()
						broker := w.sessionBrokers[sessionID]
						w.brokersMu.Unlock()
						if broker != nil {
							broker.resolve(incoming.ToolCallID, response)
						}
					}
				}
			case "steer":
				accepted, err := w.chatService.Steer(sessionCtx, strings.TrimSpace(incoming.SessionID), incoming.TurnID, incoming.SubmissionID, incoming.Content)
				if err != nil {
					_ = enqueue(wsSteerRejected{wsSessionEvent: wsSessionEvent{"steer_rejected", incoming.SessionID}, SubmissionID: incoming.SubmissionID, Content: incoming.Content, Error: err.Error()})
					continue
				}
				w.chatService.PublishSessionEvent(incoming.SessionID, wsSteerAccepted{wsSessionEvent: wsSessionEvent{"steer_accepted", incoming.SessionID}, Change: accepted})
			case "stop":
				if sessionID := watchedControlSession(incoming.SessionID, currentSession()); sessionID != "" {
					w.stopSession(sessionID)
				}
			case "plan_approve", "plan_reject", "plan_modify":
				sessionID := watchedControlSession(incoming.SessionID, currentSession())
				if sessionID == "" || w.planService == nil {
					continue
				}
				status := constants.PlanStatusRejected
				if incoming.Type == "plan_approve" {
					status = constants.PlanStatusApproved
				}
				plan, err := w.planService.ResolvePendingPlan(incoming.PlanID, sessionID, status)
				if err != nil {
					_ = enqueue(wsError{Type: "error", SessionID: new(sessionID), Error: err.Error(), RequestRejected: true})
					continue
				}
				w.chatService.PublishSessionEvent(sessionID, wsPlanStatus{wsSessionEvent{"plan_status", sessionID}, plan.ID, plan.Status})
				if incoming.Type == "plan_reject" {
					continue
				}
				if incoming.Type == "plan_approve" {
					incoming.Content = "Execute the following approved plan:\n\n" + plan.Content
				}
				incoming.PlanMode = incoming.Type == "plan_modify"
				incoming.Type = "chat"
				incoming.SessionID = sessionID
				fallthrough
			case "chat", "":
				if strings.TrimSpace(incoming.Content) == "" && len(incoming.AttachmentIDs) == 0 {
					continue
				}
				incoming.dequeued = w.chatService.QueueForeground(incoming.SessionID)
				select {
				case <-sessionCtx.Done():
					incoming.dequeued()
					return
				case chatCh <- incoming:
				}
			case "chat_edit":
				if strings.TrimSpace(incoming.Content) == "" || strings.TrimSpace(incoming.MessageID) == "" {
					continue
				}
				select {
				case <-sessionCtx.Done():
					return
				case chatCh <- incoming:
				}
			default:
				if !enqueue(wsError{Type: "error", Error: "Unsupported message type."}) {
					cancelSession()
					return
				}
			}
		}
	}()
}

// runChatLoop consumes chat messages serially to avoid per-connection races.
func (w *Controller) runChatLoop(
	sessionCtx context.Context,
	enqueue func(any) bool,
	chatCh <-chan chatIncoming,
	watch func(string),
) {
	for {
		select {
		case <-sessionCtx.Done():
			return
		case incoming, ok := <-chatCh:
			if !ok {
				return
			}
			if sessionCtx.Err() != nil {
				if incoming.dequeued != nil {
					incoming.dequeued()
				}
				return
			}
			if !w.handleChatIncoming(sessionCtx, enqueue, watch, incoming) {
				return
			}
		}
	}
}

// handleChatIncoming handles one chat request and streams output plus completion events.
func (w *Controller) handleChatIncoming(
	sessionCtx context.Context,
	enqueue func(any) bool,
	watch func(string),
	incoming chatIncoming,
) bool {
	if incoming.dequeued != nil {
		defer incoming.dequeued()
	}
	receivedAt := time.Now()
	sessionID := strings.TrimSpace(incoming.SessionID)
	if sessionID == "" {
		return enqueue(wsError{Type: "error", SessionID: new(""), Error: "sessionId is required"})
	}
	if incoming.Type == "chat_edit" && constants.IsMessagePlatformSessionID(sessionID) {
		return enqueue(wsError{Type: "error", SessionID: new(sessionID), Error: "Message platform session messages cannot be edited."})
	}

	session, err := w.chatService.EnsureSession(sessionCtx, sessionID)
	if err != nil {
		return enqueue(wsError{Type: "error", SessionID: new(sessionID), Error: err.Error()})
	}
	if !enqueue(wsSession{wsSessionEvent{"session", session.ID}}) {
		return false
	}

	watch(session.ID)
	rejectBusyTurn := func() bool {
		return enqueue(wsError{
			Type: "error", SessionID: new(session.ID), Error: chatsvc.ErrTurnBusy.Error(),
			RequestRejected: true, SubmissionID: incoming.SubmissionID,
		})
	}

	startSentAt := time.Now()
	var firstChunkSentAt time.Time
	requestID := uuid.NewString()
	opts, headless := sessionCtx.Value(runOptions{}).(runOptions)
	parent := context.WithoutCancel(sessionCtx)
	if headless {
		parent = sessionCtx
	}
	chatCtx, cancel := context.WithCancel(parent)
	delivered := make(chan struct{})
	defer close(delivered)
	chatCtx = chatsvc.WithTurnDelivery(chatCtx, delivered)

	defer cancel()
	active := &activeChatCanceler{cancel: cancel}
	if _, loaded := w.sessionCancelers.LoadOrStore(session.ID, active); loaded {
		return rejectBusyTurn()
	}
	defer w.sessionCancelers.CompareAndDelete(session.ID, active)
	broker, releaseBroker := w.acquireBroker(session.ID)
	defer releaseBroker()
	publish := func(payload any) bool {
		return w.chatService.PublishSessionEvent(session.ID, payload)
	}
	callbacks := w.buildCallbacks(publish, broker, session.ID, &firstChunkSentAt, time.Now)
	callbacks.OnUserMessage = func(msg domain.Message) error {
		publish(buildUserMessagePayload(msg, incoming.SubmissionID))
		return nil
	}
	callbacks.OnTurnStarted = func(turnID string) error {
		if incoming.dequeued != nil {
			incoming.dequeued()
		}
		startedAt := receivedAt
		if incoming.Type == "chat_edit" {
			startedAt = time.Now()
		}
		startSentAt = time.Now()
		publish(buildChatStartPayload(session.ID, turnID, startedAt))
		return nil
	}

	if agentID := strings.TrimSpace(incoming.ACPAgentID); agentID != "" {
		incoming.ModelID = "acp:" + agentID
	}
	request := chatsvc.ChatTurnRequest{
		SessionID: session.ID, RequestID: requestID, ReceivedAt: receivedAt,
		ApprovalModeOverride: opts.approval, SandboxModeOverride: opts.sandbox,
		Content: incoming.Content, DisplayContent: incoming.DisplayContent, ModelID: incoming.ModelID,
		AttachmentIDs: incoming.AttachmentIDs, ThinkingLevel: incoming.ThinkingLevel, PlanMode: incoming.PlanMode,
		SubagentModelID: incoming.SubagentModelID,
	}
	if incoming.Type == "chat_edit" {
		request.EditMessageID = incoming.MessageID
		callbacks.OnMessageEdited = func(messageID, content string, createdAt time.Time) error {
			publish(buildMessageEditedPayload(session.ID, messageID, content, createdAt))
			return nil
		}
	}
	streamResult, err := w.chatService.RunTurn(chatCtx, request, callbacks)
	active.finish()
	cancel()
	if errors.Is(err, chatsvc.ErrTurnBusy) {
		return rejectBusyTurn()
	}
	if err != nil {
		return publish(wsError{Type: "error", SessionID: new(session.ID), Error: err.Error()})
	}
	if streamResult.PushFailed || streamResult.ExecutionError != "" {
		if !publish(wsError{Type: "error", SessionID: new(session.ID), Error: "Streaming interrupted, but the message has been saved."}) {
			return false
		}
	}
	doneSentAt := time.Now()
	if !publish(buildChatDonePayload(session.ID, streamResult, receivedAt, doneSentAt)) {
		return false
	}
	var usageEvents []any
	if strings.TrimSpace(incoming.ModelID) != "" {
		usageCtx, cancelUsage := context.WithTimeout(context.WithoutCancel(sessionCtx), 30*time.Second)
		usage, compactedNow, usageErr := w.chatService.GetContextUsageDetailed(usageCtx, session.ID, incoming.ModelID)
		cancelUsage()
		if usageErr != nil {
			logging.Warn("ws_context_usage_refresh_failed", "session", session.ID, "error", usageErr)
		} else {
			usageEvents = buildPostDoneContextUsagePayloads(session.ID, usage, compactedNow)
		}
	}
	for _, payload := range usageEvents {
		if !publish(payload) {
			return false
		}
	}

	startToFirstChunkMs := int64(-1)
	firstChunkToDoneMs := int64(-1)
	if !firstChunkSentAt.IsZero() {
		startToFirstChunkMs = firstChunkSentAt.Sub(startSentAt).Milliseconds()
		firstChunkToDoneMs = doneSentAt.Sub(firstChunkSentAt).Milliseconds()
	}
	logging.Info("ws_chat_timing",
		"session", session.ID,
		"receive_to_start_ms", startSentAt.Sub(receivedAt).Milliseconds(),
		"start_to_first_chunk_ms", startToFirstChunkMs,
		"first_chunk_to_done_ms", firstChunkToDoneMs,
		"total_ms", doneSentAt.Sub(receivedAt).Milliseconds(),
	)
	return true
}

// buildCallbacks maps chat service callbacks to the WebSocket wire contract.
func (w *Controller) buildCallbacks(
	enqueue func(any) bool,
	broker *approvalBroker,
	sessionID string,
	firstChunkSentAt *time.Time,
	now func() time.Time,
) chatsvc.AgentCallbacks {
	emit := func(payload any) error {
		if !enqueue(payload) {
			return context.Canceled
		}
		return nil
	}
	stamp := func() string { return now().Format(time.RFC3339Nano) }
	var firstOutput sync.Once
	markFirstOutput := func(chunk string) {
		if chunk != "" {
			firstOutput.Do(func() { *firstChunkSentAt = now() })
		}
	}
	return chatsvc.AgentCallbacks{
		OnPrivacy: func(summary llmsvc.PrivacySummary) error {
			return emit(wsPrivacy{wsSessionEvent{"privacy", sessionID}, summary})
		},
		OnChunk: func(chunk string) error {
			markFirstOutput(chunk)
			return emit(&wsOutChunk{wsSessionEvent{"chunk", sessionID}, chunk})
		},
		OnMCPWarning: func(warnings []mcp.LoadWarning) error {
			return emit(wsMCPWarning{wsSessionEvent: wsSessionEvent{"mcp_warning", sessionID}, Warnings: warnings})
		},
		OnModelRetry: func(event chatsvc.ModelRetryEvent) error {
			return emit(wsModelRetry{
				wsSessionEvent: wsSessionEvent{"model_retry", sessionID}, AgentEventMeta: event.Meta,
				Attempt: event.Attempt, MaxAttempts: event.MaxAttempts, DelayMs: event.DelayMs,
				Reason: event.Reason, StatusCode: event.StatusCode, NextRetryAt: event.NextRetryAt,
				ModelRetryRollback: event.ModelRetryRollback,
			})
		},
		OnSteeringApplied: func(change chatsvc.SteeringMessage) error {
			return emit(wsSteerAccepted{wsSessionEvent{"steer_applied", sessionID}, change})
		},
		OnContextUsage: func(usage chatsvc.ContextUsage) error {
			return emit(buildContextUsagePayload(sessionID, usage))
		},
		OnContextCompacted: func(usage chatsvc.ContextUsage) error {
			return emit(buildContextCompactedPayload(sessionID, usage))
		},
		OnThinkingStart: func(meta chatsvc.ThinkingEventMeta) error {
			return emit(wsThinkingStart{wsSessionEvent{"thinking_start", sessionID}, chatsvc.AgentEventMeta(meta), stamp()})
		},
		OnThinkingChunk: func(chunk string, meta chatsvc.ThinkingEventMeta) error {
			if meta.ParentToolCallID == "" && meta.SubagentRunID == "" {
				markFirstOutput(chunk)
			}
			return emit(wsThinkingChunk{wsSessionEvent{"thinking_chunk", sessionID}, chatsvc.AgentEventMeta(meta), chunk, stamp()})
		},
		OnThinkingDone: func(meta chatsvc.ThinkingEventMeta) error {
			return emit(wsThinkingDone{wsSessionEvent{"thinking_done", sessionID}, chatsvc.AgentEventMeta(meta), stamp()})
		},
		OnTodoUpdate: func(update chatsvc.TodoUpdate) error {
			return emit(buildTodoUpdatePayload(sessionID, update, now()))
		},
		OnToolCallStart: func(req chatsvc.ApprovalRequest) error {
			if req.RequiresApproval {
				broker.register(req.ToolCallID, req.ToolName == constants.RequestSecretTool)
			}
			return emit(wsToolCallStart{
				wsSessionEvent: wsSessionEvent{"tool_call_start", sessionID},
				wsToolApproval: toolApproval(req),
				Preamble:       req.Preamble, StartedAt: stamp(),
			})
		},
		OnToolApprovalReview: func(event chatsvc.ApprovalReviewEvent) error {
			return emit(wsToolCallReview{
				wsSessionEvent: wsSessionEvent{"tool_call_review", sessionID},
				wsToolReview: wsToolReview{
					wsToolIdentity: wsToolIdentity{
						ToolCallID: event.ToolCallID, ToolName: event.ToolName, Command: event.Command,
						AgentEventMeta: chatsvc.AgentEventMeta{
							ParentToolCallID: event.ParentToolCallID, SubagentRunID: event.SubagentRunID,
							TeamRunID: event.TeamRunID, MemberRunID: event.MemberRunID,
						},
					},
					ReviewStatus: event.ReviewStatus, ReviewRisk: event.ReviewRisk, ReviewReason: event.ReviewReason,
				},
				ReviewedAt: stamp(),
			})
		},
		OnToolApprovalRequired: func(req chatsvc.ApprovalRequest) error {
			if req.RequiresApproval {
				broker.Register(req.ToolCallID)
			}
			return emit(wsToolApprovalRequired{
				wsSessionEvent: wsSessionEvent{"tool_call_approval_required", sessionID},
				wsToolApproval: toolApproval(req), RequiredAt: stamp(),
			})
		},
		WaitApproval: func(ctx context.Context, toolCallID string) (*chatsvc.ApprovalResponse, error) {
			ch := broker.Register(toolCallID)
			defer broker.Remove(toolCallID)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case resp := <-ch:
				return &resp, nil
			}
		},
		OnToolCallResult: func(result chatsvc.ToolCallResult) error {
			broker.Remove(result.ToolCallID)
			return emit(wsToolCallResult{
				wsSessionEvent: wsSessionEvent{"tool_call_result", sessionID},
				wsToolIdentity: wsToolIdentity{
					ToolCallID: result.ToolCallID, ToolName: result.ToolName, Command: result.Command,
					AgentEventMeta: chatsvc.AgentEventMeta{
						ParentToolCallID: result.ParentToolCallID, SubagentRunID: result.SubagentRunID,
						TeamRunID: result.TeamRunID, MemberRunID: result.MemberRunID,
					},
				},
				RequiresApproval: result.RequiresApproval, Status: result.Status, Output: result.Output,
				Error: result.Error, Metadata: result.Metadata, FinishedAt: stamp(),
			})
		},
		OnTeamStart: func(run domain.TeamRun) error { return emit(buildTeamStartPayload(run)) },
		OnTeamMemberQueued: func(member domain.TeamMemberRun) error {
			return emit(buildTeamMemberQueuedPayload(sessionID, member))
		},
		OnTeamDone: func(run domain.TeamRun) error { return emit(buildTeamDonePayload(run)) },
		OnSubagentStart: func(meta chatsvc.AgentEventMeta, title, task string) error {
			return emit(buildSubagentStartPayload(sessionID, meta, title, task))
		},
		OnSubagentChunk: func(meta chatsvc.AgentEventMeta, chunk string) error {
			return emit(wsSubagentChunk{wsSessionEvent{"subagent_chunk", sessionID}, subagentIdentity(meta), chunk})
		},
		OnSubagentDone: func(meta chatsvc.AgentEventMeta, runErr error) error {
			event := wsSubagentDone{wsSessionEvent: wsSessionEvent{"subagent_done", sessionID}, wsSubagentIdentity: subagentIdentity(meta)}
			if runErr != nil {
				event.Error = new(runErr.Error())
			}
			return emit(event)
		},
		OnPlanStart: func() error {
			return emit(wsPlanStart{wsSessionEvent{"plan_start", sessionID}})
		},
		OnPlanChunk: func(chunk string) error {
			markFirstOutput(chunk)
			return emit(wsPlanChunk{wsSessionEvent{"plan_chunk", sessionID}, chunk})
		},
		OnPlanBody: func(planBody string) error {
			return emit(wsPlanBody{wsSessionEvent{"plan_body", sessionID}, planBody})
		},
		OnTitleGenerated: func(titleSessionID, title string) {
			enqueue(wsSessionTitle{wsSessionEvent{"session_title", titleSessionID}, title})
		},
		OnPromptSuggestion: func(suggestionSessionID, suggestion string) {
			enqueue(wsPromptSuggestion{wsSessionEvent{"prompt_suggestion", suggestionSessionID}, suggestion})
		},
	}
}

func writePayload(conn *websocket.Conn, payload any) error {
	if event, ok := payload.(json.RawMessage); ok {
		return conn.WriteMessage(websocket.TextMessage, event)
	}
	return conn.WriteJSON(payload)
}
