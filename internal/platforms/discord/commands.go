package discord

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"slimebot/internal/logging"
	"slimebot/internal/platforms"
	"slimebot/internal/services/llm"
)

type commandOption struct {
	Name    string
	Value   string
	Options []commandOption
}

type interactionEvent struct {
	ID, Token   string
	Type        int
	Channel     string `json:"channel_id"`
	Guild       string `json:"guild_id"`
	Application string `json:"application_id"`
	User        user
	Member      struct{ User user }
	Data        struct {
		Name      string
		Component int    `json:"component_type"`
		CustomID  string `json:"custom_id"`
		Options   []commandOption
	}
}

func (a *adapter) registerCommands(ctx context.Context, appID string) {
	var options []map[string]any
	for _, cmd := range platforms.PlatformCommands() {
		if cmd.Name == "start" {
			continue
		}
		option := map[string]any{"type": 1, "name": cmd.Name, "description": cmd.Description}
		if cmd.Arguments != "" {
			argument := map[string]any{"type": 3, "name": "argument", "description": cmd.Arguments, "required": strings.HasPrefix(cmd.Arguments, "<")}
			if cmd.Name == "reasoning" {
				choices := make([]map[string]string, 0, len(llm.EffortRank))
				for _, level := range llm.EffortRank {
					choices = append(choices, map[string]string{"name": level, "value": level})
				}
				argument["name"], argument["choices"] = "level", choices
			}
			option["options"] = []map[string]any{argument}
		}
		options = append(options, option)
	}
	endpoint := a.api + "/applications/" + url.PathEscape(appID) + "/commands"
	payload := map[string]any{"type": 1, "name": "slimebot", "description": "SlimeBot chat commands", "options": options}
	if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, a.auth(), payload, nil); err != nil && ctx.Err() == nil {
		logging.Warn("discord_command_registration_failed", "err", err)
	}
}

func (a *adapter) nativeCommand(event interactionEvent, user user) {
	if len(event.Data.Options) != 1 || event.Application == "" {
		return
	}
	option := event.Data.Options[0]
	text := "/" + option.Name
	if len(option.Options) > 0 {
		text += " " + option.Options[0].Value
	}
	message := platforms.InboundMessage{ChatID: event.Channel, SenderID: user.ID, SenderName: user.Username, MessageID: "slash:" + event.ID,
		IsGroup: event.Guild != "", IsMentioned: true, Text: text}
	a.Control(func(ctx context.Context) {
		if !a.Policy.Allows(message) {
			_ = a.ackInteraction(ctx, event, 4, "You are not allowed to use this bot.")
			return
		}
		if a.ackInteraction(ctx, event, 5, "") != nil {
			return
		}
		a.Dispatch(message, a.interactionReply(event), nil)
	})
}

func (a *adapter) commandChoice(event interactionEvent, user user) {
	if a.Deps.Dispatcher == nil || event.Application == "" || event.Channel == "" || user.ID == "" || user.Bot {
		return
	}
	message := platforms.InboundMessage{Platform: a.Platform(), ConfigID: a.Deps.ConfigID, ChatID: event.Channel,
		SenderID: user.ID, SenderName: user.Username, MessageID: "button:" + event.ID, IsGroup: event.Guild != "", IsMentioned: true}
	a.Control(func(ctx context.Context) {
		if !a.Policy.Allows(message) {
			_ = a.ackInteraction(ctx, event, 4, "This menu is unavailable.")
			return
		}
		if err := a.ackInteraction(ctx, event, 6, ""); err != nil {
			message.LogDispatchError(err)
			return
		}
		a.Policy.SetCommandAccess(&message)
		sender := a.interactionReply(event)
		used, err := a.Deps.Dispatcher.HandleCommandChoice(ctx, message, sender, event.Data.CustomID)
		switch {
		case err != nil:
			message.LogDispatchError(err)
			_ = sender.sendEphemeral(ctx, "Could not apply this choice. Open the command again.")
		case !used:
			_ = sender.sendEphemeral(ctx, "This menu has expired or belongs to another user.")
		}
	})
}

func (a *adapter) ackInteraction(ctx context.Context, event interactionEvent, kind int, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	endpoint := a.api + "/interactions/" + url.PathEscape(event.ID) + "/" + url.PathEscape(event.Token) + "/callback"
	payload := map[string]any{"type": kind}
	if text != "" {
		payload["data"] = map[string]any{"content": text, "flags": 64}
	}
	return platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, nil, payload, nil)
}

func (a *adapter) interactionReply(event interactionEvent) *interactionSender {
	return &interactionSender{adapter: a, endpoint: a.api + "/webhooks/" + url.PathEscape(event.Application) + "/" + url.PathEscape(event.Token)}
}

type interactionSender struct {
	*adapter
	endpoint string
	mu       sync.Mutex
	replied  bool
}

func (s *interactionSender) SendTextWithContext(ctx context.Context, _, text string, _ map[string]string) error {
	return s.sendReply(ctx, discordMessagePayload(text, nil))
}

func (s *interactionSender) SendCommandMenu(ctx context.Context, _, text string, buttons [][]platforms.CommandButton, _ map[string]string) error {
	return s.sendReply(ctx, discordMessagePayload(text, commandComponents(buttons)))
}

func (s *interactionSender) sendEphemeral(ctx context.Context, text string) error {
	payload := discordMessagePayload(text, nil)
	payload["flags"] = 64
	return platforms.PlatformJSON(ctx, s.client, http.MethodPost, s.endpoint, nil, payload, nil)
}

func (s *interactionSender) sendReply(ctx context.Context, payload map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	method, endpoint := http.MethodPost, s.endpoint
	if !s.replied {
		method, endpoint = http.MethodPatch, s.endpoint+"/messages/@original"
	}
	if err := platforms.PlatformJSON(ctx, s.client, method, endpoint, nil, payload, nil); err != nil {
		return err
	}
	s.replied = true
	return nil
}

func (a *adapter) SendCommandMenu(ctx context.Context, chat, text string, buttons [][]platforms.CommandButton, _ map[string]string) error {
	return a.deliver(ctx, chat, text, commandComponents(buttons))
}

func commandComponents(rows [][]platforms.CommandButton) []any {
	components := make([]any, 0, min(5, len(rows)))
	for _, row := range rows[:min(5, len(rows))] {
		if len(row) == 0 {
			continue
		}
		buttons := make([]any, 0, min(5, len(row)))
		for _, option := range row[:min(5, len(row))] {
			buttons = append(buttons, discordButton(option.Label, option.Data, 2))
		}
		components = append(components, map[string]any{"type": 1, "components": buttons})
	}
	return components
}
