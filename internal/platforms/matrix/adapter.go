package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"slimebot/internal/platforms"
)

type config struct{ Homeserver, AccessToken, UserID, Password string }

type session struct{ token, self string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg     config
	client  *http.Client
	api     string
	mu      sync.RWMutex
	session session
}

type matrixEvent struct {
	Type, Sender string
	ID           string `json:"event_id"`
	Content      struct {
		MsgType, Body string
		Mentions      struct {
			UserIDs []string `json:"user_ids"`
		} `json:"m.mentions"`
		Relation struct {
			Type string `json:"rel_type"`
		} `json:"m.relates_to"`
	}
}

type syncResponse struct {
	NextBatch   string `json:"next_batch"`
	AccountData struct {
		Events []struct {
			Type    string
			Content json.RawMessage
		}
	} `json:"account_data"`
	Rooms struct {
		Join map[string]struct {
			Timeline struct{ Events []matrixEvent }
		}
	}
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(45 * time.Second)}
	rt, err := platforms.NewAdapterRuntime("matrix", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	a.api = strings.TrimRight(a.cfg.Homeserver, "/") + "/_matrix/client/v3"
	return a, nil
}

func (a *adapter) authenticate(ctx context.Context) (session, error) {
	token := a.cfg.AccessToken
	if token == "" {
		var login struct {
			Token string `json:"access_token"`
		}
		input := map[string]any{"type": "m.login.password", "password": a.cfg.Password,
			"identifier":                  map[string]string{"type": "m.id.user", "user": a.cfg.UserID},
			"initial_device_display_name": "SlimeBot"}
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/login", nil, input, &login); err != nil {
			return session{}, err
		}
		token = login.Token
	}
	if token == "" {
		return session{}, platforms.PublicConnectionError("Matrix did not return an access token.")
	}
	var who struct {
		UserID string `json:"user_id"`
	}
	if err := platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/account/whoami", platforms.Bearer(token), nil, &who); err != nil {
		return session{}, err
	}
	if who.UserID == "" {
		return session{}, platforms.PublicConnectionError("Matrix did not return the bot identity.")
	}
	return session{token: token, self: who.UserID}, nil
}

func (a *adapter) TestConnection(ctx context.Context) error {
	_, err := a.authenticate(ctx)
	return err
}

func (a *adapter) Start(ctx context.Context) error {
	s, err := a.authenticate(ctx)
	if err != nil {
		return err
	}
	a.setSession(s)
	return a.StartWorker(ctx, a.run)
}

func (a *adapter) setSession(s session) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.session = s
}

func (a *adapter) currentSession() session {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.session
}

func (a *adapter) run(ctx context.Context) {
	var backoff platforms.PlatformBackoff
	since := ""
	direct := map[string]bool{}
	connected := false
	for ctx.Err() == nil {
		s := a.currentSession()
		var err error
		if s.token == "" {
			s, err = a.authenticate(ctx)
			if err == nil {
				a.setSession(s)
			}
		}
		if err == nil {
			var next syncResponse
			next, err = a.sync(ctx, s.token, since)
			if err == nil {
				backoff.Reset()
				if !connected {
					a.Connected(nil)
					connected = true
				}
				for _, e := range next.AccountData.Events {
					var peers map[string][]string
					if e.Type == "m.direct" && json.Unmarshal(e.Content, &peers) == nil {
						clear(direct)
						for _, rooms := range peers {
							for _, room := range rooms {
								direct[room] = true
							}
						}
					}
				}
				if since != "" {
					for room, joined := range next.Rooms.Join {
						for _, e := range joined.Timeline.Events {
							if m, ok := e.message(room, s.self, !direct[room]); ok {
								a.Dispatch(m, a, nil)
							}
						}
					}
				}
				since = next.NextBatch
				continue
			}
			if a.cfg.AccessToken == "" && errors.Is(err, platforms.PlatformHTTPError(http.StatusUnauthorized)) {
				a.setSession(session{})
			}
		}
		if ctx.Err() != nil {
			return
		}
		connected = false
		a.Connected(err)
		if !backoff.Wait(ctx) {
			return
		}
	}
}

func (a *adapter) sync(ctx context.Context, token, since string) (syncResponse, error) {
	// Limit the initial timeline since only the sync position and direct-room metadata are needed.
	query := url.Values{"filter": {`{"room":{"timeline":{"limit":1}}}`}}
	if since != "" {
		query = url.Values{"since": {since}, "timeout": {"30000"}}
	}
	var response syncResponse
	err := platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/sync?"+query.Encode(), platforms.Bearer(token), nil, &response)
	if err == nil && response.NextBatch == "" {
		err = platforms.PublicConnectionError("Matrix did not return a sync position.")
	}
	return response, err
}

func (e matrixEvent) message(room, self string, group bool) (platforms.InboundMessage, bool) {
	if e.Type != "m.room.message" || e.Sender == self || e.Content.Relation.Type == "m.replace" {
		return platforms.InboundMessage{}, false
	}
	switch e.Content.MsgType {
	case "m.text", "m.emote":
	default:
		return platforms.InboundMessage{}, false
	}
	text := strings.TrimSpace(e.Content.Body)
	mentioned := slices.Contains(e.Content.Mentions.UserIDs, self)
	if rest, found := strings.CutPrefix(text, self); found && (rest == "" || strings.ContainsRune(" :,\t\n", rune(rest[0]))) {
		mentioned = true
		text = strings.TrimLeft(rest, " :,\t\n")
	}
	return platforms.InboundMessage{ChatID: room, SenderID: e.Sender, MessageID: e.ID, Text: text, IsGroup: group,
		IsMentioned: mentioned}, text != ""
}

func (a *adapter) send(ctx context.Context, room, text string, _ map[string]string) error {
	token := a.currentSession().token
	if token == "" {
		return platforms.PublicConnectionError("Matrix is not connected.")
	}
	return platforms.SendTextChunks(platforms.SplitMarkdownText(a.Platform(), text), func(chunk string) error {
		endpoint := a.api + "/rooms/" + url.PathEscape(room) + "/send/m.room.message/" + platforms.NewRequestID()
		payload := map[string]string{
			"msgtype":        "m.text",
			"body":           platforms.StripMarkdown(chunk, true),
			"format":         "org.matrix.custom.html",
			"formatted_body": platforms.MarkdownToMatrixHTML(chunk),
		}
		return platforms.PlatformJSON(ctx, a.client, http.MethodPut, endpoint, platforms.Bearer(token), payload, nil)
	})
}
