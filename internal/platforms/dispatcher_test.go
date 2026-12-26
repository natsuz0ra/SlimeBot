package platforms

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	chatsvc "slimebot/internal/services/chat"
)

type mockPlatformChatService struct{}

func (m *mockPlatformChatService) EnsureMessagePlatformSession(_ context.Context, _ string) (*domain.Session, error) {
	return &domain.Session{ID: constants.MessagePlatformSessionID, Name: constants.MessagePlatformSessionName}, nil
}

type contextualTestSender struct {
	mockSender
	textMeta     map[string]string
	approvalMeta map[string]string
}

func (s *contextualTestSender) SendTextWithContext(_ context.Context, _ string, text string, meta map[string]string) error {
	s.textMeta = meta
	return s.SendText("", text)
}

func (s *contextualTestSender) SendApprovalWithContext(_ context.Context, _ string, text, approve, reject string, meta map[string]string) error {
	s.approvalMeta = meta
	return s.SendApprovalKeyboard("", text, approve, reject)
}

func TestDispatcherShortcutsAndContext(t *testing.T) {
	broker := NewApprovalBroker()
	dispatcher := NewDispatcher(&captureAttachmentChatService{}, broker)
	sender := &contextualTestSender{}
	message := InboundMessage{Platform: "irc", ChatID: "room", Metadata: map[string]string{"thread": "id"}}
	if _, _, err := broker.RegisterForPlatform("irc", "call", "room", time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ command, reply string }{
		{"同意", "Approved"},
		{"/deny", "no pending approval"},
		{"/help", "Available commands"},
		{"/status", "Session: im-platform-session:irc"},
	} {
		message.Text = tc.command
		count := len(sender.items)
		if err := dispatcher.HandleInbound(t.Context(), message, sender); err != nil || !strings.Contains(strings.Join(sender.items[count:], "\n"), tc.reply) {
			t.Fatalf("shortcut %q, messages = %v, err = %v", tc.command, sender.items, err)
		}
	}
	result, err := broker.WaitForPlatform(t.Context(), "irc", "call")
	if err != nil || !result.Approved || sender.textMeta["thread"] != "id" {
		t.Fatalf("approval = %+v, metadata = %v, err = %v", result, sender.textMeta, err)
	}
}

type promptOnlyChat struct{ mockApprovalChatService }

func (promptOnlyChat) RunTurn(_ context.Context, _ chatsvc.ChatTurnRequest, callbacks chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	return nil, callbacks.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: "prompt", ToolName: "tool", RequiresApproval: true})
}

func TestDispatcherApprovalPromptByCapability(t *testing.T) {
	dispatcher := NewDispatcher(&promptOnlyChat{}, NewApprovalBroker())
	for _, tc := range []struct {
		platform, prompt string
		button           bool
	}{
		{"irc", "Reply /approve to approve or /deny to reject.", false},
		{"slack", "Please choose Approve or Reject.", true},
	} {
		sender := &contextualTestSender{}
		msg := InboundMessage{Platform: tc.platform, ChatID: "room", Text: "hello", Metadata: map[string]string{"thread": "id"}}
		if err := dispatcher.HandleInbound(t.Context(), msg, sender); err != nil {
			t.Fatal(err)
		}
		if len(sender.items) != 1 || !strings.Contains(sender.items[0], tc.prompt) || (sender.approveData != "") != tc.button {
			t.Fatalf("%s approval = %+v", tc.platform, sender)
		}
		if tc.button && sender.approvalMeta["thread"] != "id" || !tc.button && sender.textMeta["thread"] != "id" {
			t.Fatalf("%s did not pass approval metadata", tc.platform)
		}
	}
}

func TestDispatcherUTF8Limits(t *testing.T) {
	for _, platform := range []string{"irc", "wecom_callback", "telegram", "discord", "line", "ntfy"} {
		spec, _ := LookupPlatformSpec(platform)
		text := strings.Repeat("汉😀", spec.MaxMessageLen)
		chunks := splitTextForSend(text, spec.MaxMessageLen, spec.MaxMessageUnit)
		if strings.Join(chunks, "") != text || len(chunks) < 2 {
			t.Fatalf("%s changed the message", platform)
		}
		for _, chunk := range chunks {
			length := len(chunk)
			if spec.MaxMessageUnit == "runes" {
				length = utf8.RuneCountInString(chunk)
			} else if spec.MaxMessageUnit == "utf16" {
				length = len(utf16.Encode([]rune(chunk)))
			}
			if !utf8.ValidString(chunk) || length > spec.MaxMessageLen {
				t.Fatalf("%s sent invalid UTF-8 or length %d", platform, length)
			}
		}
	}
}

func (m *mockPlatformChatService) ResolvePlatformModel(_ context.Context) (string, error) {
	return "mock-model-id", nil
}

func (m *mockPlatformChatService) ResolvePlatformRuntimeSettings(_ context.Context) (string, string, error) {
	return "off", constants.ApprovalModeStandard, nil
}

func (m *mockPlatformChatService) RunTurn(_ context.Context, _ chatsvc.ChatTurnRequest, callbacks chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	_ = callbacks.OnToolCallStart(chatsvc.ApprovalRequest{
		ToolCallID:       "tc_1",
		ToolName:         "http_request",
		Command:          "run",
		Params:           map[string]any{"cmd": "echo hi"},
		RequiresApproval: false,
	})
	_ = callbacks.OnToolCallResult(chatsvc.ToolCallResult{
		ToolCallID:       "tc_1",
		ToolName:         "http_request",
		Command:          "run",
		RequiresApproval: false,
		Status:           "completed",
	})
	return &chatsvc.ChatStreamResult{Answer: "hello-from-mock"}, nil
}

type captureAttachmentChatService struct {
	lastPolicy    constants.ReplyPolicy
	lastPlatform  string
	lastContextID string
	lastRequest   chatsvc.ChatTurnRequest
}

func (m *captureAttachmentChatService) EnsureMessagePlatformSession(_ context.Context, platform string) (*domain.Session, error) {
	m.lastPlatform = platform
	return &domain.Session{ID: constants.MessagePlatformSessionIDFor(platform), Name: platform}, nil
}

func (m *captureAttachmentChatService) ResolvePlatformModel(_ context.Context) (string, error) {
	return "mock-model-id", nil
}

func (m *captureAttachmentChatService) ResolvePlatformRuntimeSettings(_ context.Context) (string, string, error) {
	return "high", constants.ApprovalModeAutoReview, nil
}

func (m *captureAttachmentChatService) RunTurn(ctx context.Context, req chatsvc.ChatTurnRequest, _ chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	m.lastContextID = constants.MessagingPlatformFromContext(ctx)
	m.lastPolicy = constants.ReplyPolicyFromContext(ctx)
	m.lastRequest = req
	return &chatsvc.ChatStreamResult{Answer: "ok"}, nil
}

type policySender struct{ mockSender }

func (*policySender) ReplyPolicy(chat string) constants.ReplyPolicy {
	if chat == "group:room" {
		return constants.ReplyPolicy{PassiveLimit: 5, ProactiveContinuation: true}
	}
	return constants.ReplyPolicy{}
}

func TestDispatcherPassesDestinationReplyPolicy(t *testing.T) {
	chat := &captureAttachmentChatService{}
	d := NewDispatcher(chat, newMockApprovalBroker())
	if err := d.HandleInbound(t.Context(), InboundMessage{Platform: "qqbot", ChatID: "group:room", Text: "hello"}, &policySender{}); err != nil {
		t.Fatal(err)
	}
	if chat.lastPolicy.PassiveLimit != 5 || !chat.lastPolicy.ProactiveContinuation {
		t.Fatalf("missing reply policy: %+v", chat.lastPolicy)
	}
}

type mockApprovalChatService struct{}

func (m *mockApprovalChatService) EnsureMessagePlatformSession(_ context.Context, _ string) (*domain.Session, error) {
	return &domain.Session{ID: constants.MessagePlatformSessionID, Name: constants.MessagePlatformSessionName}, nil
}

func (m *mockApprovalChatService) ResolvePlatformModel(_ context.Context) (string, error) {
	return "mock-model-id", nil
}

func (m *mockApprovalChatService) ResolvePlatformRuntimeSettings(_ context.Context) (string, string, error) {
	return "off", constants.ApprovalModeStandard, nil
}

func (m *mockApprovalChatService) RunTurn(ctx context.Context, _ chatsvc.ChatTurnRequest, callbacks chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	_ = callbacks.OnToolCallStart(chatsvc.ApprovalRequest{
		ToolCallID:       "tc_approval",
		ToolName:         "exec",
		Command:          "run",
		Params:           map[string]any{"cmd": "echo hi"},
		RequiresApproval: true,
	})
	approval, err := callbacks.WaitApproval(ctx, "tc_approval")
	if err != nil {
		return nil, err
	}
	status := constants.ToolCallStatusRejected
	errText := "Execution was rejected by the user."
	if approval != nil && approval.Approved {
		status = constants.ToolCallStatusCompleted
		errText = ""
	}
	_ = callbacks.OnToolCallResult(chatsvc.ToolCallResult{
		ToolCallID:       "tc_approval",
		ToolName:         "exec",
		Command:          "run",
		RequiresApproval: true,
		Status:           status,
		Error:            errText,
	})
	return &chatsvc.ChatStreamResult{Answer: "approval-flow-done"}, nil
}

type mockSender struct {
	items       []string
	approveData string
}

type mockApprovalEntry struct {
	toolCallID string
	chatID     string
	approved   bool
}

type mockApprovalBroker struct {
	mu         sync.Mutex
	waitByTool map[string]chan chatsvc.ApprovalResponse
	byToken    map[string]mockApprovalEntry
	waiting    chan struct{}
}

func newMockApprovalBroker() *mockApprovalBroker {
	return &mockApprovalBroker{
		waitByTool: make(map[string]chan chatsvc.ApprovalResponse),
		byToken:    make(map[string]mockApprovalEntry),
	}
}

func (m *mockApprovalBroker) Register(toolCallID string, chatID string, _ time.Duration) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(toolCallID) == "" || strings.TrimSpace(chatID) == "" {
		return "", "", fmt.Errorf("toolCallID/chatID is required")
	}
	waitCh := make(chan chatsvc.ApprovalResponse, 1)
	m.waitByTool[toolCallID] = waitCh

	approveToken := "ap_token_" + toolCallID
	rejectToken := "rj_token_" + toolCallID
	m.byToken[approveToken] = mockApprovalEntry{toolCallID: toolCallID, chatID: chatID, approved: true}
	m.byToken[rejectToken] = mockApprovalEntry{toolCallID: toolCallID, chatID: chatID, approved: false}
	return "ap:" + approveToken, "rj:" + rejectToken, nil
}

func (m *mockApprovalBroker) Wait(ctx context.Context, toolCallID string) (*chatsvc.ApprovalResponse, error) {
	m.mu.Lock()
	ch, ok := m.waitByTool[toolCallID]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("approval context not found")
	}
	if m.waiting != nil {
		close(m.waiting)
	}

	select {
	case <-ctx.Done():
		m.Remove(toolCallID)
		return nil, ctx.Err()
	case resp := <-ch:
		return &resp, nil
	}
}

func (m *mockApprovalBroker) ResolveByCallback(chatID string, callbackData string) (bool, error) {
	parts := strings.SplitN(strings.TrimSpace(callbackData), ":", 2)
	if len(parts) != 2 {
		return false, fmt.Errorf("invalid callback data")
	}
	token := strings.TrimSpace(parts[1])
	m.mu.Lock()
	entry, ok := m.byToken[token]
	var waitCh chan chatsvc.ApprovalResponse
	if ok {
		waitCh = m.waitByTool[entry.toolCallID]
		delete(m.byToken, token)
		delete(m.waitByTool, entry.toolCallID)
	}
	m.mu.Unlock()
	if !ok {
		return false, fmt.Errorf("approval token is invalid or expired")
	}
	if strings.TrimSpace(chatID) != entry.chatID {
		return false, fmt.Errorf("approval token does not belong to this chat")
	}
	resp := chatsvc.ApprovalResponse{ToolCallID: entry.toolCallID, Approved: entry.approved}
	select {
	case waitCh <- resp:
	default:
	}
	return entry.approved, nil
}

func (m *mockApprovalBroker) Remove(toolCallID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.waitByTool, toolCallID)
	for token, entry := range m.byToken {
		if entry.toolCallID == toolCallID {
			delete(m.byToken, token)
		}
	}
}

func (m *mockSender) SendText(_ string, text string) error {
	m.items = append(m.items, text)
	return nil
}

func (m *mockSender) SendApprovalKeyboard(_ string, text string, approveData string, _ string) error {
	m.items = append(m.items, text)
	m.approveData = approveData
	return nil
}

func TestDispatcherToolProgress(t *testing.T) {
	dispatcher := NewDispatcher(&mockPlatformChatService{}, newMockApprovalBroker())
	for _, tc := range []struct {
		name string
		show bool
		want []string
	}{
		{name: "quiet by default", want: []string{"hello-from-mock"}},
		{name: "opt in", show: true, want: []string{"Tool execution started: http_request", "Tool execution succeeded: http_request", "hello-from-mock"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := &mockSender{}
			message := InboundMessage{Platform: "telegram", ChatID: "10001", Text: "hello", ShowToolProgress: tc.show}
			if err := dispatcher.HandleInbound(t.Context(), message, sender); err != nil {
				t.Fatal(err)
			}
			if len(sender.items) != len(tc.want) {
				t.Fatalf("messages = %v, want %v", sender.items, tc.want)
			}
			for i, want := range tc.want {
				if !strings.HasPrefix(sender.items[i], want) {
					t.Fatalf("message %d = %q, want prefix %q", i, sender.items[i], want)
				}
			}
		})
	}
}

type toolFailuresChat struct{ mockPlatformChatService }

func (toolFailuresChat) RunTurn(_ context.Context, _ chatsvc.ChatTurnRequest, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	if err := cb.OnToolCallStart(chatsvc.ApprovalRequest{
		ToolName: "review", ReviewStatus: string(chatsvc.ApprovalReviewStatusReviewing),
	}); err != nil {
		return nil, err
	}
	for _, result := range []chatsvc.ToolCallResult{
		{ToolName: "errored", Status: constants.ToolCallStatusError},
		{ToolName: "rejected", Status: constants.ToolCallStatusRejected},
		{ToolName: "failed", Status: "failed"},
		{ToolName: "with error", Status: constants.ToolCallStatusCompleted, Error: "failed to run"},
	} {
		if err := cb.OnToolCallResult(result); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func TestDispatcherQuietModeSendsReviewAndFailures(t *testing.T) {
	dispatcher := NewDispatcher(&toolFailuresChat{}, NewApprovalBroker())
	sender := &mockSender{}
	if err := dispatcher.HandleInbound(t.Context(), InboundMessage{Platform: "telegram", ChatID: "room", Text: "hello"}, sender); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Automatic approval review is checking this tool call: Tool execution started: review",
		"Tool execution failed: errored",
		"Tool execution failed: rejected",
		"Tool execution failed: failed",
		"Tool execution failed: with error (failed to run)",
	}
	if !slices.Equal(sender.items, want) {
		t.Fatalf("messages = %v, want %v", sender.items, want)
	}
}

type qqbotToolProgressChat struct{ mockPlatformChatService }

func (qqbotToolProgressChat) RunTurn(_ context.Context, _ chatsvc.ChatTurnRequest, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	for _, event := range []chatsvc.ApprovalRequest{
		{ToolCallID: "normal", ToolName: "http_request"},
		{ToolCallID: "review", ToolName: "exec", RequiresApproval: true, ReviewStatus: string(chatsvc.ApprovalReviewStatusReviewing)},
		{ToolCallID: "manual", ToolName: "exec", RequiresApproval: true},
	} {
		if err := cb.OnToolCallStart(event); err != nil {
			return nil, err
		}
		if err := cb.OnToolCallResult(chatsvc.ToolCallResult{ToolCallID: event.ToolCallID, ToolName: event.ToolName, Status: constants.ToolCallStatusCompleted}); err != nil {
			return nil, err
		}
	}
	if err := cb.OnToolApprovalReview(chatsvc.ApprovalReviewEvent{ToolName: "exec", ReviewStatus: "approved"}); err != nil {
		return nil, err
	}
	if err := cb.OnToolCallResult(chatsvc.ToolCallResult{ToolName: "inspect", Status: constants.ToolCallStatusError}); err != nil {
		return nil, err
	}
	return &chatsvc.ChatStreamResult{Answer: "Summary\n<!-- TOOL_CALL:normal -->\nFinal answer"}, nil
}

func TestQQBotDispatcherSkipsToolProgressButSendsApprovalAndAnswer(t *testing.T) {
	dispatcher := NewDispatcher(&qqbotToolProgressChat{}, newMockApprovalBroker())
	sender := &turnReplyTestSender{}
	err := dispatcher.HandleInbound(t.Context(), InboundMessage{Platform: "qqbot", ChatID: "group:room", Text: "run tools", ShowToolProgress: true}, sender)
	if err != nil {
		t.Fatal(err)
	}
	if len(sender.items) != 2 || !strings.Contains(sender.items[0], "Reply /approve") || sender.items[1] != "Summary\n\nFinal answer" {
		t.Fatalf("sent replies = %q", sender.items)
	}
}

type turnReplyTestSender struct {
	mockSender
	replies []TurnReply
	failed  string
}

func (s *turnReplyTestSender) SendTurnReply(_ context.Context, _ string, reply TurnReply, _ map[string]string) (bool, error) {
	s.replies = append(s.replies, reply)
	switch reply.Kind {
	case TurnToolStatus:
		return false, nil
	case TurnProgress:
		if reply.Text == s.failed {
			return false, errors.New("fixture failed to send progress")
		}
		if len(s.items) != 0 {
			return false, nil
		}
	case TurnFinal:
		text := strings.Join(append(append([]string(nil), reply.Narration...), reply.Text), "\n\n")
		return true, s.SendText("", text)
	}
	return true, s.SendText("", reply.Text)
}

type scriptedPlatformChat struct {
	mockPlatformChatService
	run func(context.Context, chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error)
}

func (chat scriptedPlatformChat) RunTurn(ctx context.Context, _ chatsvc.ChatTurnRequest, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	return chat.run(ctx, cb)
}

func TestDispatcherSendsIntermediateTextBeforeToolProgress(t *testing.T) {
	sender := &mockSender{}
	chat := &scriptedPlatformChat{run: func(_ context.Context, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
		for _, chunk := range []string{"Checking", " the inputs.\n"} {
			if err := cb.OnChunk(chunk); err != nil {
				return nil, err
			}
		}
		if len(sender.items) != 0 {
			t.Fatalf("messages before tool start = %q", sender.items)
		}
		if err := cb.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: "inspect", ToolName: "inspect"}); err != nil {
			return nil, err
		}
		want := []string{"Checking the inputs.", "Tool execution started: inspect"}
		if !slices.Equal(sender.items, want) {
			t.Fatalf("messages during turn = %q, want %q", sender.items, want)
		}
		if err := cb.OnChunk("All inputs are valid."); err != nil {
			return nil, err
		}
		if !slices.Equal(sender.items, want) {
			t.Fatalf("final answer was sent before the turn returned: %q", sender.items)
		}
		return &chatsvc.ChatStreamResult{Answer: "Checking the inputs.\n<!-- TOOL_CALL:inspect -->\nAll inputs are valid."}, nil
	}}
	dispatcher := NewDispatcher(chat, nil)
	message := InboundMessage{Platform: "telegram", ChatID: "room", Text: "check", ShowToolProgress: true}
	if err := dispatcher.HandleInbound(t.Context(), message, sender); err != nil {
		t.Fatal(err)
	}
	want := []string{"Checking the inputs.", "Tool execution started: inspect", "All inputs are valid."}
	if !slices.Equal(sender.items, want) {
		t.Fatalf("messages = %q, want %q", sender.items, want)
	}
}

func TestDispatcherDeliversAnswerAfterNativeSearchAsFinal(t *testing.T) {
	const answer = "The forecast is sunny."
	sender := &turnReplyTestSender{}
	chat := &scriptedPlatformChat{run: func(_ context.Context, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
		if err := cb.OnChunk(answer); err != nil {
			return nil, err
		}
		if err := cb.OnToolCallStart(chatsvc.ApprovalRequest{
			ToolCallID: "native-search", ToolName: "web_search", Command: "search", Params: map[string]any{"native": true},
		}); err != nil {
			return nil, err
		}
		return &chatsvc.ChatStreamResult{Answer: answer + "\n<!-- TOOL_CALL:native-search -->\n"}, nil
	}}
	dispatcher := NewDispatcher(chat, nil)
	if err := dispatcher.HandleInbound(t.Context(), InboundMessage{Platform: "telegram", ChatID: "room", Text: "weather"}, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.replies) != 1 || sender.replies[0].Kind != TurnFinal || sender.replies[0].Text != answer || len(sender.replies[0].Narration) != 0 {
		t.Fatalf("expected the answer in a single final reply, got %+v", sender.replies)
	}
}

func TestDispatcherClearsIntermediateTextOnTopLevelRetry(t *testing.T) {
	sender := &mockSender{}
	chat := &scriptedPlatformChat{run: func(_ context.Context, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
		if err := cb.OnChunk("Failed attempt."); err != nil {
			return nil, err
		}
		retry := chatsvc.ModelRetryEvent{ModelRetryRollback: chatsvc.ModelRetryRollback{ResetStream: true}}
		if err := cb.OnModelRetry(retry); err != nil {
			return nil, err
		}
		if err := cb.OnChunk("Trying again."); err != nil {
			return nil, err
		}
		retry.Meta.SubagentRunID = "child"
		if err := cb.OnModelRetry(retry); err != nil {
			return nil, err
		}
		if err := cb.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: "nested", ParentToolCallID: "parent"}); err != nil {
			return nil, err
		}
		if len(sender.items) != 0 {
			t.Fatalf("nested tool flushed parent text: %q", sender.items)
		}
		if err := cb.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: "inspect"}); err != nil {
			return nil, err
		}
		return &chatsvc.ChatStreamResult{Answer: "Trying again.\n<!-- TOOL_CALL:inspect -->\nDone."}, nil
	}}
	dispatcher := NewDispatcher(chat, nil)
	message := InboundMessage{Platform: "telegram", ChatID: "room", Text: "check"}
	if err := dispatcher.HandleInbound(t.Context(), message, sender); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Trying again.", "Done."}; !slices.Equal(sender.items, want) {
		t.Fatalf("messages = %q, want %q", sender.items, want)
	}
}

func TestDispatcherIntermediateTextWithoutFinalText(t *testing.T) {
	for name, answer := range map[string]string{
		"empty answer":      "",
		"intermediate only": "Checking.\n<!-- TOOL_CALL:inspect -->\n<!-- THINKING:final -->",
	} {
		t.Run(name, func(t *testing.T) {
			chat := &scriptedPlatformChat{run: func(_ context.Context, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
				if err := cb.OnChunk("Checking."); err != nil {
					return nil, err
				}
				return &chatsvc.ChatStreamResult{Answer: answer}, cb.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: "inspect"})
			}}
			dispatcher := NewDispatcher(chat, nil)
			sender := &mockSender{}
			message := InboundMessage{Platform: "telegram", ChatID: "room", Text: "check"}
			if err := dispatcher.HandleInbound(t.Context(), message, sender); err != nil {
				t.Fatal(err)
			}
			if want := []string{"Checking."}; !slices.Equal(sender.items, want) {
				t.Fatalf("messages = %q, want %q", sender.items, want)
			}
		})
	}
}

func TestDispatcherIncludesFailedIntermediateSendInFinalReply(t *testing.T) {
	var delivered []string
	sender := AdapterSender{Send: func(_ context.Context, _, text string, _ map[string]string) error {
		if text == "Checking." && len(delivered) == 0 {
			return errors.New("send failed")
		}
		delivered = append(delivered, text)
		return nil
	}}
	chat := &scriptedPlatformChat{run: func(_ context.Context, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
		if err := cb.OnChunk("Checking."); err != nil {
			return nil, err
		}
		if err := cb.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: "inspect"}); err != nil {
			return nil, err
		}
		if err := cb.OnChunk("Verifying."); err != nil {
			return nil, err
		}
		if err := cb.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: "verify"}); err != nil {
			return nil, err
		}
		return &chatsvc.ChatStreamResult{Answer: "Checking.\n<!-- TOOL_CALL:inspect -->\nVerifying.\n<!-- TOOL_CALL:verify -->\nVerifying."}, nil
	}}
	dispatcher := NewDispatcher(chat, nil)
	message := InboundMessage{Platform: "telegram", ChatID: "room", Text: "check"}
	if err := dispatcher.HandleInbound(t.Context(), message, sender); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Verifying.", "Checking.", "Verifying."}; !slices.Equal(delivered, want) {
		t.Fatalf("messages = %q, want %q", delivered, want)
	}
}

func TestQQBotDispatcherCapsIntermediateRepliesAndJoinsFinalBlocks(t *testing.T) {
	sender := &turnReplyTestSender{failed: "Progress 1."}
	chat := &scriptedPlatformChat{run: func(_ context.Context, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
		var answer strings.Builder
		for i := 1; i <= 5; i++ {
			line := fmt.Sprintf("Progress %d.", i)
			toolID := fmt.Sprintf("tool_%d", i)
			if err := cb.OnChunk(line); err != nil {
				return nil, err
			}
			if err := cb.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: toolID}); err != nil {
				return nil, err
			}
			fmt.Fprintf(&answer, "%s\n<!-- TOOL_CALL:%s -->\n", line, toolID)
		}
		if want := []string{"Progress 2."}; !slices.Equal(sender.items, want) {
			t.Fatalf("messages during turn = %q, want %q", sender.items, want)
		}
		answer.WriteString("Progress 2.")
		return &chatsvc.ChatStreamResult{Answer: answer.String()}, nil
	}}
	dispatcher := NewDispatcher(chat, nil)
	message := InboundMessage{Platform: "qqbot", ChatID: "group:room", Text: "check"}
	if err := dispatcher.HandleInbound(t.Context(), message, sender); err != nil {
		t.Fatal(err)
	}
	want := []string{"Progress 2.", "Progress 1.\n\nProgress 3.\n\nProgress 4.\n\nProgress 5.\n\nProgress 2."}
	if !slices.Equal(sender.items, want) {
		t.Fatalf("messages = %q, want %q", sender.items, want)
	}
	final := sender.replies[len(sender.replies)-1]
	if final.Kind != TurnFinal || final.Text != "Progress 2." || len(final.Narration) != 4 {
		t.Fatalf("final reply = %#v", final)
	}
}

func TestFormatToolStartSummary_WithoutCommand(t *testing.T) {
	got := formatToolStartSummary(chatsvc.ApprovalRequest{
		ToolName: "http_request",
		Command:  "",
		Params:   map[string]any{},
	}, false)
	if got != "Tool execution started: http_request" {
		t.Fatalf("unexpected start summary without command, got=%s", got)
	}
}

func TestFormatToolApprovalPrompt_ShowsExecCommandParam(t *testing.T) {
	got := formatToolApprovalPrompt(chatsvc.ApprovalRequest{
		ToolName: "exec",
		Command:  "run",
		Params:   map[string]any{"command": "go test ./..."},
	}, false)
	want := "Tool execution requires approval: exec\nCommand: go test ./...\nPlease choose Approve or Reject."
	if got != want {
		t.Fatalf("unexpected approval prompt:\nwant=%q\n got=%q", want, got)
	}
}

func TestFormatToolApprovalPrompt_TruncatesLongExecCommandByRunes(t *testing.T) {
	longCommand := strings.Repeat("测", approvalCommandMaxRunes+1)
	got := formatToolApprovalPrompt(chatsvc.ApprovalRequest{
		ToolName: "exec",
		Command:  "run",
		Params:   map[string]any{"command": longCommand},
	}, false)
	commandLine := "Command: " + strings.Repeat("测", approvalCommandMaxRunes) + "..."
	if !strings.Contains(got, commandLine) {
		t.Fatalf("expected truncated rune-safe command line, got=%q", got)
	}
}

func TestFormatToolApprovalPrompt_OmitsEmptyCommandLine(t *testing.T) {
	got := formatToolApprovalPrompt(chatsvc.ApprovalRequest{
		ToolName: "exec",
		Command:  "",
		Params:   map[string]any{"command": "   "},
	}, false)
	if strings.Contains(got, "Command:") {
		t.Fatalf("expected empty command line to be omitted, got=%q", got)
	}
}

func TestDispatcherHandleInbound_ApprovalByCallback(t *testing.T) {
	broker := newMockApprovalBroker()
	broker.waiting = make(chan struct{})
	dispatcher := NewDispatcher(&mockApprovalChatService{}, broker)
	sender := &mockSender{}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- dispatcher.HandleInbound(ctx, InboundMessage{
			Platform: constants.TelegramPlatformName,
			ChatID:   "20001",
			Text:     "hello",
		}, sender)
	}()

	select {
	case <-broker.waiting:
	case <-ctx.Done():
		t.Fatal("dispatcher did not start waiting for approval")
	}
	if strings.TrimSpace(sender.approveData) == "" {
		t.Fatalf("approve callback data was not sent")
	}

	approved, err := dispatcher.HandleTelegramApprovalCallback("20001", sender.approveData)
	if err != nil {
		t.Fatalf("resolve approval callback failed: %v", err)
	}
	if !approved {
		t.Fatalf("expected approved=true")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("handle inbound failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handle inbound timed out after approval")
	}
}

func TestDispatcherHandleInbound_PassesAttachmentIDs(t *testing.T) {
	chatSvc := &captureAttachmentChatService{}
	dispatcher := NewDispatcher(chatSvc, newMockApprovalBroker())
	sender := &mockSender{}

	err := dispatcher.HandleInbound(context.Background(), InboundMessage{
		Platform:      constants.TelegramPlatformName,
		ChatID:        "30001",
		Text:          "",
		AttachmentIDs: []string{" att_a ", "", "att_b"},
	}, sender)
	if err != nil {
		t.Fatalf("handle inbound failed: %v", err)
	}
	if len(chatSvc.lastRequest.AttachmentIDs) != 2 {
		t.Fatalf("expected 2 attachment ids, got=%d", len(chatSvc.lastRequest.AttachmentIDs))
	}
	if chatSvc.lastRequest.AttachmentIDs[0] != "att_a" || chatSvc.lastRequest.AttachmentIDs[1] != "att_b" {
		t.Fatalf("unexpected attachment ids: %#v", chatSvc.lastRequest.AttachmentIDs)
	}
	if chatSvc.lastRequest.Content != "" {
		t.Fatalf("expected empty content for attachment-only input, got=%q", chatSvc.lastRequest.Content)
	}
}

func TestDispatcherHandleInbound_PassesPlatformRuntimeSettings(t *testing.T) {
	chatSvc := &captureAttachmentChatService{}
	dispatcher := NewDispatcher(chatSvc, newMockApprovalBroker())
	sender := &mockSender{}

	err := dispatcher.HandleInbound(context.Background(), InboundMessage{
		Platform: constants.TelegramPlatformName,
		ChatID:   "30002",
		Text:     "hello",
	}, sender)
	if err != nil {
		t.Fatalf("handle inbound failed: %v", err)
	}

	if chatSvc.lastRequest.ThinkingLevel != "high" {
		t.Fatalf("thinking level = %q, want high", chatSvc.lastRequest.ThinkingLevel)
	}
	if chatSvc.lastRequest.ApprovalModeOverride != constants.ApprovalModeAutoReview {
		t.Fatalf("approval mode = %q, want %q", chatSvc.lastRequest.ApprovalModeOverride, constants.ApprovalModeAutoReview)
	}
	if chatSvc.lastRequest.RequestID == "" || chatSvc.lastRequest.ModelID != "mock-model-id" || chatSvc.lastRequest.Content != "hello" || chatSvc.lastRequest.Surface != constants.ClientSurfaceMessaging {
		t.Fatalf("inbound turn = %+v", chatSvc.lastRequest)
	}
}

func TestDispatcherHandleInbound_UsesPlatformSession(t *testing.T) {
	chatSvc := &captureAttachmentChatService{}
	dispatcher := NewDispatcher(chatSvc, newMockApprovalBroker())
	err := dispatcher.HandleInbound(context.Background(), InboundMessage{
		Platform: "discord",
		ChatID:   "30003",
		Text:     "hello",
	}, &mockSender{})
	if err != nil {
		t.Fatalf("handle inbound failed: %v", err)
	}
	if chatSvc.lastPlatform != "discord" || chatSvc.lastRequest.SessionID != constants.MessagePlatformSessionIDFor("discord") {
		t.Fatalf("platform=%q session=%q", chatSvc.lastPlatform, chatSvc.lastRequest.SessionID)
	}
	if chatSvc.lastContextID != "discord" || chatSvc.lastRequest.PlatformOrigin == nil || chatSvc.lastRequest.PlatformOrigin.Platform != "discord" {
		t.Fatalf("missing Discord turn context: %q, %+v", chatSvc.lastContextID, chatSvc.lastRequest.PlatformOrigin)
	}
}

type markerAnswerChatService struct {
	answer string
}

func (m *markerAnswerChatService) EnsureMessagePlatformSession(_ context.Context, _ string) (*domain.Session, error) {
	return &domain.Session{ID: constants.MessagePlatformSessionID, Name: constants.MessagePlatformSessionName}, nil
}

func (m *markerAnswerChatService) ResolvePlatformModel(_ context.Context) (string, error) {
	return "mock-model-id", nil
}

func (m *markerAnswerChatService) ResolvePlatformRuntimeSettings(_ context.Context) (string, string, error) {
	return "off", constants.ApprovalModeStandard, nil
}

func (m *markerAnswerChatService) RunTurn(_ context.Context, _ chatsvc.ChatTurnRequest, _ chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	return &chatsvc.ChatStreamResult{Answer: m.answer}, nil
}

func TestDispatcherHandleInbound_SplitsFinalAnswerAroundMarkers(t *testing.T) {
	dispatcher := NewDispatcher(&markerAnswerChatService{answer: "First paragraph.\n<!-- TOOL_CALL:tc_1 -->\nSecond paragraph."}, newMockApprovalBroker())
	sender := &mockSender{}

	err := dispatcher.HandleInbound(context.Background(), InboundMessage{
		Platform: constants.TelegramPlatformName,
		ChatID:   "40001",
		Text:     "hello",
	}, sender)
	if err != nil {
		t.Fatalf("handle inbound failed: %v", err)
	}

	if len(sender.items) != 2 {
		t.Fatalf("expected 2 final answer chunks, got %d: %#v", len(sender.items), sender.items)
	}
	if sender.items[0] != "First paragraph." || sender.items[1] != "Second paragraph." {
		t.Fatalf("unexpected final answer chunks: %#v", sender.items)
	}
}

func TestDispatcherHandleInbound_DoesNotSendMarkerOnlyFinalAnswer(t *testing.T) {
	dispatcher := NewDispatcher(&markerAnswerChatService{answer: "\n<!-- TOOL_CALL:tc_1 -->\n<!-- THINKING:th_1 -->\n"}, newMockApprovalBroker())
	sender := &mockSender{}

	err := dispatcher.HandleInbound(context.Background(), InboundMessage{
		Platform: constants.TelegramPlatformName,
		ChatID:   "40002",
		Text:     "hello",
	}, sender)
	if err != nil {
		t.Fatalf("handle inbound failed: %v", err)
	}

	if len(sender.items) != 0 {
		t.Fatalf("expected no messages for marker-only final answer, got %#v", sender.items)
	}
}

func TestSplitTelegramTextForSend_LimitsLongMessages(t *testing.T) {
	spec, _ := LookupPlatformSpec("telegram")
	longLine := strings.Repeat("x", spec.MaxMessageLen+25)
	chunks := splitTextForSend("intro\n\n"+longLine, spec.MaxMessageLen, spec.MaxMessageUnit)

	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %#v", chunks)
	}
	for _, chunk := range chunks {
		if len(chunk) > spec.MaxMessageLen {
			t.Fatalf("chunk length = %d, limit = %d", len(chunk), spec.MaxMessageLen)
		}
		if strings.TrimSpace(chunk) == "" {
			t.Fatalf("unexpected blank chunk in %#v", chunks)
		}
	}
}
