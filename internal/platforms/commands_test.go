package platforms

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/repositories"
	chatsvc "slimebot/internal/services/chat"
)

type commandChat struct {
	captureAttachmentChatService
	started chan chatsvc.ChatTurnRequest
	stopped chan string
}

func (c *commandChat) RunTurn(ctx context.Context, req chatsvc.ChatTurnRequest, _ chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	c.started <- req
	if req.Content == "hold" {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &chatsvc.ChatStreamResult{Answer: "Response"}, nil
}

func (c *commandChat) StopPlatformWork(id string) { c.stopped <- id }

type commandModels []domain.LLMConfig

func (models commandModels) List(context.Context) ([]domain.LLMConfig, error) { return models, nil }

func (models commandModels) Get(_ context.Context, id string) (*domain.LLMConfig, error) {
	for _, model := range models {
		if model.ID == id {
			return &model, nil
		}
	}
	return nil, apperrors.ErrNotFound
}

type commandSkills struct{}

func (commandSkills) BuildCatalogPrompt() (string, []domain.Skill, error) {
	return "", []domain.Skill{{Name: "Photo Review", Enabled: true}}, nil
}

func testCommandDispatcher(t *testing.T) (*Dispatcher, *commandChat, *repositories.Repository) {
	t.Helper()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "platform_commands"))
	t.Cleanup(func() { _ = repo.Close() })
	chat := &commandChat{started: make(chan chatsvc.ChatTurnRequest, 8), stopped: make(chan string, 2)}
	thinking := &domain.ThinkingCapability{Mode: "levels", CanDisable: true}
	models := commandModels{{ID: "mock-model-id", Name: "Default", Thinking: thinking, Provider: "openai"}, {ID: "other", Name: "Other Model", Thinking: thinking, Provider: "anthropic"}}
	return NewSessionDispatcher(chat, NewApprovalBroker(), repo, models, commandSkills{}), chat, repo
}

func dispatchCommand(t *testing.T, d *Dispatcher, message InboundMessage, text string) string {
	t.Helper()
	sender := &contextualTestSender{}
	message.Text = text
	if err := d.HandleInbound(t.Context(), message, sender); err != nil {
		t.Fatal(err)
	}
	return strings.Join(sender.items, "\n")
}

func TestPlatformCommandsIsolateThreadsAndRestoreSessions(t *testing.T) {
	d, chat, repo := testCommandDispatcher(t)
	if _, err := repo.CreateSessionWithID(t.Context(), constants.MessagePlatformSessionID, "Old Telegram history"); err != nil {
		t.Fatal(err)
	}
	room := InboundMessage{Platform: "telegram", ConfigID: "bot", ChatID: "chat", ThreadID: "first", SenderID: "owner"}
	other := room
	other.ThreadID = "second"
	reply := dispatchCommand(t, d, room, "/status")
	if !strings.Contains(reply, "Session: none") {
		t.Fatal(reply)
	}
	if _, err := repo.ActivePlatformSession(t.Context(), room.conversationKey()); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("status created a session: %v", err)
	}
	dispatchCommand(t, d, room, "/new First Thread")
	dispatchCommand(t, d, room, "/MODEL Other Model")
	dispatchCommand(t, d, room, "/reasoning xhigh")
	room.Text = "message with file"
	var attachmentSession string
	if err := d.HandleInboundPrepared(t.Context(), room, &contextualTestSender{}, func(_ context.Context, message *InboundMessage) error {
		attachmentSession = message.SessionID
		message.AttachmentIDs = []string{"file"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first := <-chat.started
	if first.ModelID != "other" || first.ThinkingLevel != "xhigh" || first.SessionID != attachmentSession || len(first.AttachmentIDs) != 1 {
		t.Fatalf("scoped turn = %+v", first)
	}
	dispatchCommand(t, d, other, "/usr/bin")
	second := <-chat.started
	if second.SessionID == first.SessionID || second.ModelID == first.ModelID || second.Content != "/usr/bin" {
		t.Fatalf("other thread turn = %+v", second)
	}
	if reply := dispatchCommand(t, d, other, "/resume First Thread"); !strings.Contains(reply, "missing or ambiguous") {
		t.Fatal(reply)
	}
	dispatchCommand(t, d, room, "/new Another")
	if reply := dispatchCommand(t, d, room, "/resume First Thread"); !strings.Contains(reply, "Current session: First Thread") {
		t.Fatal(reply)
	}
	restarted := NewSessionDispatcher(chat, NewApprovalBroker(), repo, d.models, d.skills)
	dispatchCommand(t, restarted, room, "/photo-review Check this image")
	resumed := <-chat.started
	if resumed.SessionID != first.SessionID || resumed.ModelID != "other" || !strings.Contains(resumed.Content, "Check this image") {
		t.Fatalf("resumed turn = %+v", resumed)
	}
	if old, err := repo.GetSessionByID(t.Context(), constants.MessagePlatformSessionID); err != nil || old.Name != "Old Telegram history" {
		t.Fatalf("legacy session = %+v, err = %v", old, err)
	}
}

func TestPlatformStopAndApprovalsAreScoped(t *testing.T) {
	d, chat, _ := testCommandDispatcher(t)
	thread := InboundMessage{Platform: "telegram", ConfigID: "bot", ChatID: "chat", ThreadID: "thread-1", SenderID: "owner", Text: "hold"}
	other := thread
	other.ThreadID = "thread-2"
	ended := make(chan error, 1)
	go func() { ended <- d.HandleInbound(t.Context(), thread, &contextualTestSender{}) }()
	first := <-chat.started
	if reply := dispatchCommand(t, d, other, "/stop"); !strings.Contains(reply, "No active session") {
		t.Fatal(reply)
	}
	platform, chatKey := thread.approvalScope()
	broker := d.approvals.(ApprovalBroker)
	approve, _, err := broker.RegisterForPlatform(platform, "pending", chatKey, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.HandleMessageApproval(other, approve); err == nil {
		t.Fatal("approval button accepted from another thread")
	}
	if reply := dispatchCommand(t, d, other, "/approve"); !strings.Contains(reply, "no pending") {
		t.Fatal(reply)
	}
	if reply := dispatchCommand(t, d, thread, "/approve"); !strings.Contains(reply, "Approved") {
		t.Fatal(reply)
	}
	if reply := dispatchCommand(t, d, thread, "/stop"); !strings.Contains(reply, "Stop requested") {
		t.Fatal(reply)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("active turn was not cancelled")
	}
	if id := <-chat.stopped; id != first.SessionID {
		t.Fatalf("stopped session = %s", id)
	}
}

type menuTestSender struct {
	contextualTestSender
	buttons [][]CommandButton
}

func (s *menuTestSender) SendCommandMenu(_ context.Context, _, _ string, buttons [][]CommandButton, _ map[string]string) error {
	s.buttons = buttons
	return nil
}

func TestCommandChoicesAreSingleUseAndBoundToSession(t *testing.T) {
	d, _, _ := testCommandDispatcher(t)
	message := InboundMessage{Platform: "telegram", ConfigID: "bot", ChatID: "chat", ThreadID: "1", SenderID: "owner", IsGroup: true, Text: "/model"}
	policy := AccessPolicy{CommandAdmins: map[string]struct{}{"owner": {}}}
	policy.SetCommandAccess(&message)
	sender := &menuTestSender{}
	if err := d.HandleInbound(t.Context(), message, sender); err != nil || len(sender.buttons) != 2 {
		t.Fatalf("provider menu = %v, err = %v", sender.buttons, err)
	}
	button := sender.buttons[0][0].Data
	other := message
	other.SenderID = "guest"
	policy.SetCommandAccess(&other)
	if used, err := d.HandleCommandChoice(t.Context(), other, sender, button); used || err != nil {
		t.Fatalf("button consumed by another caller: %v %v", used, err)
	}
	if reply := dispatchCommand(t, d, other, "/new"); !strings.Contains(reply, "permission") {
		t.Fatal(reply)
	}
	if used, err := d.HandleCommandChoice(t.Context(), message, sender, button); !used || err != nil {
		t.Fatalf("valid click failed: %v %v", used, err)
	}
	if used, _ := d.HandleCommandChoice(t.Context(), message, sender, button); used {
		t.Fatal("button was reusable")
	}
	selection := sender.buttons[0][0].Data
	dispatchCommand(t, d, message, "/new now Fresh")
	if used, err := d.HandleCommandChoice(t.Context(), message, sender, selection); !used || err != nil || !strings.Contains(strings.Join(sender.items, "\n"), "menu has expired") {
		t.Fatalf("stale choice = %v %v, messages = %v", used, err, sender.items)
	}
}
