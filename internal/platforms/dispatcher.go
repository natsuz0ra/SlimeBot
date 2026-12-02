package platforms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	chatsvc "slimebot/internal/services/chat"

	"github.com/google/uuid"
)

const approvalCommandMaxRunes = 160

var finalMarkerRegex = regexp.MustCompile(`(?s)\n?<!-- (?:TOOL_CALL:.+?|THINKING:.+?|STEERING:.+?|PLAN_START|PLAN_END) -->\n?`)

// Dispatcher resolves the session and model for inbound platform turns.
type Dispatcher struct {
	chat      platformChatService
	approvals legacyApprovalBroker
}

type platformChatService interface {
	EnsureMessagePlatformSession(ctx context.Context, platform string) (*domain.Session, error)
	ResolvePlatformModel(ctx context.Context) (string, error)
	ResolvePlatformRuntimeSettings(ctx context.Context) (string, string, error)
	RunTurn(ctx context.Context, req chatsvc.ChatTurnRequest, callbacks chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error)
}

func NewDispatcher(chat platformChatService, approvals legacyApprovalBroker) *Dispatcher {
	return &Dispatcher{
		chat:      chat,
		approvals: approvals,
	}
}

// HandleInbound is the main platform entry:
// 1) validate inbound payload and resolve chat/session/model;
// 2) wire AgentCallbacks for tool start, approval wait, and tool results;
// 3) send the final model reply back to the platform.
func (d *Dispatcher) HandleInbound(ctx context.Context, message InboundMessage, sender OutboundSender) error {
	if d == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}
	content := strings.TrimSpace(message.Text)
	attachmentIDs := make([]string, 0, len(message.AttachmentIDs))
	for _, id := range message.AttachmentIDs {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		attachmentIDs = append(attachmentIDs, trimmed)
	}
	if content == "" && len(attachmentIDs) == 0 {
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
	sendText := func(text string) error {
		for _, chunk := range splitTextForSend(text, spec.MaxMessageLen, spec.MaxMessageUnit) {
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
	command := strings.ToLower(content)
	switch command {
	case "/help":
		return sendText("Available commands:\n/approve — approve the latest pending tool call\n/deny — reject the latest pending tool call\n/status — show the current session and model\n/help — show this help")
	}
	approval, isApproval := ApprovalCommand(content)
	if isApproval {
		broker, ok := d.approvals.(ApprovalBroker)
		if !ok {
			return sendText("There is no pending approval in this chat.")
		}
		approved, err := broker.ResolveLatestForChat(message.Platform, chatID, approval)
		if errors.Is(err, ErrNoPendingApproval) {
			return sendText("There is no pending approval in this chat.")
		}
		if err != nil {
			return err
		}
		if approved {
			return sendText("Approved. Executing now.")
		}
		return sendText("Execution has been rejected.")
	}
	if d.chat == nil {
		return fmt.Errorf("dispatcher is not initialized")
	}

	modelID, err := d.chat.ResolvePlatformModel(ctx)
	if err != nil {
		return err
	}
	thinkingLevel, approvalMode, err := d.chat.ResolvePlatformRuntimeSettings(ctx)
	if err != nil {
		return err
	}
	if command == "/status" {
		return sendText(fmt.Sprintf("Platform: %s\nSession: %s\nModel: %s\nThinking level: %s\nApproval mode: %s",
			message.Platform, constants.MessagePlatformSessionIDFor(message.Platform), modelID, thinkingLevel, approvalMode))
	}
	session, err := d.chat.EnsureMessagePlatformSession(ctx, message.Platform)
	if err != nil {
		return err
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
			approveData, rejectData, err = broker.RegisterForPlatform(message.Platform, req.ToolCallID, chatID, ttl)
		} else {
			approveData, rejectData, err = d.approvals.Register(req.ToolCallID, chatID, ttl)
		}
		if err != nil {
			return err
		}
		if !spec.SupportsButtons {
			err = sendText(toolApprovalDetails(req) + "\nReply /approve to approve or /deny to reject.")
		} else if contextual != nil {
			err = contextual.SendApprovalWithContext(ctx, chatID, formatToolApprovalPrompt(req), approveData, rejectData, message.Metadata)
		} else {
			err = sender.SendApprovalKeyboard(chatID, formatToolApprovalPrompt(req), approveData, rejectData)
		}
		if err != nil {
			if broker != nil {
				broker.RemoveForPlatform(message.Platform, req.ToolCallID)
			} else {
				d.approvals.Remove(req.ToolCallID)
			}
		}
		return err
	}

	// Track ask_questions toolCallIDs for auto-approval on platforms without Q&A UI.
	askQuestionsIDs := make(map[string]string) // toolCallID -> questions JSON

	callbacks := chatsvc.AgentCallbacks{
		OnChunk: func(_ string) error {
			return nil
		},
		OnToolCallStart: func(req chatsvc.ApprovalRequest) error {
			// ask_questions: skip approval UI, auto-approve in WaitApproval.
			if req.ToolName == constants.AskQuestionsTool {
				askQuestionsIDs[req.ToolCallID] = fmt.Sprintf("%v", req.Params["questions"])
				return nil
			}
			if req.ReviewStatus == string(chatsvc.ApprovalReviewStatusReviewing) {
				return sendText("Automatic approval review is checking this tool call: " + formatToolStartSummary(req))
			}
			if req.RequiresApproval {
				return sendApproval(req)
			}
			return sendText(formatToolStartSummary(req))
		},
		OnToolApprovalReview: func(event chatsvc.ApprovalReviewEvent) error {
			if event.ReviewStatus == string(chatsvc.ApprovalReviewStatusReviewing) {
				return nil
			}
			text := fmt.Sprintf("Automatic approval review %s for %s.%s", event.ReviewStatus, event.ToolName, event.Command)
			if strings.TrimSpace(event.ReviewReason) != "" {
				text += "\nReason: " + strings.TrimSpace(event.ReviewReason)
			}
			return sendText(text)
		},
		OnToolApprovalRequired: sendApproval,
		WaitApproval: func(waitCtx context.Context, toolCallID string) (*chatsvc.ApprovalResponse, error) {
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
				return broker.WaitForPlatform(waitCtx, message.Platform, toolCallID)
			}
			return d.approvals.Wait(waitCtx, toolCallID)
		},
		OnToolCallResult: func(result chatsvc.ToolCallResult) error {
			return sendText(formatToolResultSummary(result))
		},
	}

	streamResult, err := d.chat.RunTurn(ctx, chatsvc.ChatTurnRequest{
		SessionID: session.ID, RequestID: uuid.NewString(), Content: content, ModelID: modelID,
		AttachmentIDs: attachmentIDs, ThinkingLevel: thinkingLevel, ApprovalModeOverride: approvalMode,
	}, callbacks)
	if err != nil {
		return err
	}
	if streamResult == nil {
		return nil
	}
	answer := strings.TrimSpace(streamResult.Answer)
	if answer == "" {
		answer = "The model returned no content."
	}
	for _, block := range splitFinalAnswerBlocks(answer) {
		if err := sendText(block); err != nil {
			return err
		}
	}
	return nil
}

func (d *Dispatcher) HandleApprovalCallback(platform, chatID, callbackData string) (bool, error) {
	if d == nil || d.approvals == nil {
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

func formatToolStartSummary(req chatsvc.ApprovalRequest) string {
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
		return fmt.Sprintf("Tool execution started: %s", req.ToolName)
	}
	return fmt.Sprintf("Tool execution started: %s (%s)", req.ToolName, strings.Join(details, ", "))
}

func formatToolResultSummary(result chatsvc.ToolCallResult) string {
	statusText := "failed"
	if strings.EqualFold(strings.TrimSpace(result.Status), "completed") {
		statusText = "succeeded"
	}
	if strings.TrimSpace(result.Error) == "" {
		return fmt.Sprintf("Tool execution %s: %s", statusText, result.ToolName)
	}
	return fmt.Sprintf("Tool execution %s: %s (%s)", statusText, result.ToolName, strings.TrimSpace(result.Error))
}

func formatToolApprovalPrompt(req chatsvc.ApprovalRequest) string {
	return toolApprovalDetails(req) + "\nPlease choose Approve or Reject."
}

func toolApprovalDetails(req chatsvc.ApprovalRequest) string {
	base := fmt.Sprintf("Tool execution requires approval: %s", req.ToolName)
	if command := formatToolCommandForApproval(req); command != "" {
		base += "\nCommand: " + command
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
	runes := 0
	for index := range text {
		if runes == limit {
			return index
		}
		runes++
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
