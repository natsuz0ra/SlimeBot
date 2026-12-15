package platforms

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
	chatsvc "slimebot/internal/services/chat"

	"github.com/google/uuid"
)

// PlatformCommand is used by help and by native command registration.
type PlatformCommand struct {
	Name, Arguments, ChineseArguments, Description, Chinese string
	Aliases                                                 []string
	Control                                                 bool
}

var platformCommands = []PlatformCommand{
	{Name: "help", Arguments: "[page]", ChineseArguments: "[页码]", Description: "Show available commands", Chinese: "查看可用指令", Aliases: []string{"commands"}, Control: true},
	{Name: "status", Description: "Show the current session and model", Chinese: "查看当前会话和模型", Control: true},
	{Name: "new", Arguments: "[name]", ChineseArguments: "[名称]", Description: "Start a fresh session", Chinese: "新建会话", Aliases: []string{"reset"}, Control: true},
	{Name: "resume", Arguments: "[name or number]", ChineseArguments: "[名称或编号]", Description: "List or resume this chat's sessions", Chinese: "列出或恢复本聊天的会话", Control: true},
	{Name: "stop", Description: "Stop work in the current session", Chinese: "停止当前会话的任务", Control: true},
	{Name: "model", Arguments: "[model or reset]", ChineseArguments: "[模型或 reset]", Description: "Show or change the session model", Chinese: "查看或切换会话模型", Control: true},
	{Name: "reasoning", Arguments: "[level]", ChineseArguments: "[等级]", Description: "Show or change the thinking level", Chinese: "查看或修改思考等级", Aliases: []string{"think"}, Control: true},
	{Name: "home", Arguments: "[set|clear]", Description: "Show or set this chat as the platform's default push channel", Chinese: "查看或将当前会话设为默认推送会话", Aliases: []string{"sethome"}, Control: true},
	{Name: "title", Arguments: "[new title]", ChineseArguments: "[新标题]", Description: "Show or rename the current session", Chinese: "查看或修改当前会话标题", Control: true},
	{Name: "usage", Description: "Show token usage for the current session", Chinese: "查看当前会话的 Token 用量", Control: true},
	{Name: "compact", Description: "Compact the current conversation context", Chinese: "压缩当前会话的上下文", Aliases: []string{"compress"}},
	{Name: "steer", Arguments: "<text>", ChineseArguments: "<内容>", Description: "Send guidance to the running turn", Chinese: "向正在运行的会话发送补充指令", Control: true},
	{Name: "retry", Description: "Retry the latest user message", Chinese: "重试最近的用户消息"},
	{Name: "skills", Description: "List enabled skills", Chinese: "列出已启用的技能", Control: true},
	{Name: "skill", Arguments: "<name> [task]", ChineseArguments: "<名称> [任务]", Description: "Use an enabled skill", Chinese: "使用已启用的技能"},
	{Name: "approve", Description: "Approve the latest pending tool call", Chinese: "同意最近的工具审批", Control: true},
	{Name: "deny", Description: "Reject the latest pending tool call", Chinese: "拒绝最近的工具审批", Control: true},
	{Name: "whoami", Description: "Show your chat identity and command access", Chinese: "查看身份和指令权限", Control: true},
	{Name: "start", Arguments: "[payload]", ChineseArguments: "[参数]", Description: "Start the bot", Chinese: "打开机器人", Control: true},
}

func PlatformCommands() []PlatformCommand { return platformCommands }

func commandWelcome(zh bool) string {
	return tr(zh, "欢迎使用 SlimeBot！发送消息即可开始。\n"+
		"/help · 查看可用指令\n/status · 查看会话状态\n/model · 选择模型\n"+
		"/reasoning · 设置思考等级\n/new · 新建会话\n/resume · 恢复会话",
		"Welcome to SlimeBot! Send a message to begin.\n"+
			"/help · Commands\n/status · Session status\n/model · Choose a model\n"+
			"/reasoning · Thinking level\n/new · Start a session\n/resume · Return to a session")
}

var commandToken = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,31}$`)

func parseCommand(text string) (name, args string) {
	text = strings.TrimSpace(text)
	if text == "/" {
		return "help", ""
	}
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	name = text[1:]
	if i := strings.IndexFunc(name, unicode.IsSpace); i >= 0 {
		name, args = name[:i], strings.TrimSpace(name[i:])
	}
	if !commandToken.MatchString(name) {
		return "", ""
	}
	return strings.ToLower(name), args
}

func findCommand(name string) (PlatformCommand, bool) {
	for _, entry := range platformCommands {
		if entry.Name == name {
			return entry, true
		}
		for _, alias := range entry.Aliases {
			if alias == name {
				return entry, true
			}
		}
	}
	return PlatformCommand{}, false
}

func IsControlCommand(text string) bool {
	if _, ok := ApprovalCommand(text); ok {
		return true
	}
	name, _ := parseCommand(text)
	command, _ := findCommand(name)
	return command.Control
}

func commandHelp(arg string, zh bool) string {
	const pageSize = 10
	pages := (len(platformCommands) + pageSize - 1) / pageSize
	page := 1
	if arg != "" {
		var err error
		page, err = strconv.Atoi(arg)
		if err != nil || page < 1 || page > pages {
			return fmt.Sprintf(tr(zh, "请使用 /help <页码>，页码范围为 1–%d。", "Use /help <page>. Pages: 1–%d."), pages)
		}
	}
	lines := []string{fmt.Sprintf(tr(zh, "可用指令 (%d/%d)", "Available commands (%d/%d)"), page, pages)}
	for _, cmd := range platformCommands[(page-1)*pageSize : min(page*pageSize, len(platformCommands))] {
		args := cmd.Arguments
		if zh && cmd.ChineseArguments != "" {
			args = cmd.ChineseArguments
		}
		lines = append(lines, strings.TrimSpace("/"+cmd.Name+" "+args)+" · "+tr(zh, cmd.Chinese, cmd.Description))
	}
	if page < pages {
		lines = append(lines, fmt.Sprintf(tr(zh, "/help %d 查看更多", "/help %d for more"), page+1))
	}
	return strings.Join(lines, "\n")
}

type commandResult struct {
	handled     bool
	text        string
	prompt      string
	sessionID   string
	menu        [][]commandOption
	snapshot    domain.PlatformSession
	afterUnlock func() (commandResult, error)
}

func commandReply(text string) commandResult { return commandResult{handled: true, text: text} }

type commandRequest struct {
	zh      bool
	message InboundMessage
	key     string
	name    string
	arg     string
	buttons bool
	current domain.PlatformSession
}

func (q commandRequest) allowed() bool {
	return q.message.canRunCommand == nil || q.message.canRunCommand(q.name)
}

func (d *Dispatcher) handleCommand(ctx context.Context, message InboundMessage, sender OutboundSender, name, arg string, hasMedia, zh bool) (commandResult, error) {
	if message.choice != nil && message.choice.name == "cancel" {
		return commandReply(tr(zh, "菜单已关闭。", "Menu closed.")), nil
	}
	command, known := findCommand(name)
	if !known && (hasMedia || len(message.AttachmentIDs) != 0) {
		return commandResult{}, nil
	}
	menuSender, buttons := sender.(CommandMenuSender)
	q := commandRequest{zh: zh, message: message, key: message.conversationKey(), name: name, arg: arg, buttons: buttons}
	if known {
		q.name = command.Name
		if command.Arguments == "" && arg != "" {
			return commandReply(fmt.Sprintf(tr(zh, "请直接使用 /%s，无需参数。", "Use /%s without arguments."), q.name)), nil
		}
	}
	if !known || q.name == "skill" || q.name == "skills" {
		return d.skillCommand(q, known)
	}
	switch q.name {
	case "help":
		return commandReply(commandHelp(arg, zh)), nil
	case "start":
		return commandReply(commandWelcome(zh)), nil
	case "home":
		if name == "sethome" && q.arg == "" {
			q.arg = "set"
		}
		return d.homeCommand(ctx, q)
	case "whoami":
		access := tr(zh, "聊天成员", "chat member")
		if message.commandAdmin || !message.IsGroup {
			access = tr(zh, "会话管理员", "session operator")
		}
		return commandReply(fmt.Sprintf(tr(zh, "用户：%s\n聊天：%s\n权限：%s", "User: %s\nChat: %s\nAccess: %s"), message.SenderID, message.ChatID, access)), nil
	}

	d.mu.Lock()
	result, err := d.runSessionCommand(ctx, q)
	var menu [][]CommandButton
	if err == nil && len(result.menu) != 0 {
		menu = d.issueCommandMenu(q.message, result.snapshot, result.menu)
	}
	d.mu.Unlock()
	if err == nil && result.afterUnlock != nil {
		return result.afterUnlock()
	}
	if len(menu) != 0 {
		return commandReply(""), menuSender.SendCommandMenu(ctx, message.ChatID, result.text, menu, message.Metadata)
	}
	return result, err
}

func (d *Dispatcher) homeCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	hint := tr(q.zh, "使用 /home set 将当前聊天设为默认推送会话，或使用 /home clear 清除设置。", "Use /home set here to bind this chat, or /home clear to remove the default.")
	chatID := strings.TrimSpace(q.message.ChatID)
	var update *string
	switch strings.ToLower(q.arg) {
	case "":
	case "set":
		update = &chatID
	case "clear", "reset", "off":
		empty := ""
		update = &empty
	default:
		return commandReply(hint), nil
	}
	if update != nil && !q.allowed() {
		return commandReply(tr(q.zh, "你无权在此聊天中使用 /home。", "You do not have permission to use /home in this chat.")), nil
	}
	if d.homeChannel == nil {
		return commandReply(tr(q.zh, "默认推送会话功能不可用。", "The default push channel is unavailable.")), nil
	}
	current, err := d.homeChannel(ctx, q.message.Platform, q.message.ConfigID, update)
	if errors.Is(err, apperrors.ErrNotFound) {
		return commandReply(tr(q.zh, "消息平台配置不可用。", "The platform configuration is unavailable.")), nil
	}
	if err != nil {
		return commandResult{}, err
	}
	if update != nil {
		if *update == "" {
			return commandReply(tr(q.zh, "已清除默认推送会话。", "Cleared the default push channel.")), nil
		}
		return commandReply(fmt.Sprintf(tr(q.zh, "已将默认推送会话设为 %s。", "Default push channel set to %s."), chatID)), nil
	}
	switch current {
	case "":
		return commandReply(tr(q.zh, "尚未设置默认推送会话。\n", "No default push channel is configured.\n") + hint), nil
	case chatID:
		return commandReply(tr(q.zh, "当前聊天是默认推送会话：", "This chat is the default push channel: ") + current + "\n" + hint), nil
	default:
		return commandReply(tr(q.zh, "默认推送会话：", "Default push channel: ") + current + tr(q.zh, "\n当前聊天不是默认推送会话。\n", "\nThis chat is not the default.\n") + hint), nil
	}
}

func (d *Dispatcher) runSessionCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	current, err := d.activePlatformSession(ctx, q.key)
	if err != nil {
		return commandResult{}, err
	}
	q.current = current
	if choice := q.message.choice; choice != nil && (choice.sessionID != current.SessionID || choice.revision != current.Revision) {
		return commandReply(tr(q.zh, "菜单已过期，请重新发送指令。", "This menu has expired. Open the command again.")), nil
	}
	switch q.name {
	case "status":
		return d.statusCommand(ctx, q)
	case "model", "reasoning":
		return d.modelCommand(ctx, q)
	case "usage":
		return d.usageCommand(ctx, q)
	case "title":
		if q.arg == "" {
			return d.titleCommand(ctx, q)
		}
	}
	if q.name == "resume" && q.arg == "" && q.message.choice == nil {
		return d.resumeCommand(ctx, q)
	}
	if !q.allowed() {
		return commandReply(fmt.Sprintf(tr(q.zh, "你无权在此聊天中使用 /%s。", "You do not have permission to use /%s in this chat."), q.name)), nil
	}
	if q.name == "stop" {
		if current.SessionID == "" {
			return commandReply(tr(q.zh, "当前没有活动会话。", "No active session.")), nil
		}
		if running := d.running[q.key]; running != nil {
			running.cancel()
		}
		d.stopWork(current.SessionID)
		return commandReply(tr(q.zh, "已请求停止当前会话的任务。", "Stop requested for this session.")), nil
	}
	if q.name == "steer" {
		return d.steerCommand(ctx, q)
	}
	if d.running[q.key] != nil {
		return commandReply(tr(q.zh, "当前会话正在回复中，请稍候或使用 /stop 停止。", "A reply is already running in this chat. Wait or use /stop.")), nil
	}
	switch q.name {
	case "new":
		return d.newCommand(ctx, q)
	case "resume":
		return d.resumeCommand(ctx, q)
	case "title":
		return d.titleCommand(ctx, q)
	case "compact":
		return d.compactCommand(ctx, q)
	case "retry":
		if current.SessionID == "" {
			return commandReply(tr(q.zh, "没有可重试的消息。", "No message to retry.")), nil
		}
		last, err := d.sessions.LatestPlatformUserMessage(ctx, current.SessionID)
		if errors.Is(err, apperrors.ErrNotFound) || err == nil && strings.TrimSpace(last.Content) == "" {
			return commandReply(tr(q.zh, "没有可重试的文本，请重新发送消息及附件。", "No text to retry. Send the message again with any attachments.")), nil
		}
		result := commandResult{prompt: last.Content, sessionID: current.SessionID}
		if last.AttachmentsJSON != "" && last.AttachmentsJSON != "[]" {
			result.text = tr(q.zh, "正在重试文本消息，之前的附件已失效。", "Retrying the text. Previous attachments are no longer staged.")
		}
		return result, err
	default:
		return commandReply(tr(q.zh, "使用 /help 查看可用指令。", "Use /help for available commands.")), nil
	}
}

func (d *Dispatcher) statusCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	modelID, err := d.platformModel(ctx, q.current)
	if err != nil && !errors.Is(err, apperrors.ErrNotFound) {
		return commandResult{}, err
	}
	modelName := tr(q.zh, "未配置", "not configured")
	if modelID != "" {
		model, err := d.models.Get(ctx, modelID)
		if err != nil {
			return commandResult{}, err
		}
		modelName = model.Name
	}
	thinking, approval, err := d.chat.ResolvePlatformRuntimeSettings(ctx)
	if q.current.ThinkingLevel != "" {
		thinking = q.current.ThinkingLevel
	}
	session, state := q.current.SessionID, tr(q.zh, "空闲", "idle")
	if session == "" {
		session = tr(q.zh, "无", "none")
	}
	if d.running[q.key] != nil {
		state = tr(q.zh, "运行中", "running")
	}
	return commandReply(fmt.Sprintf(tr(q.zh, "平台：%s\n会话：%s\n模型：%s\n思考等级：%s\n审批模式：%s\n状态：%s", "Platform: %s\nSession: %s\nModel: %s\nThinking level: %s\nApproval mode: %s\nState: %s"),
		q.message.Platform, session, modelName, thinking, approval, state)), err
}

func (d *Dispatcher) newCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	name := q.arg
	confirmed := q.message.choice != nil
	flag, rest, _ := strings.Cut(name, " ")
	switch flag {
	case "now", "--yes", "-y":
		name, confirmed = strings.TrimSpace(rest), true
	}
	if q.buttons && q.current.SessionID != "" && !confirmed {
		return commandResult{handled: true, text: tr(q.zh, "要新建会话吗？可使用 /resume 返回当前会话。", "Start a fresh session? You can return with /resume."), snapshot: q.current,
			menu: [][]commandOption{{{label: tr(q.zh, "新建会话", "Start new session"), name: "new", arg: name}, cancelCommandOption(q.zh)}}}, nil
	}
	name = platformSessionName(name)
	if _, err := d.sessions.CreatePlatformSession(ctx, q.key, q.message.Platform, name); err != nil {
		return commandResult{}, err
	}
	if name != "" {
		return commandReply(tr(q.zh, "已新建会话：", "Started a new session: ") + name), nil
	}
	return commandReply(tr(q.zh, "已新建会话。", "Started a new session.")), nil
}

func (d *Dispatcher) resumeCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	entries, err := d.sessions.ListPlatformSessions(ctx, q.key)
	if err != nil {
		return commandResult{}, err
	}
	if len(entries) == 0 {
		return commandReply(tr(q.zh, "此聊天暂无会话，使用 /new 新建会话。", "No sessions in this chat. Use /new to start one.")), nil
	}
	if q.arg == "" {
		if q.buttons && q.allowed() {
			var options []commandOption
			for _, entry := range entries {
				label := platformSessionLabel(entry.Name, q.zh)
				if entry.Active {
					label += " ✓"
				}
				options = append(options, commandOption{label: label, name: "resume", arg: entry.SessionID})
			}
			return pagedCommandMenu(q, tr(q.zh, "请选择会话。", "Choose a session."), options), nil
		}
		lines := []string{tr(q.zh, "此聊天中的会话", "Sessions in this chat")}
		for i, entry := range entries[:min(len(entries), 30)] {
			name := platformSessionLabel(entry.Name, q.zh)
			if entry.Active {
				name += tr(q.zh, "（当前）", " (current)")
			}
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, name))
		}
		return commandReply(strings.Join(lines, "\n")), nil
	}
	var matches []domain.PlatformSessionEntry
	if index, err := strconv.Atoi(q.arg); err == nil && index > 0 && index <= len(entries) {
		matches = entries[index-1 : index]
	} else {
		for _, entry := range entries {
			if q.arg == entry.SessionID || strings.EqualFold(q.arg, entry.Name) {
				matches = append(matches, entry)
			}
		}
	}
	if len(matches) != 1 {
		return commandReply(tr(q.zh, "找不到会话或存在重名，请使用 /resume 选择会话。", "Session missing or ambiguous. Use /resume to choose one.")), nil
	}
	entry := matches[0]
	if !entry.Active {
		if err := d.sessions.ActivatePlatformSession(ctx, q.key, entry.SessionID); err != nil {
			return commandResult{}, err
		}
	}
	return commandReply(tr(q.zh, "当前会话：", "Current session: ") + platformSessionLabel(entry.Name, q.zh)), nil
}

func (d *Dispatcher) titleCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	if q.current.SessionID == "" {
		return commandReply(tr(q.zh, "当前没有活动会话。", "No active session.")), nil
	}
	titles, ok := d.sessions.(platformSessionTitles)
	if !ok {
		return commandReply(tr(q.zh, "会话标题功能不可用。", "Session titles are unavailable.")), nil
	}
	if q.arg != "" {
		if err := titles.RenamePlatformSession(ctx, q.current.SessionID, platformSessionName(q.arg)); err != nil {
			return commandResult{}, err
		}
	}
	session, err := titles.GetSessionByID(ctx, q.current.SessionID)
	if errors.Is(err, apperrors.ErrNotFound) {
		return commandReply(tr(q.zh, "当前没有活动会话。", "No active session.")), nil
	}
	if err != nil {
		return commandResult{}, err
	}
	return commandReply(tr(q.zh, "当前会话标题：", "Current session title: ") + session.Name), nil
}

func (d *Dispatcher) usageCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	sessionID := q.current.SessionID
	if sessionID == "" {
		return commandReply(tr(q.zh, "当前没有活动会话。", "No active session.")), nil
	}
	if d.usage == nil {
		return commandReply(tr(q.zh, "暂时无法获取 Token 用量。", "Token usage is unavailable.")), nil
	}
	items, err := d.usage.Summary(ctx, domain.UsageQuery{GroupBy: domain.UsageGroupBySession, RootSessionID: sessionID})
	if err != nil {
		return commandResult{}, err
	}
	var usage domain.UsageSummary
	if len(items) != 0 {
		usage = items[0]
	}
	return commandReply(fmt.Sprintf(tr(q.zh, "会话 Token 用量\n输入：%d\n输出：%d\n缓存读取：%d\n缓存写入：%d\n总计：%d\n请求次数：%d", "Session token usage\nInput: %d\nOutput: %d\nCache read: %d\nCache write: %d\nTotal: %d\nRequests: %d"),
		usage.TotalInputTokens, usage.OutputTokens, usage.CacheReadInputTokens, usage.CacheCreationInputTokens, usage.TotalTokens, usage.RequestCount)), nil
}

func (d *Dispatcher) compactCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	if q.current.SessionID == "" {
		return commandReply(tr(q.zh, "当前没有活动会话。", "No active session.")), nil
	}
	compactor, ok := d.chat.(platformContextCompactor)
	if !ok {
		return commandReply(tr(q.zh, "上下文压缩功能不可用。", "Context compaction is unavailable.")), nil
	}
	if _, err := d.sessions.LatestPlatformUserMessage(ctx, q.current.SessionID); err != nil {
		if errors.Is(err, apperrors.ErrNotFound) {
			return commandReply(tr(q.zh, "暂无可压缩的会话记录。", "There is no conversation history to compact yet.")), nil
		}
		return commandResult{}, err
	}
	model, err := d.platformModel(ctx, q.current)
	if errors.Is(err, apperrors.ErrNotFound) {
		return commandReply(tr(q.zh, "尚未配置模型，请在设置中添加模型。", "No model is configured. Add a model in settings.")), nil
	}
	if err != nil {
		return commandResult{}, err
	}
	compactCtx, release := d.reservePlatformTurn(ctx, q.key, q.current.SessionID, false)
	return commandResult{afterUnlock: func() (commandResult, error) {
		defer release()
		result, err := compactor.CompactContext(compactCtx, q.current.SessionID, model)
		switch {
		case compactCtx.Err() != nil:
			return commandReply(""), nil
		case errors.Is(err, chatsvc.ErrTurnBusy):
			return commandReply(tr(q.zh, "当前会话正在回复中，请等待回复结束后重试。", "A reply is already running in this session. Try again when it finishes.")), nil
		case err != nil:
			return commandResult{}, err
		case result.Compacted:
			return commandReply(tr(q.zh, "已压缩会话上下文。", "Conversation context compacted.")), nil
		default:
			return commandReply(tr(q.zh, "当前会话记录无需压缩。", "No conversation history needed compaction.")), nil
		}
	}}, nil
}

func (d *Dispatcher) steerCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	if q.arg == "" {
		return commandReply(tr(q.zh, "使用 /steer <内容> 向正在运行的回复追加补充指令。", "Use /steer <text> to guide the running turn.")), nil
	}
	steerer, ok := d.chat.(platformTurnSteerer)
	if !ok {
		return commandReply(tr(q.zh, "暂时无法追加补充指令。", "Turn steering is unavailable.")), nil
	}
	if q.current.SessionID == "" {
		return commandReply(tr(q.zh, "当前没有正在运行的回复。", "There is no running turn to steer.")), nil
	}
	return commandResult{afterUnlock: func() (commandResult, error) {
		_, err := steerer.SteerSession(ctx, q.current.SessionID, uuid.NewString(), q.arg)
		if errors.Is(err, chatsvc.ErrStaleTurn) {
			return commandReply(tr(q.zh, "当前没有可接收补充指令的回复。", "There is no running turn accepting guidance.")), nil
		}
		return commandReply(tr(q.zh, "已向正在运行的回复追加补充指令。", "Guidance added to the running turn.")), err
	}}, nil
}

var skillSlugSeparator = regexp.MustCompile(`[^a-z0-9_-]+`)

func (d *Dispatcher) skillCommand(q commandRequest, known bool) (commandResult, error) {
	_, skills, err := d.skills.BuildCatalogPrompt()
	if err != nil {
		return commandResult{}, err
	}
	skills = slices.DeleteFunc(slices.Clone(skills), func(skill domain.Skill) bool { return skill.Hidden })
	if q.name == "skills" {
		lines := []string{tr(q.zh, "已启用的技能", "Enabled skills")}
		for _, skill := range skills {
			lines = append(lines, "• "+skill.Name)
		}
		if len(lines) == 1 {
			return commandReply(tr(q.zh, "暂无已启用的技能。", "No enabled skills.")), nil
		}
		return commandReply(strings.Join(lines, "\n")), nil
	}
	var selected, task string
	if known {
		arg := strings.ToLower(q.arg)
		for _, skill := range skills {
			name := strings.ToLower(skill.Name)
			if len(name) > len(selected) && (arg == name || strings.HasPrefix(arg, name+" ")) {
				selected, task = skill.Name, strings.TrimSpace(q.arg[len(skill.Name):])
			}
		}
	} else {
		for _, skill := range skills {
			slug := strings.Trim(skillSlugSeparator.ReplaceAllString(strings.ToLower(skill.Name), "-"), "-")
			if q.name == slug {
				if selected != "" {
					return commandReply(tr(q.zh, "技能名称有歧义，请使用 /skill <名称>。", "Skill name is ambiguous. Use /skill <name>.")), nil
				}
				selected, task = skill.Name, q.arg
			}
		}
	}
	if selected == "" {
		if known {
			return commandReply(tr(q.zh, "使用 /skills 查看已启用的技能，再使用 /skill <名称> [任务]。", "Use /skills to find an enabled skill, then /skill <name> [task].")), nil
		}
		return commandReply(tr(q.zh, "未知指令，使用 /help 查看可用指令。", "Unknown command. Use /help for available commands.")), nil
	}
	q.name = "skill"
	if !q.allowed() {
		return commandReply(tr(q.zh, "你无权在此聊天中使用技能指令。", "You do not have permission to run skill commands in this chat.")), nil
	}
	if task == "" {
		return commandResult{prompt: fmt.Sprintf(tr(q.zh, "使用 %q 技能。", "Use the %q skill."), selected)}, nil
	}
	return commandResult{prompt: fmt.Sprintf(tr(q.zh, "使用 %q 技能完成以下任务：\n%s", "Use the %q skill for the following task:\n%s"), selected, task)}, nil
}
