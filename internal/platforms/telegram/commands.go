package telegram

import (
	"context"
	"strconv"
	"time"

	"slimebot/internal/logging"
	"slimebot/internal/platforms"
)

func (a *Adapter) SendCommandMenu(ctx context.Context, chatID, text string, buttons [][]platforms.CommandButton, meta map[string]string) error {
	keyboard := make([][]map[string]string, len(buttons))
	for i, row := range buttons {
		for _, button := range row {
			keyboard[i] = append(keyboard[i], map[string]string{"text": button.Label, "callback_data": button.Data})
		}
	}
	markup := map[string]any{"inline_keyboard": keyboard}
	if msgID, err := strconv.ParseInt(meta["message_id"], 10, 64); err == nil && msgID > 0 {
		payload := telegramMessagePayload(chatID, text, nil)
		payload["message_id"] = msgID
		payload["reply_markup"] = markup
		if err := a.postJSON(ctx, "editMessageText", payload); err == nil {
			return nil
		}
	}
	payload := telegramMessagePayload(chatID, text, meta)
	if len(keyboard) != 0 {
		payload["reply_markup"] = markup
	}
	return a.postJSON(ctx, "sendMessage", payload)
}

func (w *Worker) registerCommandMenus(ctx context.Context) {
	for _, scope := range []string{"default", "all_private_chats", "all_group_chats"} {
		w.registerMenu(ctx, map[string]any{"type": scope})
	}
}

func (w *Worker) registerForumMenu(ctx context.Context, chatID int64) {
	if !w.forumMenus[chatID] && w.launchControl(ctx, func(ctx context.Context) {
		w.registerMenu(ctx, map[string]any{"type": "chat", "chat_id": chatID})
	}) {
		w.forumMenus[chatID] = true
	}
}

func (w *Worker) registerMenu(ctx context.Context, scope map[string]any) {
	for _, language := range []string{"", "zh"} {
		var commands []map[string]string
		for _, cmd := range platforms.PlatformCommands() {
			description := cmd.Description
			if language == "zh" {
				description = cmd.Chinese
			}
			commands = append(commands, map[string]string{"command": cmd.Name, "description": description})
		}
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := w.adapter.postJSON(callCtx, "setMyCommands", map[string]any{"commands": commands, "scope": scope, "language_code": language})
		cancel()
		if err != nil && ctx.Err() == nil {
			logging.Warn("telegram_command_menu_failed", "scope", scope["type"], "language", language, "err", err)
		}
	}
}

func (w *Worker) launchControl(ctx context.Context, fn func(context.Context)) bool {
	select {
	case w.commandSlots <- struct{}{}:
	default:
		return false
	}
	w.dispatches.Add(1)
	go func() {
		defer w.dispatches.Done()
		defer func() { <-w.commandSlots }()
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		fn(ctx)
	}()
	return true
}

func (w *Worker) callbackMessage(query *callbackQuery) platforms.InboundMessage {
	msg := query.Message
	inbound := platforms.InboundMessage{Platform: w.Platform(), ConfigID: w.configID, ChatID: strconv.FormatInt(msg.Chat.ID, 10),
		SenderID: strconv.FormatInt(query.From.ID, 10), SenderName: query.From.Username, IsGroup: msg.Chat.Type != "private", IsMentioned: true,
		Metadata: map[string]string{"message_id": strconv.FormatInt(msg.MessageID, 10)}}
	if msg.MessageThreadID > 0 {
		inbound.ThreadID = strconv.FormatInt(msg.MessageThreadID, 10)
		inbound.Metadata["message_thread_id"] = inbound.ThreadID
	}
	return inbound
}

func (w *Worker) handleCommandCallback(ctx context.Context, query *callbackQuery, adapter *Adapter) {
	if query.Message == nil || query.From.IsBot || !w.policy.AllowsSender(strconv.FormatInt(query.From.ID, 10)) {
		_ = adapter.answerCallbackQuery(ctx, query.ID, w.dispatcher.Translate(ctx, "菜单不可用。", "This menu is unavailable."))
		return
	}
	message := w.callbackMessage(query)
	w.policy.SetCommandAccess(&message)
	if !w.launchControl(ctx, func(ctx context.Context) {
		_ = adapter.answerCallbackQuery(ctx, query.ID, "")
		used, err := w.dispatcher.HandleCommandChoice(ctx, message, adapter, query.Data)
		if !used {
			_ = adapter.SendTextWithContext(ctx, message.ChatID, w.dispatcher.Translate(ctx, "菜单已过期或属于其他用户。", "This menu has expired or belongs to another user."), message.Metadata)
		} else if err != nil {
			message.LogDispatchError(err)
			if ctx.Err() == nil {
				_ = adapter.SendTextWithContext(ctx, message.ChatID, w.dispatcher.Translate(ctx, "无法应用此选项，请重新发送指令。", "Could not apply this choice. Open the command again."), message.Metadata)
			}
		}
	}) {
		_ = adapter.answerCallbackQuery(ctx, query.ID, w.dispatcher.Translate(ctx, "系统繁忙，请重试。", "System is busy. Try again."))
	}
}
