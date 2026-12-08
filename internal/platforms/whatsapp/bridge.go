package whatsapp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type bridgeConfig struct {
	BridgeURL       string
	BridgeToken     string
	PollIntervalSec int
}

type bridge struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    bridgeConfig
	client *http.Client
}

type bridgeMessage struct {
	Event, ChatID, SenderID, SenderName, MessageID, Body, Text string
	IsGroup, IsMentioned, IsBotMentioned, FromMe               bool
}

func NewBridgeRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &bridge{client: platforms.AdapterHTTPClient(30 * time.Second), cfg: bridgeConfig{PollIntervalSec: 5}}
	rt, err := platforms.NewAdapterRuntime("whatsapp", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	origin, err := url.Parse(a.cfg.BridgeURL)
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Hostname() == "" || origin.User != nil ||
		origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return nil, platforms.PublicConnectionError("Invalid WhatsApp bridge URL.")
	}
	a.cfg.BridgeURL = strings.TrimRight(origin.String(), "/")
	a.cfg.PollIntervalSec = max(1, min(300, a.cfg.PollIntervalSec))
	a.AdapterRuntime = rt
	a.AdapterSender.Send = a.send
	return a, nil
}

func (a *bridge) request(ctx context.Context, method, path string, input, output any) error {
	return platforms.PlatformJSON(ctx, a.client, method, a.cfg.BridgeURL+path, platforms.Bearer(a.cfg.BridgeToken), input, output)
}

func (a *bridge) TestConnection(ctx context.Context) error {
	if err := a.request(ctx, http.MethodGet, "/health", nil, nil); err == nil {
		return nil
	}
	return a.request(ctx, http.MethodGet, "/status", nil, nil)
}

func (a *bridge) Start(ctx context.Context) error { return a.StartWorker(ctx, a.poll) }

func (a *bridge) poll(ctx context.Context) {
	var backoff platforms.PlatformBackoff
	for ctx.Err() == nil {
		var data json.RawMessage
		err := a.request(ctx, http.MethodGet, "/messages", nil, &data)
		if err == nil {
			err = a.handle(data)
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			a.Connected(platforms.PublicConnectionError("WhatsApp bridge polling failed. Retrying."))
			if !backoff.Wait(ctx) {
				return
			}
			continue
		}
		a.Connected(nil)
		backoff.Reset()
		if !platforms.SleepPlatform(ctx, time.Duration(a.cfg.PollIntervalSec)*time.Second) {
			return
		}
	}
}

func (a *bridge) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if !platforms.WebhookMethod(w, r, http.MethodPost) {
		return
	}
	if a.cfg.BridgeToken == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.cfg.BridgeToken)) != 1 {
		http.Error(w, "Invalid bridge credentials", http.StatusUnauthorized)
		return
	}
	body, ok := platforms.ReadWebhook(w, r)
	if !ok {
		return
	}
	if err := a.handle(body); err != nil {
		http.Error(w, "Invalid WhatsApp bridge message", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (a *bridge) handle(body []byte) error {
	body = []byte(strings.TrimSpace(string(body)))
	var messages []bridgeMessage
	if len(body) > 0 && body[0] == '[' {
		if err := json.Unmarshal(body, &messages); err != nil {
			return err
		}
	} else {
		var envelope struct {
			bridgeMessage
			Messages []bridgeMessage
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			return err
		}
		messages = envelope.Messages
		if messages == nil {
			messages = []bridgeMessage{envelope.bridgeMessage}
		}
	}
	for _, m := range messages {
		if m.FromMe || m.Event == "delivery_status" {
			continue
		}
		text := m.Body
		if text == "" {
			text = m.Text
		}
		sender := m.SenderID
		if sender == "" && !m.IsGroup {
			sender = m.ChatID
		}
		a.Dispatch(platforms.InboundMessage{ChatID: m.ChatID, SenderID: sender, SenderName: m.SenderName, MessageID: m.MessageID,
			IsGroup: m.IsGroup, IsMentioned: m.IsMentioned || m.IsBotMentioned, Text: text}, a, nil)
	}
	return nil
}

func (a *bridge) send(ctx context.Context, chat, text string, _ map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), platforms.MarkdownToWhatsApp(text)), func(chunk string) error {
		return a.request(ctx, http.MethodPost, "/send", map[string]string{"chatId": chat, "message": chunk}, nil)
	})
}
