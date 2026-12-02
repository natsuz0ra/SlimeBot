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
			option["options"] = []map[string]any{{"type": 3, "name": "argument", "description": cmd.Arguments, "required": strings.HasPrefix(cmd.Arguments, "<")}}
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
		callCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		defer cancel()
		endpoint := a.api + "/interactions/" + url.PathEscape(event.ID) + "/" + url.PathEscape(event.Token) + "/callback"
		if !a.Policy.Allows(message) {
			payload := map[string]any{"type": 4, "data": map[string]any{"content": "You are not allowed to use this bot.", "flags": 64}}
			_ = platforms.PlatformJSON(callCtx, a.client, http.MethodPost, endpoint, nil, payload, nil)
			return
		}
		if platforms.PlatformJSON(callCtx, a.client, http.MethodPost, endpoint, nil, map[string]int{"type": 5}, nil) != nil {
			return
		}
		webhook := a.api + "/webhooks/" + url.PathEscape(event.Application) + "/" + url.PathEscape(event.Token)
		a.Dispatch(message, &interactionSender{adapter: a, endpoint: webhook}, nil)
	})
}

type interactionSender struct {
	*adapter
	endpoint string
	mu       sync.Mutex
	replied  bool
}

func (s *interactionSender) SendTextWithContext(ctx context.Context, _, text string, _ map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	method, endpoint := http.MethodPost, s.endpoint
	if !s.replied {
		method, endpoint = http.MethodPatch, s.endpoint+"/messages/@original"
	}
	payload := map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}}}
	if err := platforms.PlatformJSON(ctx, s.client, method, endpoint, nil, payload, nil); err != nil {
		return err
	}
	s.replied = true
	return nil
}
