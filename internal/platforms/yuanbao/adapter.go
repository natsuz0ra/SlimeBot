package yuanbao

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/pbwire"
	"slimebot/internal/version"
)

const (
	defaultAPI    = "https://bot.yuanbao.tencent.com"
	defaultSocket = "wss://bot-wss.yuanbao.tencent.com/wss/connection"
)

type config struct{ AppID, AppSecret, BotID, APIDomain, WSURL, RouteEnv string }

type credentials struct {
	Token, Source string
	BotID         string `json:"bot_id"`
	RouteEnv      string `json:"route_env"`
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg      config
	client   *http.Client
	sequence atomic.Uint32
	instance string
	mu       sync.Mutex
	socket   *platforms.Socket
	bot      string
	pending  map[string]chan connMessage
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second), instance: "17", pending: make(map[string]chan connMessage),
		cfg: config{APIDomain: defaultAPI, WSURL: defaultSocket}}
	rt, err := platforms.NewAdapterRuntime("yuanbao", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.cfg.APIDomain = first(a.cfg.APIDomain, defaultAPI)
	a.cfg.WSURL = first(a.cfg.WSURL, defaultSocket)
	api, apiErr := url.Parse(a.cfg.APIDomain)
	ws, wsErr := url.Parse(a.cfg.WSURL)
	if apiErr != nil || api.Hostname() == "" || api.User != nil || api.RawQuery != "" || api.ForceQuery || api.Fragment != "" ||
		(api.Scheme != "https" && api.Scheme != "http") || wsErr != nil || ws.Hostname() == "" || ws.User != nil ||
		(ws.Scheme != "wss" && ws.Scheme != "ws") {
		return nil, platforms.PublicConnectionError("Invalid Yuanbao API or WebSocket URL.")
	}
	a.cfg.APIDomain = strings.TrimRight(api.String(), "/")
	a.AdapterRuntime = rt
	a.AdapterSender.Send = a.send
	return a, nil
}

func appVersion() string {
	value := strings.TrimPrefix(version.Info().Version, "v")
	if value == "dev" {
		return "2.0.0"
	}
	return value
}

func (a *adapter) sign(ctx context.Context) (credentials, error) {
	for attempt := 0; attempt < 4; attempt++ {
		nonce := platforms.NewRequestID()
		timestamp := time.Now().In(time.FixedZone("UTC+8", 8*60*60)).Format(time.RFC3339)
		mac := hmac.New(sha256.New, []byte(a.cfg.AppSecret))
		_, _ = mac.Write([]byte(nonce + timestamp + a.cfg.AppID + a.cfg.AppSecret))
		payload := map[string]string{"app_key": a.cfg.AppID, "nonce": nonce, "timestamp": timestamp, "signature": hex.EncodeToString(mac.Sum(nil))}
		headers := make(http.Header)
		headers.Set("X-AppVersion", appVersion())
		headers.Set("X-Bot-Version", appVersion())
		headers.Set("X-OperationSystem", runtime.GOOS)
		headers.Set("X-Instance-Id", a.instance)
		if a.cfg.RouteEnv != "" {
			headers.Set("X-Route-Env", a.cfg.RouteEnv)
		}
		var result struct {
			Code int
			Data credentials
		}
		endpoint := a.cfg.APIDomain + "/api/v5/robotLogic/sign-token"
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, endpoint, headers, payload, &result); err != nil {
			return credentials{}, err
		}
		if result.Code == 0 && result.Data.Token != "" {
			result.Data.BotID = first(a.cfg.BotID, result.Data.BotID)
			result.Data.Source = first(result.Data.Source, "bot")
			result.Data.RouteEnv = first(a.cfg.RouteEnv, result.Data.RouteEnv)
			if result.Data.BotID != "" {
				return result.Data, nil
			}
		}
		if result.Code != 10099 || attempt == 3 || !platforms.SleepPlatform(ctx, time.Second) {
			break
		}
	}
	return credentials{}, platforms.PublicConnectionError("Yuanbao rejected the app credentials or did not return a bot ID.")
}

func (a *adapter) TestConnection(ctx context.Context) error { _, err := a.sign(ctx); return err }

func (a *adapter) Start(ctx context.Context) error { return a.StartSocket(ctx, a.connect, a.read) }

func (a *adapter) connect(ctx context.Context) (*platforms.Socket, error) {
	creds, err := a.sign(ctx)
	if err != nil {
		return nil, err
	}
	socket, err := platforms.DialPlatformSocket(ctx, a.cfg.WSURL, nil)
	if err != nil {
		return nil, err
	}
	_ = socket.SetReadDeadline(time.Now().Add(10 * time.Second))
	id := platforms.NewRequestID()
	err = a.write(ctx, socket, connMessage{kind: request, command: "auth-bind", id: id, module: connModule,
		body: authBind(creds.BotID, creds.Source, creds.Token, appVersion(), creds.RouteEnv)})
	if err == nil {
		for {
			kind, raw, err := socket.ReadMessage()
			if err != nil {
				break
			}
			if kind != websocket.BinaryMessage {
				continue
			}
			msg, err := decodeConn(raw)
			if err != nil || msg.kind != response || msg.command != "auth-bind" || (msg.id != "" && msg.id != id) {
				continue
			}
			if !bindAccepted(msg) {
				break
			}
			a.mu.Lock()
			a.bot = creds.BotID
			a.mu.Unlock()
			return socket, nil
		}
	}
	_ = socket.Close()
	return nil, platforms.PublicConnectionError("Yuanbao did not accept the WebSocket authentication.")
}

func (a *adapter) write(ctx context.Context, socket *platforms.Socket, m connMessage) error {
	m.seq = uint64(a.sequence.Add(1) - 1)
	return socket.Write(ctx, websocket.BinaryMessage, m.encode())
}

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	a.mu.Lock()
	a.socket = socket
	bot := a.bot
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.socket = nil
		for id, result := range a.pending {
			close(result)
			delete(a.pending, id)
		}
		a.mu.Unlock()
	}()
	var missed atomic.Int32
	stop := platforms.RunSocketHeartbeat(ctx, socket, 30*time.Second, func(ctx context.Context) error {
		if missed.Add(1) > 2 {
			return platforms.PublicConnectionError("Yuanbao Gateway did not respond to heartbeats.")
		}
		return a.write(ctx, socket, connMessage{kind: request, command: "ping", id: platforms.NewRequestID(), module: connModule})
	})
	defer stop()
	for {
		_ = socket.SetReadDeadline(time.Now().Add(100 * time.Second))
		kind, raw, err := socket.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			continue
		}
		msg, err := decodeConn(raw)
		if err != nil {
			continue
		}
		if msg.command == "kickout" {
			return
		}
		switch msg.kind {
		case response:
			if msg.command == "ping" {
				missed.Store(0)
			} else {
				a.delivered(msg)
			}
		case push:
			if msg.needAck && a.write(ctx, socket, connMessage{kind: pushAck, command: msg.command, id: msg.id, module: msg.module}) != nil {
				return
			}
			if !a.delivered(msg) && len(msg.body) > 0 {
				inbound, err := decodePush(msg.body)
				if err == nil {
					a.inbound(inbound, bot, msg.id)
				}
			}
		}
	}
}

func (a *adapter) delivered(msg connMessage) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	ch := a.pending[msg.id]
	if ch == nil {
		return false
	}
	ch <- msg
	delete(a.pending, msg.id)
	return true
}

func (a *adapter) inbound(m inboundPush, bot, frameID string) {
	if m.from == "" || m.from == bot || strings.Contains(m.command, "Recall") || strings.Contains(m.command, "WithDraw") {
		return
	}
	text, mentioned := m.text(bot)
	if text == "" {
		return
	}
	group := first(m.group, m.groupID)
	chat := m.from
	if group != "" {
		chat = "group:" + group
	}
	id := first(m.id, m.key)
	if id == "" && m.seq != 0 {
		id = m.from + ":" + strconv.FormatUint(m.seq, 10)
	}
	if id == "" {
		id = frameID
	}
	a.Dispatch(platforms.InboundMessage{ChatID: chat, SenderID: m.from, SenderName: m.name, MessageID: id, Text: text,
		IsGroup: group != "", IsMentioned: mentioned, Metadata: map[string]string{"reference": first(m.id, m.key), "privateGroup": m.privateGroup}}, a, nil)
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	group, isGroup := strings.CutPrefix(chat, "group:")
	peer := strings.TrimPrefix(chat, "direct:")
	if !isGroup {
		group = ""
	}
	if (isGroup && group == "") || peer == "" {
		return platforms.PublicConnectionError("Invalid Yuanbao chat ID.")
	}
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, true)), func(chunk string) error {
		return a.sendChunk(ctx, peer, group, chunk, meta)
	})
}

func (a *adapter) sendChunk(ctx context.Context, peer, group, chunk string, meta map[string]string) error {
	a.mu.Lock()
	socket, bot := a.socket, a.bot
	if socket == nil || len(a.pending) >= 32 {
		a.mu.Unlock()
		return platforms.PublicConnectionError("Yuanbao WebSocket is currently unavailable.")
	}
	id := platforms.NewRequestID()
	result := make(chan connMessage, 1)
	a.pending[id] = result
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.pending, id)
		a.mu.Unlock()
	}()
	out := connMessage{kind: request, id: id, module: bizModule}
	if group != "" {
		out.command = "send_group_message"
		out.body = sendGroup(id, group, bot, chunk, meta["reference"])
	} else {
		out.command = "send_c2c_message"
		out.body = sendC2C(id, peer, bot, chunk, meta["privateGroup"])
	}
	if err := a.write(ctx, socket, out); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	select {
	case ack, ok := <-result:
		if ok && sendAccepted(ack) {
			return nil
		}
	case <-ctx.Done():
	}
	return platforms.PublicConnectionError("Yuanbao did not acknowledge the message.")
}

func sendAccepted(msg connMessage) bool {
	if msg.status != 0 {
		return false
	}
	if msg.kind != response {
		return true
	}
	var code uint64
	err := fields(msg.body, func(f pbwire.Field) error {
		if f.Number == 1 && f.Type == pbwire.Varint {
			code = f.Uint64
		}
		return nil
	})
	return err == nil && code == 0
}
