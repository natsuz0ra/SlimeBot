package platforms

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"slimebot/internal/domain"

	"github.com/google/uuid"
)

const commandChoicePrefix = "cmd:"

func cancelCommandOption(zh bool) commandOption {
	return commandOption{label: tr(zh, "✕ 取消", "✕ Cancel"), name: "cancel"}
}

type commandOption struct {
	label, name, arg, provider string
	page                       int
}

type commandChoice struct {
	commandOption
	key, user, sessionID, menuID string
	revision                     uint64
	expires                      time.Time
}

func IsCommandChoice(data string) bool { return strings.HasPrefix(data, commandChoicePrefix) }

func (d *Dispatcher) issueCommandMenu(message InboundMessage, current domain.PlatformSession, rows [][]commandOption) [][]CommandButton {
	now := time.Now()
	maps.DeleteFunc(d.choices, func(_ string, choice commandChoice) bool { return !now.Before(choice.expires) })
	key := message.conversationKey()
	menuID := uuid.NewString()
	menu := make([][]CommandButton, len(rows))
	for i, row := range rows {
		for _, option := range row {
			id := commandChoicePrefix + uuid.NewString()
			d.choices[id] = commandChoice{commandOption: option, key: key, user: message.SenderID, sessionID: current.SessionID, menuID: menuID, revision: current.Revision, expires: now.Add(5 * time.Minute)}
			menu[i] = append(menu[i], CommandButton{Label: menuLabel(option.label), Data: id})
		}
	}
	return menu
}

func menuLabel(label string) string {
	if utf8.RuneCountInString(label) > 48 {
		return string([]rune(label)[:47]) + "…"
	}
	return label
}

func (d *Dispatcher) HandleCommandChoice(ctx context.Context, message InboundMessage, sender OutboundSender, data string) (bool, error) {
	if strings.HasPrefix(data, secretDeclinePrefix) {
		if !d.secrets.declineButton(message, data) {
			return false, nil
		}
		text := d.Translate(ctx, "已拒绝提供敏感信息。", "Secret request declined.")
		if menu, ok := sender.(CommandMenuSender); ok {
			return true, menu.SendCommandMenu(ctx, message.ChatID, text, nil, message.Metadata)
		}
		return true, sender.SendText(message.ChatID, text)
	}
	d.mu.Lock()
	choice, ok := d.choices[data]
	ok = ok && choice.key == message.conversationKey() && choice.user == message.SenderID && time.Now().Before(choice.expires)
	if ok {
		maps.DeleteFunc(d.choices, func(_ string, other commandChoice) bool { return other.menuID == choice.menuID })
	}
	d.mu.Unlock()
	if !ok {
		return false, nil
	}
	message.choice = &choice
	message.Text = "/" + choice.name + " " + choice.arg
	return true, d.HandleInbound(ctx, message, sender)
}

func pagedCommandMenu(request commandRequest, title string, options []commandOption) commandResult {
	const pageSize = 8
	page, provider := 0, ""
	if choice := request.message.choice; choice != nil {
		page, provider = choice.page, choice.provider
	}
	last := max(0, (len(options)-1)/pageSize)
	page = min(page, last)
	var rows [][]commandOption
	for i, option := range options[page*pageSize : min((page+1)*pageSize, len(options))] {
		if i%2 == 0 {
			rows = append(rows, nil)
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], option)
	}
	var navigation []commandOption
	if page > 0 {
		navigation = append(navigation, commandOption{label: tr(request.zh, "‹ 上一页", "‹ Previous"), name: request.name, provider: provider, page: page - 1})
	}
	if page < last {
		navigation = append(navigation, commandOption{label: tr(request.zh, "下一页 ›", "Next ›"), name: request.name, provider: provider, page: page + 1})
	}
	if len(navigation) != 0 {
		title += fmt.Sprintf(" (%d/%d)", page+1, last+1)
	}
	rows = append(rows, append(navigation, cancelCommandOption(request.zh)))
	return commandResult{handled: true, text: title, menu: rows, snapshot: request.current}
}
