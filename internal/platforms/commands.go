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
	Name, Arguments, Description, Chinese string
	Aliases                               []string
	Control                               bool
}

var platformCommands = []PlatformCommand{
	{Name: "help", Arguments: "[page]", Description: "Show available commands", Chinese: "查看可用指令", Aliases: []string{"commands"}, Control: true},
	{Name: "status", Description: "Show the current session and model", Chinese: "查看当前会话和模型", Control: true},
	{Name: "new", Arguments: "[name]", Description: "Start a fresh session", Chinese: "新建会话", Aliases: []string{"reset"}, Control: true},
	{Name: "resume", Arguments: "[name or number]", Description: "List or resume this chat's sessions", Chinese: "列出或恢复本聊天的会话", Control: true},
	{Name: "stop", Description: "Stop work in the current session", Chinese: "停止当前会话的任务", Control: true},
	{Name: "model", Arguments: "[model or reset]", Description: "Show or change the session model", Chinese: "查看或切换会话模型", Control: true},
	{Name: "reasoning", Arguments: "[level]", Description: "Show or change the thinking level", Chinese: "查看或修改思考等级", Aliases: []string{"think"}, Control: true},
	{Name: "home", Arguments: "[set|clear]", Description: "Show or set this chat as the platform's default push channel", Chinese: "查看或将当前会话设为默认推送会话", Aliases: []string{"sethome"}, Control: true},
	{Name: "title", Arguments: "[new title]", Description: "Show or rename the current session", Chinese: "查看或修改当前会话标题", Control: true},
	{Name: "usage", Description: "Show token usage for the current session", Chinese: "查看当前会话的 Token 用量", Control: true},
	{Name: "compact", Description: "Compact the current conversation context", Chinese: "压缩当前会话的上下文", Aliases: []string{"compress"}},
	{Name: "steer", Arguments: "<text>", Description: "Send guidance to the running turn", Chinese: "向正在运行的会话发送补充指令", Control: true},
	{Name: "retry", Description: "Retry the latest user message", Chinese: "重试最近的用户消息"},
	{Name: "skills", Description: "List enabled skills", Chinese: "列出已启用的技能", Control: true},
	{Name: "skill", Arguments: "<name> [task]", Description: "Use an enabled skill", Chinese: "使用已启用的技能"},
	{Name: "approve", Description: "Approve the latest pending tool call", Chinese: "同意最近的工具审批", Control: true},
	{Name: "deny", Description: "Reject the latest pending tool call", Chinese: "拒绝最近的工具审批", Control: true},
	{Name: "whoami", Description: "Show your chat identity and command access", Chinese: "查看身份和指令权限", Control: true},
	{Name: "start", Arguments: "[payload]", Description: "Start the bot", Chinese: "打开机器人", Control: true},
}

func PlatformCommands() []PlatformCommand { return platformCommands }

const commandWelcome = "Welcome to SlimeBot! Send a message to begin.\n" +
	"/help · Commands\n/status · Session status\n/model · Choose a model\n" +
	"/reasoning · Thinking level\n/new · Start a session\n/resume · Return to a session"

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

func commandHelp(arg string) string {
	const pageSize = 10
	pages := (len(platformCommands) + pageSize - 1) / pageSize
	page := 1
	if arg != "" {
		var err error
		page, err = strconv.Atoi(arg)
		if err != nil || page < 1 || page > pages {
			return fmt.Sprintf("Use /help <page>. Pages: 1–%d.", pages)
		}
	}
	lines := []string{fmt.Sprintf("Available commands (%d/%d)", page, pages)}
	for _, cmd := range platformCommands[(page-1)*pageSize : min(page*pageSize, len(platformCommands))] {
		lines = append(lines, strings.TrimSpace("/"+cmd.Name+" "+cmd.Arguments)+" · "+cmd.Description)
	}
	if page < pages {
		lines = append(lines, fmt.Sprintf("/help %d for more", page+1))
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

func (d *Dispatcher) handleCommand(ctx context.Context, message InboundMessage, sender OutboundSender, name, arg string, hasMedia bool) (commandResult, error) {
	if message.choice != nil && message.choice.name == cancelCommandOption.name {
		return commandReply("Menu closed."), nil
	}
	command, known := findCommand(name)
	if !known && (hasMedia || len(message.AttachmentIDs) != 0) {
		return commandResult{}, nil
	}
	menuSender, buttons := sender.(CommandMenuSender)
	q := commandRequest{message: message, key: message.conversationKey(), name: name, arg: arg, buttons: buttons}
	if known {
		q.name = command.Name
		if command.Arguments == "" && arg != "" {
			return commandReply("Use /" + q.name + " without arguments."), nil
		}
	}
	if !known || q.name == "skill" || q.name == "skills" {
		return d.skillCommand(q, known)
	}
	switch q.name {
	case "help":
		return commandReply(commandHelp(arg)), nil
	case "start":
		return commandReply(commandWelcome), nil
	case "home":
		if name == "sethome" && q.arg == "" {
			q.arg = "set"
		}
		return d.homeCommand(ctx, q)
	case "whoami":
		access := "chat member"
		if message.commandAdmin || !message.IsGroup {
			access = "session operator"
		}
		return commandReply(fmt.Sprintf("User: %s\nChat: %s\nAccess: %s", message.SenderID, message.ChatID, access)), nil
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
	const hint = "Use /home set here to bind this chat, or /home clear to remove the default."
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
		return commandReply("You do not have permission to use /home in this chat."), nil
	}
	if d.homeChannel == nil {
		return commandReply("The default push channel is unavailable."), nil
	}
	current, err := d.homeChannel(ctx, q.message.Platform, q.message.ConfigID, update)
	if errors.Is(err, apperrors.ErrNotFound) {
		return commandReply("The platform configuration is unavailable."), nil
	}
	if err != nil {
		return commandResult{}, err
	}
	if update != nil {
		if *update == "" {
			return commandReply("Cleared the default push channel."), nil
		}
		return commandReply("Default push channel set to " + chatID + "."), nil
	}
	switch current {
	case "":
		return commandReply("No default push channel is configured.\n" + hint), nil
	case chatID:
		return commandReply("This chat is the default push channel: " + current + "\n" + hint), nil
	default:
		return commandReply("Default push channel: " + current + "\nThis chat is not the default.\n" + hint), nil
	}
}

func (d *Dispatcher) runSessionCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	current, err := d.activePlatformSession(ctx, q.key)
	if err != nil {
		return commandResult{}, err
	}
	q.current = current
	if choice := q.message.choice; choice != nil && (choice.sessionID != current.SessionID || choice.revision != current.Revision) {
		return commandReply("This menu has expired. Open the command again."), nil
	}
	switch q.name {
	case "status":
		return d.statusCommand(ctx, q)
	case "model", "reasoning":
		return d.modelCommand(ctx, q)
	case "usage":
		return d.usageCommand(ctx, q.current.SessionID)
	case "title":
		if q.arg == "" {
			return d.titleCommand(ctx, q)
		}
	}
	if q.name == "resume" && q.arg == "" && q.message.choice == nil {
		return d.resumeCommand(ctx, q)
	}
	if !q.allowed() {
		return commandReply("You do not have permission to use /" + q.name + " in this chat."), nil
	}
	if q.name == "stop" {
		if current.SessionID == "" {
			return commandReply("No active session."), nil
		}
		if running := d.running[q.key]; running != nil {
			running.cancel()
		}
		d.stopWork(current.SessionID)
		return commandReply("Stop requested for this session."), nil
	}
	if q.name == "steer" {
		return d.steerCommand(ctx, q)
	}
	if d.running[q.key] != nil {
		return commandReply("A reply is already running in this chat. Wait or use /stop."), nil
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
			return commandReply("No message to retry."), nil
		}
		last, err := d.sessions.LatestPlatformUserMessage(ctx, current.SessionID)
		if errors.Is(err, apperrors.ErrNotFound) || err == nil && strings.TrimSpace(last.Content) == "" {
			return commandReply("No text to retry. Send the message again with any attachments."), nil
		}
		result := commandResult{prompt: last.Content, sessionID: current.SessionID}
		if last.AttachmentsJSON != "" && last.AttachmentsJSON != "[]" {
			result.text = "Retrying the text. Previous attachments are no longer staged."
		}
		return result, err
	default:
		return commandReply("Use /help for available commands."), nil
	}
}

func (d *Dispatcher) statusCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	modelID, err := d.platformModel(ctx, q.current)
	if err != nil && !errors.Is(err, apperrors.ErrNotFound) {
		return commandResult{}, err
	}
	modelName := "not configured"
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
	session, state := q.current.SessionID, "idle"
	if session == "" {
		session = "none"
	}
	if d.running[q.key] != nil {
		state = "running"
	}
	return commandReply(fmt.Sprintf("Platform: %s\nSession: %s\nModel: %s\nThinking level: %s\nApproval mode: %s\nState: %s",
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
		return commandResult{handled: true, text: "Start a fresh session? You can return with /resume.", snapshot: q.current,
			menu: [][]commandOption{{{label: "Start new session", name: "new", arg: name}, cancelCommandOption}}}, nil
	}
	name = platformSessionName(name)
	if _, err := d.sessions.CreatePlatformSession(ctx, q.key, q.message.Platform, name); err != nil {
		return commandResult{}, err
	}
	if name != "" {
		return commandReply("Started a new session: " + name), nil
	}
	return commandReply("Started a new session."), nil
}

func (d *Dispatcher) resumeCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	entries, err := d.sessions.ListPlatformSessions(ctx, q.key)
	if err != nil {
		return commandResult{}, err
	}
	if len(entries) == 0 {
		return commandReply("No sessions in this chat. Use /new to start one."), nil
	}
	if q.arg == "" {
		if q.buttons && q.allowed() {
			var options []commandOption
			for _, entry := range entries {
				label := platformSessionLabel(entry.Name)
				if entry.Active {
					label += " ✓"
				}
				options = append(options, commandOption{label: label, name: "resume", arg: entry.SessionID})
			}
			return pagedCommandMenu(q, "Choose a session.", options), nil
		}
		lines := []string{"Sessions in this chat"}
		for i, entry := range entries[:min(len(entries), 30)] {
			name := platformSessionLabel(entry.Name)
			if entry.Active {
				name += " (current)"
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
		return commandReply("Session missing or ambiguous. Use /resume to choose one."), nil
	}
	entry := matches[0]
	if !entry.Active {
		if err := d.sessions.ActivatePlatformSession(ctx, q.key, entry.SessionID); err != nil {
			return commandResult{}, err
		}
	}
	return commandReply("Current session: " + platformSessionLabel(entry.Name)), nil
}

func (d *Dispatcher) titleCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	if q.current.SessionID == "" {
		return commandReply("No active session."), nil
	}
	titles, ok := d.sessions.(platformSessionTitles)
	if !ok {
		return commandReply("Session titles are unavailable."), nil
	}
	if q.arg != "" {
		if err := titles.RenamePlatformSession(ctx, q.current.SessionID, platformSessionName(q.arg)); err != nil {
			return commandResult{}, err
		}
	}
	session, err := titles.GetSessionByID(ctx, q.current.SessionID)
	if errors.Is(err, apperrors.ErrNotFound) {
		return commandReply("No active session."), nil
	}
	if err != nil {
		return commandResult{}, err
	}
	return commandReply("Current session title: " + session.Name), nil
}

func (d *Dispatcher) usageCommand(ctx context.Context, sessionID string) (commandResult, error) {
	if sessionID == "" {
		return commandReply("No active session."), nil
	}
	if d.usage == nil {
		return commandReply("Token usage is unavailable."), nil
	}
	items, err := d.usage.Summary(ctx, domain.UsageQuery{GroupBy: domain.UsageGroupBySession, RootSessionID: sessionID})
	if err != nil {
		return commandResult{}, err
	}
	var usage domain.UsageSummary
	if len(items) != 0 {
		usage = items[0]
	}
	return commandReply(fmt.Sprintf("Session token usage\nInput: %d\nOutput: %d\nCache read: %d\nCache write: %d\nTotal: %d\nRequests: %d",
		usage.TotalInputTokens, usage.OutputTokens, usage.CacheReadInputTokens, usage.CacheCreationInputTokens, usage.TotalTokens, usage.RequestCount)), nil
}

func (d *Dispatcher) compactCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	if q.current.SessionID == "" {
		return commandReply("No active session."), nil
	}
	compactor, ok := d.chat.(platformContextCompactor)
	if !ok {
		return commandReply("Context compaction is unavailable."), nil
	}
	if _, err := d.sessions.LatestPlatformUserMessage(ctx, q.current.SessionID); err != nil {
		if errors.Is(err, apperrors.ErrNotFound) {
			return commandReply("There is no conversation history to compact yet."), nil
		}
		return commandResult{}, err
	}
	model, err := d.platformModel(ctx, q.current)
	if errors.Is(err, apperrors.ErrNotFound) {
		return commandReply("No model is configured. Add a model in settings."), nil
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
			return commandReply("A reply is already running in this session. Try again when it finishes."), nil
		case err != nil:
			return commandResult{}, err
		case result.Compacted:
			return commandReply("Conversation context compacted."), nil
		default:
			return commandReply("No conversation history needed compaction."), nil
		}
	}}, nil
}

func (d *Dispatcher) steerCommand(ctx context.Context, q commandRequest) (commandResult, error) {
	if q.arg == "" {
		return commandReply("Use /steer <text> to guide the running turn."), nil
	}
	steerer, ok := d.chat.(platformTurnSteerer)
	if !ok {
		return commandReply("Turn steering is unavailable."), nil
	}
	if q.current.SessionID == "" {
		return commandReply("There is no running turn to steer."), nil
	}
	return commandResult{afterUnlock: func() (commandResult, error) {
		_, err := steerer.SteerSession(ctx, q.current.SessionID, uuid.NewString(), q.arg)
		if errors.Is(err, chatsvc.ErrStaleTurn) {
			return commandReply("There is no running turn accepting guidance."), nil
		}
		return commandReply("Guidance added to the running turn."), err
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
		lines := []string{"Enabled skills"}
		for _, skill := range skills {
			lines = append(lines, "• "+skill.Name)
		}
		if len(lines) == 1 {
			return commandReply("No enabled skills."), nil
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
					return commandReply("Skill name is ambiguous. Use /skill <name>."), nil
				}
				selected, task = skill.Name, q.arg
			}
		}
	}
	if selected == "" {
		if known {
			return commandReply("Use /skills to find an enabled skill, then /skill <name> [task]."), nil
		}
		return commandReply("Unknown command. Use /help for available commands."), nil
	}
	q.name = "skill"
	if !q.allowed() {
		return commandReply("You do not have permission to run skill commands in this chat."), nil
	}
	if task == "" {
		return commandResult{prompt: fmt.Sprintf("Use the %q skill.", selected)}, nil
	}
	return commandResult{prompt: fmt.Sprintf("Use the %q skill for the following task:\n%s", selected, task)}, nil
}
