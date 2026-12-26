package platforms

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	chatsvc "slimebot/internal/services/chat"

	"github.com/google/uuid"
)

const approvalCommandMaxRunes = 160

var finalMarkerRegex = regexp.MustCompile(`(?s)\n?<!-- (?:TOOL_CALL:.+?|THINKING:.+?|STEERING:.+?|PLAN_START|PLAN_END) -->\n?`)
var toolCallMarkerRegex = regexp.MustCompile(`<!-- TOOL_CALL:[^\r\n]+? -->`)

// Dispatcher resolves the session and model for inbound platform turns.
type Dispatcher struct {
	languageReader func(context.Context) string
	chat           platformChatService
	approvals      legacyApprovalBroker
	sessions       domain.PlatformSessionStore
	models         platformModelCatalog
	skills         platformSkillCatalog
	usage          platformUsageReader
	homeChannel    func(ctx context.Context, platform, configID string, update *string) (string, error)
	stopWork       func(string)
	mu             sync.Mutex
	running        map[string]*platformRunningTurn
	choices        map[string]commandChoice
	secrets        secretBroker
}

type platformRunningTurn struct {
	cancel    context.CancelFunc
	sessionID string
	steerable bool
}

type platformChatService interface {
	EnsureMessagePlatformSession(ctx context.Context, platform string) (*domain.Session, error)
	ResolvePlatformModel(ctx context.Context) (string, error)
	ResolvePlatformRuntimeSettings(ctx context.Context) (string, string, error)
	RunTurn(ctx context.Context, req chatsvc.ChatTurnRequest, callbacks chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error)
}

type platformSessionChat interface {
	platformChatService
	StopPlatformWork(string)
}

type platformDispatchError struct {
	sessionID string
	err       error
}

func (e *platformDispatchError) Error() string { return e.err.Error() }
func (e *platformDispatchError) Unwrap() error { return e.err }

func NewDispatcher(chat platformChatService, approvals legacyApprovalBroker) *Dispatcher {
	return &Dispatcher{
		chat:      chat,
		approvals: approvals,
	}
}

func NewSessionDispatcher(chat platformSessionChat, approvals ApprovalBroker, sessions domain.PlatformSessionStore, models platformModelCatalog, skills platformSkillCatalog) *Dispatcher {
	d := NewDispatcher(chat, approvals)
	d.sessions, d.models, d.skills, d.stopWork = sessions, models, skills, chat.StopPlatformWork
	d.running = make(map[string]*platformRunningTurn)
	d.choices = make(map[string]commandChoice)
	return d
}

// HasRunningTurn reports whether the message's conversation already has an active turn.
func (d *Dispatcher) HasRunningTurn(message InboundMessage) bool {
	if d == nil {
		return false
	}
	if spec, _ := findPlatformSpec(message.Platform); spec.ID != "" {
		message.Platform = spec.ID
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.running != nil && d.running[message.conversationKey()] != nil
}

func (d *Dispatcher) SetUsageReader(usage platformUsageReader) {
	d.usage = usage
}

// SetHomeChannelHandler installs a config read (nil update) or write callback.
func (d *Dispatcher) SetHomeChannelHandler(handler func(ctx context.Context, platform, configID string, update *string) (string, error)) {
	d.homeChannel = handler
}

// HandleInbound is the main platform entry:
// 1) validate inbound payload and resolve chat/session/model;
// 2) wire AgentCallbacks for tool start, approval wait, and tool results;
// 3) send intermediate updates and the final reply back to the platform.
func (d *Dispatcher) HandleInbound(ctx context.Context, message InboundMessage, sender OutboundSender) error {
	return d.HandleInboundPrepared(ctx, message, sender, nil)
}

func (d *Dispatcher) HandleInboundPrepared(ctx context.Context, message InboundMessage, sender OutboundSender, prepare func(context.Context, *InboundMessage) error) (err error) {
	content := strings.TrimSpace(message.Text)
	if content == "" && len(message.AttachmentIDs) == 0 && prepare == nil && message.choice == nil {
		return nil
	}
	chatID := strings.TrimSpace(message.ChatID)
	if chatID == "" {
		return fmt.Errorf("chat id is required")
	}
	spec, _ := findPlatformSpec(message.Platform)
	if spec.ID != "" {
		message.Platform = spec.ID
	}
	contextual, _ := sender.(ContextualSender)
	sendTextWithContext := func(ctx context.Context, text string) error {
		for _, chunk := range outboundTextChunks(sender, spec, text) {
			var err error
			if contextual != nil {
				err = contextual.SendTextWithContext(ctx, chatID, chunk, message.Metadata)
			} else {
				err = sender.SendText(chatID, chunk)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	sendText := func(text string) error { return sendTextWithContext(ctx, text) }
	approvalPlatform, approvalChat := message.approvalScope()
	if handled, err := d.HandleSecretInbound(ctx, message, sender); handled {
		return err
	}
	zh := d.isChinese(ctx)
	turnSender, _ := sender.(TurnReplySender)
	sendTurnReply := func(ctx context.Context, kind TurnReplyKind, text string) (bool, error) {
		if turnSender != nil {
			return turnSender.SendTurnReply(ctx, chatID, TurnReply{Kind: kind, Text: text, Chinese: zh}, message.Metadata)
		}
		err := sendTextWithContext(ctx, text)
		return err == nil, err
	}
	sendToolStatus := func(text string) error {
		_, err := sendTurnReply(ctx, TurnToolStatus, text)
		return err
	}
	approval, isApproval := ApprovalCommand(content)
	if isApproval {
		if err := d.touchActivePlatformSession(ctx, message); err != nil {
			return err
		}
		broker, ok := d.approvals.(ApprovalBroker)
		if !ok {
			return sendText(tr(zh, "当前会话没有待审批的操作。", "There is no pending approval in this chat."))
		}
		approved, err := broker.ResolveLatestForChat(approvalPlatform, approvalChat, approval)
		if errors.Is(err, ErrNoPendingApproval) {
			return sendText(tr(zh, "当前会话没有待审批的操作。", "There is no pending approval in this chat."))
		}
		if err != nil {
			return err
		}
		if approved {
			return sendText(tr(zh, "已同意，正在执行。", "Approved. Executing now."))
		}
		return sendText(tr(zh, "已拒绝执行。", "Execution has been rejected."))
	}
	if name, args := parseCommand(content); name != "" || message.choice != nil {
		if d.sessions == nil {
			switch name {
			case "help":
				return sendText(commandHelp(args, zh))
			case "start":
				return sendText(commandWelcome(zh))
			}
		}
		if d.sessions != nil {
			result, err := d.handleCommand(ctx, message, sender, name, args, prepare != nil, zh)
			if err != nil {
				return err
			}
			if result.text != "" {
				if menuSender, ok := sender.(CommandMenuSender); ok && message.choice != nil && result.handled {
					return menuSender.SendCommandMenu(ctx, chatID, result.text, nil, message.Metadata)
				}
				if err := sendText(result.text); err != nil {
					return err
				}
			}
			if result.handled {
				return d.touchActivePlatformSession(ctx, message)
			}
			if result.prompt != "" {
				content = result.prompt
			}
			if result.sessionID != "" {
				message.SessionID = result.sessionID
			}
		}
	}
	if d.chat == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}

	var current domain.PlatformSession
	if d.sessions == nil && strings.EqualFold(content, "/status") {
		modelID, thinkingLevel, approvalMode, err := d.turnSettings(ctx, current)
		if err != nil {
			return err
		}
		return sendText(fmt.Sprintf(tr(zh, "平台：%s\n会话：%s\n模型：%s\n思考等级：%s\n审批模式：%s", "Platform: %s\nSession: %s\nModel: %s\nThinking level: %s\nApproval mode: %s"),
			message.Platform, constants.MessagePlatformSessionIDFor(message.Platform), modelID, thinkingLevel, approvalMode))
	}
	steerBusyTurn := func(sessionID string, steerable, hasAttachments bool) (bool, error) {
		if !steerable {
			return false, nil
		}
		if hasAttachments {
			if content != "" {
				return true, sendText(tr(zh, "当前会话正在回复中。请仅发送文本追加补充指令，或稍候再试，也可使用 /stop 停止。", "A reply is already running in this chat. Send text only to guide it, or wait or use /stop."))
			}
			return true, sendText(tr(zh, "当前会话正在回复中，请稍候或使用 /stop 停止。", "A reply is already running in this chat. Wait or use /stop."))
		}
		if content == "" || sessionID == "" {
			return false, nil
		}
		steerer, ok := d.chat.(platformTurnSteerer)
		if !ok {
			return false, nil
		}
		if _, steerErr := steerer.SteerSession(ctx, sessionID, steeringSubmissionID(message), content); steerErr != nil {
			if errors.Is(steerErr, chatsvc.ErrStaleTurn) {
				return false, nil
			}
			return true, steerErr
		}
		if err := d.touchActivePlatformSession(ctx, message); err != nil {
			return true, err
		}
		return true, sendText(tr(zh, "已向正在运行的回复追加补充指令。", "Guidance added to the running turn."))
	}

	turnCtx, current, end, steerable, err := d.beginPlatformTurn(ctx, message)
	if errors.Is(err, chatsvc.ErrTurnBusy) {
		hasAttachments := len(message.AttachmentIDs) > 0 || prepare != nil
		if handled, steerErr := steerBusyTurn(current.SessionID, steerable, hasAttachments); handled || steerErr != nil {
			return steerErr
		}
		// Retry once in case the previous turn finished just as steering returned ErrStaleTurn.
		turnCtx, current, end, _, err = d.beginPlatformTurn(ctx, message)
		if errors.Is(err, chatsvc.ErrTurnBusy) {
			return sendText(tr(zh, "当前会话正在回复中，请稍候或使用 /stop 停止。", "A reply is already running in this chat. Wait or use /stop."))
		}
	}
	if errors.Is(err, chatsvc.ErrStaleTurn) {
		return sendText(tr(zh, "当前会话已切换，请重新发送指令。", "The current session changed. Run the command again."))
	}
	if err != nil {
		return err
	}
	defer end()
	scope := secretScopeFor(message)
	var secretMu sync.Mutex
	var secretRequest *platformSecretRequest
	closeSecret := func(toolCallID string) {
		secretMu.Lock()
		defer secretMu.Unlock()
		if secretRequest != nil && (toolCallID == "" || secretRequest.id == toolCallID) {
			d.secrets.remove(scope, secretRequest)
			secretRequest = nil
		}
	}
	defer closeSecret("")
	message.SessionID = current.SessionID
	defer func() {
		if err != nil {
			err = &platformDispatchError{sessionID: message.SessionID, err: err}
		}
	}()
	modelID, thinkingLevel, approvalMode, err := d.turnSettings(turnCtx, current)
	if errors.Is(err, apperrors.ErrNotFound) {
		return sendText(tr(zh, "尚未配置模型，请在设置中添加模型。", "No model is configured. Add a model in settings."))
	}
	if err != nil {
		return err
	}
	if prepare != nil {
		if err := prepare(turnCtx, &message); err != nil && turnCtx.Err() == nil {
			_ = sendText(tr(zh, "部分附件无法处理。", "Some attachments could not be processed."))
		}
	}
	if turnCtx.Err() != nil {
		return nil
	}
	var attachmentIDs []string
	for _, id := range message.AttachmentIDs {
		if id := strings.TrimSpace(id); id != "" {
			attachmentIDs = append(attachmentIDs, id)
		}
	}
	if content == "" && len(attachmentIDs) == 0 {
		return nil
	}

	broker, _ := d.approvals.(ApprovalBroker)
	sendApproval := func(req chatsvc.ApprovalRequest) error {
		if d.approvals == nil {
			return fmt.Errorf("dispatcher approvals is not initialized")
		}
		ttl := constants.AgentApprovalTimeout + 10*time.Second
		var approveData, rejectData string
		var err error
		if broker != nil {
			approveData, rejectData, err = broker.RegisterForPlatform(approvalPlatform, req.ToolCallID, approvalChat, ttl)
		} else {
			approveData, rejectData, err = d.approvals.Register(req.ToolCallID, chatID, ttl)
		}
		if err != nil {
			return err
		}
		if !spec.SupportsButtons {
			_, err = sendTurnReply(turnCtx, TurnInteraction, toolApprovalDetails(req, zh)+tr(zh, "\n请回复 /approve 同意，或回复 /deny 拒绝。", "\nReply /approve to approve or /deny to reject."))
		} else if contextual != nil {
			err = contextual.SendApprovalWithContext(context.WithValue(ctx, approvalLanguageKey{}, zh), chatID, formatToolApprovalPrompt(req, zh), approveData, rejectData, message.Metadata)
		} else {
			err = sender.SendApprovalKeyboard(chatID, formatToolApprovalPrompt(req, zh), approveData, rejectData)
		}
		if err != nil {
			if broker != nil {
				broker.RemoveForPlatform(approvalPlatform, req.ToolCallID)
			} else {
				d.approvals.Remove(req.ToolCallID)
			}
		}
		return err
	}

	// Track ask_questions toolCallIDs for auto-approval on platforms without Q&A UI.
	askQuestionsIDs := make(map[string]string) // toolCallID -> questions JSON
	var stepMu sync.Mutex
	var stepText strings.Builder
	var nativeSearchMarkers []string
	type progressReply struct{ toolCallID, text string }
	var sentProgress []progressReply
	flushIntermediate := func(toolCallID string) {
		stepMu.Lock()
		defer stepMu.Unlock()
		text := strings.TrimSpace(stepText.String())
		stepText.Reset()
		if text == "" || turnCtx.Err() != nil {
			return
		}
		delivered, err := sendTurnReply(turnCtx, TurnProgress, text)
		if err != nil {
			logging.Warn("platform_intermediate_reply_failed", "platform", message.Platform, "chat_id", chatID, "session_id", current.SessionID, "err", err)
			return
		}
		if delivered {
			sentProgress = append(sentProgress, progressReply{toolCallID: toolCallID, text: text})
		}
	}

	callbacks := chatsvc.AgentCallbacks{
		OnChunk: func(chunk string) error {
			stepMu.Lock()
			stepText.WriteString(chunk)
			stepMu.Unlock()
			return nil
		},
		OnModelRetry: func(event chatsvc.ModelRetryEvent) error {
			if event.ResetStream && event.Meta.ParentToolCallID == "" && event.Meta.SubagentRunID == "" {
				stepMu.Lock()
				stepText.Reset()
				stepMu.Unlock()
			}
			return nil
		},
		OnSteeringApplied: func(chatsvc.SteeringMessage) error {
			stepMu.Lock()
			stepText.Reset()
			stepMu.Unlock()
			return nil
		},
		OnToolCallStart: func(req chatsvc.ApprovalRequest) error {
			if native, _ := req.Params["native"].(bool); req.ToolName == "web_search" && native {
				stepMu.Lock()
				nativeSearchMarkers = append(nativeSearchMarkers, "<!-- TOOL_CALL:"+req.ToolCallID+" -->")
				stepMu.Unlock()
				return nil
			}
			if req.ParentToolCallID == "" && req.SubagentRunID == "" {
				flushIntermediate(req.ToolCallID)
			}
			if req.ToolName == constants.RequestSecretTool {
				secretMu.Lock()
				entry, err := d.secrets.register(scope, message.SenderID, req)
				if err == nil {
					secretRequest = entry
				}
				secretMu.Unlock()
				if err != nil {
					return err
				}
				prompt := entry.prompt(zh)
				if menu, ok := sender.(CommandMenuSender); spec.SupportsButtons && ok {
					chunks := outboundTextChunks(sender, spec, prompt)
					if len(chunks) == 1 {
						buttons := [][]CommandButton{{{Label: tr(zh, "拒绝", "Decline"), Data: entry.decline}}}
						return menu.SendCommandMenu(turnCtx, chatID, chunks[0], buttons, message.Metadata)
					}
				}
				_, err = sendTurnReply(turnCtx, TurnInteraction, prompt)
				return err
			}
			// Messaging platforms use defaults in place of an interactive Q&A UI.
			autoAnswer := req.ToolName == constants.AskQuestionsTool
			if autoAnswer {
				askQuestionsIDs[req.ToolCallID] = fmt.Sprintf("%v", req.Params["questions"])
			}
			if req.ReviewStatus == string(chatsvc.ApprovalReviewStatusReviewing) {
				return sendToolStatus(tr(zh, "正在自动审批评审：", "Automatic approval review is checking this tool call: ") + formatToolStartSummary(req, zh))
			}
			if req.RequiresApproval {
				if autoAnswer {
					return sendToolStatus(tr(zh, "助手请求你回答问题，当前平台将使用默认答案。", "The assistant requested input. This platform will use the default answers."))
				}
				return sendApproval(req)
			}
			if message.ShowToolProgress {
				return sendToolStatus(formatToolStartSummary(req, zh))
			}
			return nil
		},
		OnToolApprovalReview: func(event chatsvc.ApprovalReviewEvent) error {
			if event.ReviewStatus == string(chatsvc.ApprovalReviewStatusReviewing) {
				return nil
			}
			status := tr(zh, "自动审批未通过，需要人工确认：", "Auto-approval escalated. Manual confirmation required for ")
			if event.ReviewStatus == string(chatsvc.ApprovalReviewStatusApproved) {
				status = tr(zh, "自动审批已通过：", "Automatic approval review approved ")
			}
			text := status + event.ToolName
			if event.Command != "" {
				text += "." + event.Command
			}
			if strings.TrimSpace(event.ReviewReason) != "" {
				text += tr(zh, "\n原因: ", "\nReason: ") + strings.TrimSpace(event.ReviewReason)
			}
			return sendToolStatus(text)
		},
		OnToolApprovalRequired: sendApproval,
		WaitApproval: func(waitCtx context.Context, toolCallID string) (*chatsvc.ApprovalResponse, error) {
			secretMu.Lock()
			entry := secretRequest
			secretMu.Unlock()
			if entry != nil && entry.id == toolCallID {
				return entry.wait(waitCtx)
			}
			// ask_questions: auto-approve with a default response.
			if questionsJSON, ok := askQuestionsIDs[toolCallID]; ok {
				delete(askQuestionsIDs, toolCallID)
				defaultAnswers := buildDefaultAskQuestionsAnswers(questionsJSON)
				return &chatsvc.ApprovalResponse{ToolCallID: toolCallID, Approved: true, Answers: defaultAnswers}, nil
			}
			if d.approvals == nil {
				return nil, fmt.Errorf("dispatcher approvals is not initialized")
			}
			if broker != nil {
				return broker.WaitForPlatform(waitCtx, approvalPlatform, toolCallID)
			}
			return d.approvals.Wait(waitCtx, toolCallID)
		},
		OnToolCallResult: func(result chatsvc.ToolCallResult) error {
			if result.ToolName == constants.RequestSecretTool {
				closeSecret(result.ToolCallID)
				return nil
			}
			if toolResultFailed(result) || message.ShowToolProgress && strings.EqualFold(strings.TrimSpace(result.Status), constants.ToolCallStatusCompleted) {
				return sendToolStatus(formatToolResultSummary(result, zh))
			}
			return nil
		},
	}

	origin := message.deliveryOrigin()
	turnCtx = constants.WithMessagingPlatform(turnCtx, origin.Platform)
	if provider, ok := sender.(interface {
		ReplyPolicy(string) constants.ReplyPolicy
	}); ok {
		turnCtx = constants.WithReplyPolicy(turnCtx, provider.ReplyPolicy(chatID))
	}
	streamResult, err := d.chat.RunTurn(turnCtx, chatsvc.ChatTurnRequest{
		SessionID: current.SessionID, RequestID: uuid.NewString(), Content: content, ModelID: modelID,
		Surface: constants.ClientSurfaceMessaging, AttachmentIDs: attachmentIDs, ThinkingLevel: thinkingLevel, ApprovalModeOverride: approvalMode,
		PlatformOrigin: &origin,
	}, callbacks)
	if turnCtx.Err() != nil {
		return nil
	}
	if errors.Is(err, chatsvc.ErrTurnBusy) {
		if handled, steerErr := steerBusyTurn(current.SessionID, true, len(attachmentIDs) > 0); handled || steerErr != nil {
			return steerErr
		}
		return sendText(tr(zh, "当前会话正在回复中，请稍候或使用 /stop 停止。", "A reply is already running in this chat. Wait or use /stop."))
	}
	if err != nil {
		return err
	}
	if streamResult == nil {
		return nil
	}
	answer := strings.TrimSpace(streamResult.Answer)
	stepMu.Lock()
	defer stepMu.Unlock()
	for _, marker := range nativeSearchMarkers {
		answer = strings.ReplaceAll(answer, marker, "")
	}
	answer = strings.TrimSpace(answer)
	if answer == "" && len(sentProgress) == 0 {
		answer = tr(zh, "模型未返回任何内容。", "The model returned no content.")
	}
	var conclusion string
	if markers := toolCallMarkerRegex.FindAllStringIndex(answer, -1); len(markers) != 0 {
		end := markers[len(markers)-1][1]
		answer, conclusion = answer[:end], answer[end:]
	} else {
		answer, conclusion = "", answer
	}
	var blocks []string
	for _, progress := range sentProgress {
		// Only omit the block that preceded this tool call. The model may
		// repeat the same text elsewhere or an earlier send may have failed.
		before, after, found := strings.Cut(answer, "<!-- TOOL_CALL:"+progress.toolCallID+" -->")
		if !found {
			continue
		}
		prefix := splitFinalAnswerBlocks(before)
		if len(prefix) > 0 && prefix[len(prefix)-1] == progress.text {
			prefix = prefix[:len(prefix)-1]
		}
		blocks = append(blocks, prefix...)
		answer = after
	}
	blocks = append(blocks, splitFinalAnswerBlocks(answer)...)
	final := splitFinalAnswerBlocks(conclusion)
	if len(blocks) == 0 && len(final) == 0 {
		return nil
	}
	if turnSender != nil {
		_, err := turnSender.SendTurnReply(turnCtx, chatID, TurnReply{
			Kind: TurnFinal, Text: strings.Join(final, "\n\n"), Narration: blocks, Chinese: zh,
		}, message.Metadata)
		return err
	}
	for _, block := range append(blocks, final...) {
		if err := sendText(block); err != nil {
			return err
		}
	}
	return nil
}

func steeringSubmissionID(message InboundMessage) string {
	if id := strings.TrimSpace(message.MessageID); id != "" {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%q/%q/%q", message.Platform, message.ConfigID, strings.TrimSpace(message.ChatID), strings.TrimSpace(message.ThreadID), id)))
		return fmt.Sprintf("platform:%x", sum)
	}
	return uuid.NewString()
}

func (d *Dispatcher) HandleApprovalCallback(platform, chatID, callbackData string) (bool, error) {
	if d.approvals == nil {
		return false, fmt.Errorf("dispatcher approvals is not initialized")
	}
	if broker, ok := d.approvals.(ApprovalBroker); ok {
		return broker.ResolveByPlatformCallback(platform, chatID, callbackData)
	}
	if platform != constants.TelegramPlatformName {
		return false, ErrNoPendingApproval
	}
	return d.approvals.ResolveByCallback(chatID, callbackData)
}

func (d *Dispatcher) HandleTelegramApprovalCallback(chatID, callbackData string) (bool, error) {
	return d.HandleApprovalCallback(constants.TelegramPlatformName, chatID, callbackData)
}

func (d *Dispatcher) HandleMessageApproval(message InboundMessage, callbackData string) (bool, error) {
	platform, chat := message.approvalScope()
	return d.HandleApprovalCallback(platform, chat, callbackData)
}

// ApprovalCommand lets adapters deliver approval replies even when normal turns are busy.
func ApprovalCommand(text string) (approved, ok bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "/approve", "approve", "同意":
		return true, true
	case "/deny", "reject", "拒绝":
		return false, true
	default:
		return false, false
	}
}

func formatToolStartSummary(req chatsvc.ApprovalRequest, zh bool) string {
	if reason := chatsvc.ExtractToolReason(req.Params); reason != "" {
		return fmt.Sprintf(tr(zh, "开始执行工具：%s（%s）", "Tool execution started: %s (%s)"), req.ToolName, reason)
	}
	details := make([]string, 0, len(req.Params)+1)
	if command := strings.TrimSpace(req.Command); command != "" {
		details = append(details, command)
	}
	params := make([]string, 0, len(req.Params))
	for key, value := range req.Params {
		v := strings.TrimSpace(fmt.Sprintf("%v", value))
		if v == "" {
			continue
		}
		if runes := []rune(v); len(runes) > 80 {
			v = string(runes[:80]) + "..."
		}
		params = append(params, fmt.Sprintf("%s=%s", key, v))
		if len(params) >= 3 {
			break
		}
	}
	details = append(details, params...)
	if len(details) == 0 {
		return fmt.Sprintf(tr(zh, "开始执行工具：%s", "Tool execution started: %s"), req.ToolName)
	}
	return fmt.Sprintf(tr(zh, "开始执行工具：%s（%s）", "Tool execution started: %s (%s)"), req.ToolName, strings.Join(details, ", "))
}

func toolResultFailed(result chatsvc.ToolCallResult) bool {
	if strings.TrimSpace(result.Error) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(result.Status)) {
	case constants.ToolCallStatusError, constants.ToolCallStatusRejected, "failed":
		return true
	}
	return false
}

func formatToolResultSummary(result chatsvc.ToolCallResult, zh bool) string {
	statusText := tr(zh, "失败", "failed")
	if !toolResultFailed(result) && strings.EqualFold(strings.TrimSpace(result.Status), constants.ToolCallStatusCompleted) {
		statusText = tr(zh, "成功", "succeeded")
	}
	if strings.TrimSpace(result.Error) == "" {
		return fmt.Sprintf(tr(zh, "工具执行%s：%s", "Tool execution %s: %s"), statusText, result.ToolName)
	}
	return fmt.Sprintf(tr(zh, "工具执行%s：%s（%s）", "Tool execution %s: %s (%s)"), statusText, result.ToolName, strings.TrimSpace(result.Error))
}

func formatToolApprovalPrompt(req chatsvc.ApprovalRequest, zh bool) string {
	return toolApprovalDetails(req, zh) + tr(zh, "\n请选择同意或拒绝。", "\nPlease choose Approve or Reject.")
}

func toolApprovalDetails(req chatsvc.ApprovalRequest, zh bool) string {
	base := fmt.Sprintf(tr(zh, "工具执行需要审批：%s", "Tool execution requires approval: %s"), req.ToolName)
	if reason := chatsvc.ExtractToolReason(req.Params); reason != "" {
		base += tr(zh, "\n说明: ", "\nReason: ") + reason
	}
	if command := formatToolCommandForApproval(req); command != "" {
		base += tr(zh, "\n命令: ", "\nCommand: ") + command
	}
	if reason := strings.TrimSpace(req.ReviewReason); req.ReviewStatus == string(chatsvc.ApprovalReviewStatusNeedsUser) && reason != "" {
		risk := strings.TrimSpace(req.ReviewRisk)
		if risk == "" {
			risk = tr(zh, "未知", "unknown")
		}
		base += fmt.Sprintf(tr(zh, "\n自动审批未通过，需要人工确认（风险: %s）: %s", "\nAuto-approval escalated (risk: %s): %s"), risk, reason)
	}
	return base
}

func formatToolCommandForApproval(req chatsvc.ApprovalRequest) string {
	if strings.EqualFold(strings.TrimSpace(req.ToolName), constants.ExecToolName) {
		if value, ok := req.Params["command"]; ok {
			if command := trimApprovalCommand(fmt.Sprintf("%v", value)); command != "" {
				return command
			}
		}
		if value, ok := req.Params["cmd"]; ok {
			if command := trimApprovalCommand(fmt.Sprintf("%v", value)); command != "" {
				return command
			}
		}
		return ""
	}
	return trimApprovalCommand(req.Command)
}

func trimApprovalCommand(command string) string {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= approvalCommandMaxRunes {
		return trimmed
	}
	return string(runes[:approvalCommandMaxRunes]) + "..."
}

func splitFinalAnswerBlocks(answer string) []string {
	parts := finalMarkerRegex.Split(answer, -1)
	blocks := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		blocks = append(blocks, trimmed)
	}
	return blocks
}

func splitTextForSend(text string, limit int, unit string) []string {
	if limit <= 0 {
		limit = 4000
	}
	var chunks []string
	for text = strings.TrimSpace(text); text != ""; {
		end := textCutoff(text, limit, unit)
		if end < len(text) {
			if split := strings.LastIndex(text[:end], "\n\n"); split > 0 {
				end = split
			} else if split := strings.LastIndexByte(text[:end], '\n'); split > 0 {
				end = split
			}
		}
		chunks = append(chunks, strings.TrimSpace(text[:end]))
		text = strings.TrimSpace(text[end:])
	}
	return chunks
}

func textCutoff(text string, limit int, unit string) int {
	if len(text) <= limit {
		return len(text)
	}
	if unit == "bytes" {
		for limit > 0 && !utf8.RuneStart(text[limit]) {
			limit--
		}
		return limit
	}
	for index, r := range text {
		limit--
		if unit == "utf16" && r > 0xffff {
			limit--
		}
		if limit < 0 {
			return index
		}
	}
	return len(text)
}

// buildDefaultAskQuestionsAnswers constructs a default answer response for ask_questions
// on platforms that cannot display the Q&A UI.
func buildDefaultAskQuestionsAnswers(questionsJSON string) string {
	type qItem struct {
		ID       string   `json:"id"`
		Question string   `json:"question"`
		Options  []string `json:"options"`
	}
	var questions []qItem
	if err := json.Unmarshal([]byte(questionsJSON), &questions); err != nil {
		return `[{"questionId":"unknown","selectedOption":0,"customAnswer":"User cannot answer on this platform. Please use your best judgment."}]`
	}
	type answer struct {
		QuestionID     string `json:"questionId"`
		SelectedOption int    `json:"selectedOption"`
		CustomAnswer   string `json:"customAnswer"`
	}
	answers := make([]answer, len(questions))
	for i, q := range questions {
		answers[i] = answer{
			QuestionID:     q.ID,
			SelectedOption: -1,
			CustomAnswer:   "User cannot answer on this platform. Please use your best judgment.",
		}
	}
	b, _ := json.Marshal(answers)
	return string(b)
}
