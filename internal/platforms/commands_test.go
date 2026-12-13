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
	usagesvc "slimebot/internal/services/usage"
)

type commandChat struct {
	captureAttachmentChatService
	started   chan chatsvc.ChatTurnRequest
	stopped   chan string
	steered   chan [2]string
	compacted chan [2]string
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

func (c *commandChat) SteerSession(_ context.Context, sessionID, _, content string) (chatsvc.SteeringMessage, error) {
	c.steered <- [2]string{sessionID, content}
	return chatsvc.SteeringMessage{}, nil
}

func (c *commandChat) CompactContext(_ context.Context, sessionID, modelID string) (chatsvc.ContextCompactionResult, error) {
	c.compacted <- [2]string{sessionID, modelID}
	return chatsvc.ContextCompactionResult{Compacted: true}, nil
}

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
	return "", []domain.Skill{
		{ID: "slimebot:builtin:slimebot", Name: "slimebot", Hidden: true, ReadOnly: true, Enabled: true},
		{Name: "Photo Review", Enabled: true},
	}, nil
}

func testCommandDispatcher(t *testing.T) (*Dispatcher, *commandChat, *repositories.Repository) {
	t.Helper()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "platform_commands"))
	t.Cleanup(func() { _ = repo.Close() })
	chat := &commandChat{started: make(chan chatsvc.ChatTurnRequest, 8), stopped: make(chan string, 2),
		steered: make(chan [2]string, 1), compacted: make(chan [2]string, 1)}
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

func TestPlatformSkillCommandsHideBuiltin(t *testing.T) {
	d, chat, _ := testCommandDispatcher(t)
	message := InboundMessage{Platform: "telegram", ChatID: "chat"}
	reply := dispatchCommand(t, d, message, "/skills")
	if !strings.Contains(reply, "Photo Review") || strings.Contains(reply, "slimebot") {
		t.Fatal(reply)
	}
	dispatchCommand(t, d, message, "/skill slimebot")
	if len(chat.started) != 0 {
		t.Fatal("hidden skill opened a turn from an explicit slash command")
	}
	// Unknown slash shortcuts can pass through as ordinary user prompts.
	dispatchCommand(t, d, message, "/slimebot show help")
	if len(chat.started) != 0 && (<-chat.started).Content != "/slimebot show help" {
		t.Fatal("hidden skill opened a turn through its slug")
	}
}

func TestHomeCommand(t *testing.T) {
	d, chat, _ := testCommandDispatcher(t)
	current := ""
	writes := 0
	d.SetHomeChannelHandler(func(_ context.Context, platform, configID string, update *string) (string, error) {
		if platform != "telegram" || configID != "bot" {
			t.Fatalf("unexpected config: %q / %q", platform, configID)
		}
		if update != nil {
			current = *update
			writes++
		}
		return current, nil
	})
	for _, tc := range []struct {
		text, sender, chatID, permissions string
		group                             bool
		wantReply, wantChannel            string
		wantWrites                        int
	}{
		{"/home", "member", "room", "", true, "No default push channel", "", 0},
		{"/home set", "member", "room", "", true, "do not have permission", "", 0},
		{"/sethome", "member", "room", "", true, "do not have permission", "", 0},
		{"/home set", "member", "dm", "", false, "set to dm", "dm", 1},
		{"/home", "member", "room", "", true, "Default push channel: dm\nThis chat is not the default", "dm", 1},
		{"/sethome", "owner", "room", "", true, "set to room", "room", 2},
		{"/home", "member", "room", "", true, "This chat is the default push channel: room", "room", 2},
		{"/home clear", "member", "room", "", true, "do not have permission", "room", 2},
		{"/home clear", "member", "room", `/home`, true, "Cleared the default push channel", "", 3},
		{"/home set", "owner", "another room", "", true, "set to another room", "another room", 4},
		{"/home reset", "owner", "room", "", true, "Cleared the default push channel", "", 5},
		{"/home set", "owner", "room", "", true, "set to room", "room", 6},
		{"/home off", "owner", "room", "", true, "Cleared the default push channel", "", 7},
		{"/home unknown", "member", "room", "", true, "Use /home set", "", 7},
	} {
		policy := AccessPolicy{CommandAdmins: parseAccessIDs("owner"), AllowedCommands: parseAccessIDs(tc.permissions)}
		message := InboundMessage{Platform: "telegram", ConfigID: "bot", ChatID: tc.chatID, SenderID: tc.sender, IsGroup: tc.group}
		policy.SetCommandAccess(&message)
		reply := dispatchCommand(t, d, message, tc.text)
		if !IsControlCommand(tc.text) || !strings.Contains(reply, tc.wantReply) || current != tc.wantChannel || writes != tc.wantWrites || len(chat.started) != 0 {
			t.Fatalf("%s by %s in %s: reply %q, homeChannel %q, writes %d", tc.text, tc.sender, tc.chatID, reply, current, writes)
		}
	}
}

func TestInboundPlatformRouteBackfillsAndTracksRecentChat(t *testing.T) {
	d, chat, repo := testCommandDispatcher(t)
	ctx := t.Context()
	msg := InboundMessage{
		Platform: "feishu", ConfigID: "app", ChatID: "room", ThreadID: "thread", SenderID: "user",
		Metadata: map[string]string{"messageID": "om_message", "threadID": "thread", "token": "secret"},
	}
	entry, err := repo.CreatePlatformSession(ctx, msg.conversationKey(), msg.Platform, "Old route")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdatePlatformSessionRoute(ctx, entry.SessionID, domain.ScheduledTaskDeliveryOrigin{}); err != nil {
		t.Fatal(err)
	}
	recent, err := repo.ListRecentPlatformChats(ctx, 10)
	if err != nil || len(recent) != 0 {
		t.Fatalf("legacy row should be absent from recent targets: %+v, %v", recent, err)
	}
	dispatchCommand(t, d, msg, "hello")
	turn := <-chat.started
	origin := turn.PlatformOrigin
	if origin == nil || origin.Platform != "feishu" || origin.ConfigID != "app" || origin.ChatID != "room" || origin.ThreadID != "thread" || origin.Metadata["messageID"] != "om_message" || origin.Metadata["token"] != "" {
		t.Fatalf("turn origin = %+v", origin)
	}
	row, err := repo.GetPlatformSessionBySessionID(ctx, turn.SessionID)
	if err != nil || row.SessionID != entry.SessionID || row.ChatID != "room" || row.Platform != "feishu" || row.ConfigID != "app" || row.ThreadID != "thread" || row.LastActiveAt == nil {
		t.Fatalf("route = %+v, %v", row, err)
	}
	dispatchCommand(t, d, msg, "/new New route")
	recent, err = repo.ListRecentPlatformChats(ctx, 10)
	if err != nil || len(recent) != 1 || recent[0].Name != "New route" || recent[0].SessionID == row.SessionID {
		t.Fatalf("recent = %+v, %v", recent, err)
	}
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
	if session, err := repo.GetSessionByID(t.Context(), second.SessionID); err != nil || session.Name != "New Chat" || session.IsTitleLocked {
		t.Fatalf("auto-created session = %+v, err = %v", session, err)
	}
	if session, err := repo.GetSessionByID(t.Context(), first.SessionID); err != nil || session.Name != "First Thread" || !session.IsTitleLocked {
		t.Fatalf("explicitly named session = %+v, err = %v", session, err)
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
	if reply := dispatchCommand(t, d, thread, "/steer Focus on the logs"); !strings.Contains(reply, "Guidance added") {
		t.Fatal(reply)
	}
	if got := <-chat.steered; got != [2]string{first.SessionID, "Focus on the logs"} {
		t.Fatalf("steering = %q", got)
	}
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

func (s *menuTestSender) SendCommandMenu(_ context.Context, _, text string, buttons [][]CommandButton, _ map[string]string) error {
	s.buttons = buttons
	if len(buttons) == 0 {
		s.items = append(s.items, text)
	}
	return nil
}

func TestPlatformSessionTitleUsageAndCompactionCommands(t *testing.T) {
	d, chat, repo := testCommandDispatcher(t)
	d.SetUsageReader(usagesvc.NewService(repo))
	message := InboundMessage{Platform: "qqbot", ConfigID: "bot", ChatID: "c2c:person", SenderID: "person"}
	if reply := dispatchCommand(t, d, message, "/start"); !strings.Contains(reply, "Welcome to SlimeBot") || !strings.Contains(reply, "/resume") {
		t.Fatal(reply)
	}
	if reply := dispatchCommand(t, d, message, "/title"); reply != "No active session." {
		t.Fatal(reply)
	}
	if reply := dispatchCommand(t, d, message, "/new"); reply != "Started a new session." {
		t.Fatal(reply)
	}
	if reply := dispatchCommand(t, d, message, "/resume"); !strings.Contains(reply, "Untitled session (current)") {
		t.Fatal(reply)
	}
	if reply := dispatchCommand(t, d, message, "/title Log analysis"); reply != "Current session title: Log analysis" {
		t.Fatal(reply)
	}
	if reply := dispatchCommand(t, d, message, "/title"); reply != "Current session title: Log analysis" {
		t.Fatal(reply)
	}
	entry, err := repo.ActivePlatformSession(t.Context(), message.conversationKey())
	if err != nil {
		t.Fatal(err)
	}
	if session, err := repo.GetSessionByID(t.Context(), entry.SessionID); err != nil || !session.IsTitleLocked {
		t.Fatalf("renamed session = %+v, err = %v", session, err)
	}
	if err := repo.RecordUsage(t.Context(), &domain.UsageRecord{ID: "request", RootSessionID: entry.SessionID,
		Provider: "anthropic", InputTokens: 10, OutputTokens: 7, CacheReadInputTokens: 3, CacheCreationInputTokens: 2, TotalTokens: 22}); err != nil {
		t.Fatal(err)
	}
	wantUsage := "Session token usage\nInput: 15\nOutput: 7\nCache read: 3\nCache write: 2\nTotal: 22\nRequests: 1"
	if got := dispatchCommand(t, d, message, "/usage"); got != wantUsage {
		t.Fatal(got)
	}
	if reply := dispatchCommand(t, d, message, "/compact"); !strings.Contains(reply, "no conversation history") {
		t.Fatal(reply)
	}
	if _, err := repo.AddMessageWithInput(t.Context(), domain.AddMessageInput{SessionID: entry.SessionID, Role: "user", Content: "chat history"}); err != nil {
		t.Fatal(err)
	}
	if reply := dispatchCommand(t, d, message, "/compress"); reply != "Conversation context compacted." {
		t.Fatal(reply)
	}
	if got := <-chat.compacted; got != [2]string{entry.SessionID, "mock-model-id"} {
		t.Fatalf("compaction = %q", got)
	}
}

func TestPlatformMenuCancelInvalidatesOtherButtons(t *testing.T) {
	d, _, repo := testCommandDispatcher(t)
	message := InboundMessage{Platform: "telegram", ConfigID: "bot", ChatID: "chat", SenderID: "person"}
	dispatchCommand(t, d, message, "/new Note")
	message.Text = "/new"
	sender := &menuTestSender{}
	if err := d.HandleInbound(t.Context(), message, sender); err != nil {
		t.Fatal(err)
	}
	if len(sender.buttons) != 1 || len(sender.buttons[0]) != 2 || sender.buttons[0][1].Label != "✕ Cancel" {
		t.Fatalf("confirmation = %+v", sender.buttons)
	}
	confirm, cancel := sender.buttons[0][0].Data, sender.buttons[0][1].Data
	if used, err := d.HandleCommandChoice(t.Context(), message, sender, cancel); !used || err != nil || len(sender.buttons) != 0 || strings.Join(sender.items, "") != "Menu closed." {
		t.Fatalf("cancel result = %v, %v, %q; buttons = %v", used, err, sender.items, sender.buttons)
	}
	if used, err := d.HandleCommandChoice(t.Context(), message, sender, confirm); used || err != nil {
		t.Fatalf("confirmation still active = %v, err = %v", used, err)
	}
	if entries, err := repo.ListPlatformSessions(t.Context(), message.conversationKey()); err != nil || len(entries) != 1 || entries[0].Name != "Note" {
		t.Fatalf("sessions after cancellation = %v, err = %v", entries, err)
	}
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

func TestPlatformMidTurnPlainTextSteersActiveTurn(t *testing.T) {
	d, chat, _ := testCommandDispatcher(t)
	thread := InboundMessage{Platform: "telegram", ConfigID: "bot", ChatID: "chat", ThreadID: "thread-1", SenderID: "owner", Text: "hold"}
	other := thread
	other.ThreadID = "thread-2"
	ended := make(chan error, 1)
	go func() { ended <- d.HandleInbound(t.Context(), thread, &contextualTestSender{}) }()
	first := <-chat.started

	if !d.HasRunningTurn(thread) || d.HasRunningTurn(other) {
		t.Fatalf("HasRunningTurn(thread)=%v, HasRunningTurn(other)=%v", d.HasRunningTurn(thread), d.HasRunningTurn(other))
	}

	// Plain text message steers the running turn without needing /steer.
	interject := thread
	interject.MessageID = "msg-42"
	if reply := dispatchCommand(t, d, interject, "Switch to checking stderr"); !strings.Contains(reply, "Guidance added") {
		t.Fatalf("plain text steer reply = %q", reply)
	}
	if got := <-chat.steered; got != [2]string{first.SessionID, "Switch to checking stderr"} {
		t.Fatalf("steered = %q", got)
	}

	// Attachments cannot be added mid-turn and should not be silently dropped.
	withMedia := thread
	withMedia.Text = "check this image too"
	mediaSender := &contextualTestSender{}
	prepareCalled := false
	if err := d.HandleInboundPrepared(t.Context(), withMedia, mediaSender, func(context.Context, *InboundMessage) error {
		prepareCalled = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if prepareCalled || len(chat.steered) != 0 || !strings.Contains(strings.Join(mediaSender.items, "\n"), "Send text only to guide it") {
		t.Fatalf("media interjection: prepareCalled=%v, steered=%d, replies=%v", prepareCalled, len(chat.steered), mediaSender.items)
	}

	// Stop the active turn and ensure HasRunningTurn clears.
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
	<-chat.stopped
	if d.HasRunningTurn(thread) {
		t.Fatal("HasRunningTurn should be false after turn ends")
	}
}

type busyExternalSteerChat struct {
	captureAttachmentChatService
	busy    bool
	steered chan [3]string
	stale   bool
	onStale func()
}

func (c *busyExternalSteerChat) RunTurn(ctx context.Context, req chatsvc.ChatTurnRequest, callbacks chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	if c.busy {
		return nil, chatsvc.ErrTurnBusy
	}
	return c.captureAttachmentChatService.RunTurn(ctx, req, callbacks)
}

func (c *busyExternalSteerChat) StopPlatformWork(string) {}

func (c *busyExternalSteerChat) SteerSession(_ context.Context, sessionID, submissionID, content string) (chatsvc.SteeringMessage, error) {
	if c.stale {
		if c.onStale != nil {
			c.onStale()
		}
		return chatsvc.SteeringMessage{}, chatsvc.ErrStaleTurn
	}
	c.steered <- [3]string{sessionID, submissionID, content}
	return chatsvc.SteeringMessage{SubmissionID: submissionID, Content: content}, nil
}

func TestPlatformMidTurnSteerHandlesCrossSurfaceBusyAndStaleRetry(t *testing.T) {
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "platform_steer_edge"))
	t.Cleanup(func() { _ = repo.Close() })
	chat := &busyExternalSteerChat{busy: true, steered: make(chan [3]string, 2)}
	models := commandModels{{ID: "mock-model-id", Name: "Default", Provider: "openai"}}
	d := NewSessionDispatcher(chat, NewApprovalBroker(), repo, models, commandSkills{})

	msg := InboundMessage{Platform: "feishu", ConfigID: "app", ChatID: "room", SenderID: "user", MessageID: "om_1"}
	// Cross-surface busy turn (e.g. Desktop/CLI running the same session) should be steered cleanly.
	if reply := dispatchCommand(t, d, msg, "Adjust the approach"); !strings.Contains(reply, "Guidance added") {
		t.Fatalf("cross-surface steer reply = %q", reply)
	}
	got := <-chat.steered
	if got[2] != "Adjust the approach" || !strings.HasPrefix(got[1], "platform:") {
		t.Fatalf("unexpected steer payload = %q", got)
	}

	// If SteerSession returns ErrStaleTurn because the active turn just ended, retry starts a fresh turn.
	chat.busy = false
	chat.stale = true
	turnCtx, _, release, _, err := d.beginPlatformTurn(t.Context(), msg)
	if err != nil || turnCtx == nil {
		t.Fatalf("beginPlatformTurn = %v", err)
	}
	chat.onStale = func() { release() }
	if reply := dispatchCommand(t, d, msg, "Start fresh after finish"); reply != "ok" {
		t.Fatalf("stale retry reply = %q, want ok", reply)
	}
}

func TestPlatformOnSteeringAppliedResetsStepText(t *testing.T) {
	chat := &scriptedPlatformChat{run: func(_ context.Context, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
		_ = cb.OnChunk("First draft before steering.")
		_ = cb.OnSteeringApplied(chatsvc.SteeringMessage{MessageID: "steer_1", Content: "check tool"})
		_ = cb.OnChunk("Checking tool now.")
		_ = cb.OnToolCallStart(chatsvc.ApprovalRequest{ToolCallID: "tc_1", ToolName: "exec"})
		return &chatsvc.ChatStreamResult{
			Answer: "First draft before steering.<!-- STEERING:steer_1 -->Checking tool now.<!-- TOOL_CALL:tc_1 -->Final answer.",
		}, nil
	}}
	d := NewDispatcher(chat, NewApprovalBroker())
	sender := &contextualTestSender{}
	if err := d.HandleInbound(t.Context(), InboundMessage{Platform: "telegram", ChatID: "room", Text: "go"}, sender); err != nil {
		t.Fatal(err)
	}
	want := []string{"Checking tool now.", "First draft before steering.", "Final answer."}
	if len(sender.items) != len(want) {
		t.Fatalf("sent = %q, want %q", sender.items, want)
	}
	for i := range want {
		if sender.items[i] != want[i] {
			t.Fatalf("sent[%d] = %q, want %q (all=%q)", i, sender.items[i], want[i], sender.items)
		}
	}
}
