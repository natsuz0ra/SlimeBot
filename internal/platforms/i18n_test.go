package platforms

import (
	"context"
	"strings"
	"testing"

	chatsvc "slimebot/internal/services/chat"
)

func TestDispatcherLanguageReader(t *testing.T) {
	d := NewDispatcher(nil, nil)
	if d.isChinese(t.Context()) || (*Dispatcher)(nil).isChinese(t.Context()) {
		t.Fatal("unconfigured dispatcher must use English")
	}
	for _, lang := range []string{"", "  ", "zh-CN", " ZH-hant ", "en-US", "fr"} {
		d.SetLanguageReader(func(context.Context) string { return lang })
		want := lang != "en-US" && lang != "fr"
		if d.isChinese(t.Context()) != want {
			t.Errorf("language = %q", lang)
		}
	}
}

func TestLocalizedPlatformCommands(t *testing.T) {
	d, _, _ := testCommandDispatcher(t)
	d.SetHomeChannelHandler(func(context.Context, string, string, *string) (string, error) { return "", nil })
	message := InboundMessage{Platform: "telegram", ChatID: "chat", SenderID: "owner"}
	for _, lang := range []string{"zh-CN", "en-US"} {
		d.SetLanguageReader(func(context.Context) string { return lang })
		for _, tt := range []struct{ command, zh, en string }{
			{"/help", "可用指令 (1/2)", "Available commands (1/2)"},
			{"/help", "/help 2 查看更多", "/help 2 for more"},
			{"/help 2", "/steer <内容> · 向正在运行的会话发送补充指令", "/steer <text> · Send guidance"},
			{"/help 9", "请使用 /help <页码>", "Use /help <page>"},
			{"/start", "欢迎使用 SlimeBot", "Welcome to SlimeBot"},
			{"/status", "状态：空闲", "State: idle"},
			{"/home", "尚未设置默认推送会话", "No default push channel"},
			{"/whoami", "权限：会话管理员", "Access: session operator"},
			{"/approve", "当前会话没有待审批的操作。", "There is no pending approval"},
			{"/model", "当前模型：Default", "Current model: Default"},
			{"/skills", "已启用的技能", "Enabled skills"},
			{"/secret", "当前会话没有等待你提供敏感信息的请求", "There is no pending secret request"},
		} {
			got := dispatchCommand(t, d, message, tt.command)
			if !strings.Contains(got, tr(lang == "zh-CN", tt.zh, tt.en)) {
				t.Errorf("%s %s: %q", lang, tt.command, got)
			}
		}
	}
}

func TestLocalizedBusyAndSteering(t *testing.T) {
	for _, lang := range []string{"zh-CN", "en-US"} {
		d, chat, _ := testCommandDispatcher(t)
		d.SetLanguageReader(func(context.Context) string { return lang })
		message := InboundMessage{Platform: "telegram", ChatID: "chat", SenderID: "owner"}
		dispatchCommand(t, d, message, "/new session")
		session, err := d.activePlatformSession(t.Context(), message.conversationKey())
		if err != nil {
			t.Fatal(err)
		}
		_, release := d.reservePlatformTurn(t.Context(), message.conversationKey(), session.SessionID, true)
		defer release()
		if got := dispatchCommand(t, d, message, "follow up"); !strings.Contains(got, tr(lang == "zh-CN", "已向正在运行的回复追加补充指令。", "Guidance added")) {
			t.Fatal(got)
		}
		if got := <-chat.steered; got[1] != "follow up" {
			t.Fatal(got)
		}
		message.AttachmentIDs = []string{"file"}
		if got := dispatchCommand(t, d, message, ""); !strings.Contains(got, tr(lang == "zh-CN", "当前会话正在回复中", "A reply is already running")) {
			t.Fatal(got)
		}
	}
}

type localizedReviewChat struct{ mockPlatformChatService }

func (localizedReviewChat) RunTurn(_ context.Context, _ chatsvc.ChatTurnRequest, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	req := chatsvc.ApprovalRequest{ToolName: "exec", ToolCallID: "test", Command: "run", RequiresApproval: true, ReviewStatus: "reviewing",
		Params: map[string]any{"reason": "Check report", "command": "touch report"}}
	if err := cb.OnToolCallStart(req); err != nil {
		return nil, err
	}
	for _, status := range []string{"approved", "needs_user"} {
		if err := cb.OnToolApprovalReview(chatsvc.ApprovalReviewEvent{ToolName: "exec", Command: "run", ReviewStatus: status}); err != nil {
			return nil, err
		}
	}
	req.ReviewStatus, req.ReviewRisk, req.ReviewReason = "needs_user", "high", "Creates a file"
	return nil, cb.OnToolApprovalRequired(req)
}

func TestLocalizedApprovalReview(t *testing.T) {
	for _, lang := range []string{"zh-CN", "en-US"} {
		d := NewDispatcher(&localizedReviewChat{}, NewApprovalBroker())
		d.SetLanguageReader(func(context.Context) string { return lang })
		for _, platform := range []string{"telegram", "irc"} {
			got := dispatchCommand(t, d, InboundMessage{Platform: platform, ChatID: "chat"}, "run")
			zh := lang == "zh-CN"
			parts := []string{
				tr(zh, "正在自动审批评审", "Automatic approval review is checking"),
				tr(zh, "自动审批已通过", "Automatic approval review approved"),
				tr(zh, "自动审批未通过，需要人工确认", "Auto-approval escalated. Manual confirmation required"),
				tr(zh, "说明: Check report", "Reason: Check report"),
				tr(zh, "命令: touch report", "Command: touch report"),
				tr(zh, "风险: high）: Creates a file", "risk: high): Creates a file"),
			}
			if platform == "irc" {
				parts = append(parts, tr(zh, "请回复 /approve 同意", "Reply /approve to approve"))
			} else {
				parts = append(parts, tr(zh, "请选择同意或拒绝", "Please choose Approve or Reject"))
			}
			for _, part := range parts {
				_, rest, ok := strings.Cut(got, part)
				if !ok {
					t.Fatalf("%s %s: missing %q in %q", lang, platform, part, got)
				}
				got = rest
			}
		}
	}
}
