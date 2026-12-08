package homeassistant

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
)

const notificationPrefix = "slimebot-"

type config struct {
	URL, Token, Entities, Domains, NotifyService string
	CooldownSec                                  int
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg               config
	client            *http.Client
	entities, domains map[string]bool
	last              platforms.ContextCache[time.Time]
	ownContexts       platforms.ContextCache[bool]
	notifications     chan struct{}
	cooldown          time.Duration
}

type state struct {
	State      string
	Attributes struct {
		FriendlyName string `json:"friendly_name"`
	}
}

type event struct {
	EventType string `json:"event_type"`
	TimeFired string `json:"time_fired"`
	Context   struct {
		ID       string
		ParentID string `json:"parent_id"`
	}
	Data struct {
		EntityID string `json:"entity_id"`
		OldState *state `json:"old_state"`
		NewState *state `json:"new_state"`
	}
}

type wireMessage struct {
	Type    string
	ID      int
	Success bool
	Event   event
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{
		cfg: config{CooldownSec: 60}, client: platforms.AdapterHTTPClient(15 * time.Second),
		notifications: make(chan struct{}, 1),
	}
	rt, err := platforms.NewAdapterRuntime("homeassistant", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.cfg.URL = strings.TrimRight(a.cfg.URL, "/")
	a.entities = idSet(a.cfg.Entities)
	a.domains = idSet(a.cfg.Domains)
	a.cooldown = time.Duration(min(max(int64(a.cfg.CooldownSec), 0), int64MaxSeconds)) * time.Second
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	return a, nil
}

const int64MaxSeconds = (1<<63 - 1) / int64(time.Second)

func idSet(raw string) map[string]bool {
	ids := make(map[string]bool)
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if id := strings.TrimSpace(field); id != "" {
			ids[id] = true
		}
	}
	return ids
}

func (a *adapter) TestConnection(ctx context.Context) error {
	return platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.cfg.URL+"/api/", platforms.Bearer(a.cfg.Token), nil, nil)
}

func (a *adapter) Start(ctx context.Context) error {
	return a.StartSocket(ctx, a.connect, a.read)
}

func (a *adapter) connect(ctx context.Context) (*platforms.Socket, error) {
	endpoint, err := platforms.PlatformSocketURL(a.cfg.URL, "/api/websocket")
	if err != nil {
		return nil, err
	}
	socket, err := platforms.DialPlatformSocket(ctx, endpoint, nil)
	if err != nil {
		return nil, err
	}
	_ = socket.SetReadDeadline(time.Now().Add(10 * time.Second))
	var required, auth, result wireMessage
	if socket.ReadJSON(&required) == nil && required.Type == "auth_required" &&
		socket.JSON(ctx, map[string]string{"type": "auth", "access_token": a.cfg.Token}) == nil &&
		socket.ReadJSON(&auth) == nil && auth.Type == "auth_ok" &&
		socket.JSON(ctx, map[string]any{"id": 1, "type": "subscribe_events", "event_type": "state_changed"}) == nil &&
		socket.ReadJSON(&result) == nil && result.Type == "result" && result.ID == 1 && result.Success {
		return socket, nil
	}
	_ = socket.Close()
	return nil, platforms.PublicConnectionError("Home Assistant authentication or event subscription failed.")
}

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	_ = socket.SetReadDeadline(time.Now().Add(90 * time.Second))
	socket.SetPongHandler(func(string) error { return socket.SetReadDeadline(time.Now().Add(90 * time.Second)) })
	stop := platforms.RunSocketHeartbeat(ctx, socket, 30*time.Second, func(ctx context.Context) error {
		return socket.Write(ctx, websocket.PingMessage, nil)
	})
	defer stop()
	for {
		var w wireMessage
		if socket.ReadJSON(&w) != nil {
			return
		}
		if w.Type == "event" && w.ID == 1 {
			if m, ok := a.message(ctx, w.Event, time.Now()); ok {
				a.Dispatch(m, a, nil)
			}
		}
	}
}

func (a *adapter) message(ctx context.Context, e event, now time.Time) (platforms.InboundMessage, bool) {
	d := e.Data
	domain, entity, ok := strings.Cut(d.EntityID, ".")
	if e.EventType != "state_changed" || !ok || domain == "" || entity == "" ||
		domain == "persistent_notification" && strings.HasPrefix(entity, notificationPrefix) {
		return platforms.InboundMessage{}, false
	}
	if (len(a.entities) != 0 || len(a.domains) != 0) && !a.entities[d.EntityID] && !a.domains[domain] {
		return platforms.InboundMessage{}, false
	}
	if d.NewState == nil || d.NewState.State == "" {
		return platforms.InboundMessage{}, false
	}
	// The event can arrive on the socket before the service response supplies its context.
	if a.ownNotification(ctx, e) {
		return platforms.InboundMessage{}, false
	}
	previous := "unknown"
	if d.OldState != nil {
		previous = d.OldState.State
	}
	if previous == d.NewState.State || now.Sub(a.last.Get(d.EntityID)) < a.cooldown {
		return platforms.InboundMessage{}, false
	}
	name := d.NewState.Attributes.FriendlyName
	if name != "" && name != d.EntityID {
		name += " (" + d.EntityID + ")"
	} else {
		name = d.EntityID
	}
	a.last.Put(d.EntityID, now)
	id := ""
	if e.Context.ID != "" || e.TimeFired != "" {
		id = d.EntityID + ":" + e.Context.ID + ":" + e.TimeFired
	}
	return platforms.InboundMessage{ChatID: "ha_events", SenderID: "homeassistant", SenderName: "Home Assistant",
		MessageID: id, Text: fmt.Sprintf("%s: %s → %s", name, previous, d.NewState.State)}, true
}

func (a *adapter) ownNotification(ctx context.Context, e event) bool {
	select {
	case a.notifications <- struct{}{}:
		defer func() { <-a.notifications }()
		return a.ownContexts.Get(e.Context.ID) || a.ownContexts.Get(e.Context.ParentID)
	case <-ctx.Done():
		return true
	}
}

func (a *adapter) send(ctx context.Context, chat string, text string, meta map[string]string) error {
	service := strings.TrimSpace(a.cfg.NotifyService)
	if meta[platforms.ProactiveMetadataKey] == "true" && chat != "ha_events" {
		if !strings.HasPrefix(chat, "notify.") {
			return platforms.PublicConnectionError("Use ha_events or a Home Assistant notify service as the destination.")
		}
		service = chat
	}
	endpoint := a.cfg.URL + "/api/services/persistent_notification/create"
	if service != "" {
		service = strings.TrimPrefix(service, "notify.")
		if service == "" || strings.ContainsAny(service, "/.?#") {
			return platforms.PublicConnectionError("Invalid Home Assistant notification service.")
		}
		endpoint = a.cfg.URL + "/api/services/notify/" + url.PathEscape(service)
	}
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, false)), func(chunk string) error {
		input := map[string]string{"title": "SlimeBot", "message": chunk}
		if service == "" {
			input["notification_id"] = notificationPrefix + platforms.NewRequestID()
		}
		if err := a.notify(ctx, endpoint, input); err != nil {
			return err
		}
		return nil
	})
}

func (a *adapter) notify(ctx context.Context, endpoint string, input map[string]string) error {
	select {
	case a.notifications <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-a.notifications }()
	var changed []struct{ Context struct{ ID string } }
	if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, platforms.Bearer(a.cfg.Token), input, &changed); err != nil {
		return err
	}
	for _, state := range changed {
		if state.Context.ID != "" {
			a.ownContexts.Put(state.Context.ID, true)
		}
	}
	return nil
}
