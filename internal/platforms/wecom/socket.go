package wecom

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"time"

	"slimebot/internal/platforms"
)

type botConfig struct{ BotID, Secret, WebSocketURL string }

type botAdapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg               botConfig
	heartbeatInterval time.Duration
	mu                sync.Mutex
	socket            *platforms.Socket
	pending           map[string]chan int
	replies           platforms.ContextCache[replyContext]
}

type replyContext struct {
	id     string
	socket *platforms.Socket
}

type packet struct {
	Cmd     string          `json:"cmd,omitempty"`
	Headers packetHeaders   `json:"headers"`
	Body    json.RawMessage `json:"body,omitempty"`
	ErrCode int             `json:"errcode,omitempty"`
}

type packetHeaders struct {
	ReqID string `json:"req_id"`
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &botAdapter{
		cfg:               botConfig{WebSocketURL: "wss://openws.work.weixin.qq.com"},
		heartbeatInterval: 30 * time.Second,
		pending:           make(map[string]chan int),
	}
	rt, err := platforms.NewAdapterRuntime("wecom", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	if a.cfg.WebSocketURL == "" {
		a.cfg.WebSocketURL = "wss://openws.work.weixin.qq.com"
	}
	origin, err := url.Parse(a.cfg.WebSocketURL)
	if err != nil || origin.Hostname() == "" || origin.User != nil || (origin.Scheme != "wss" && origin.Scheme != "ws") {
		return nil, platforms.PublicConnectionError("Invalid WeCom WebSocket URL.")
	}
	a.AdapterRuntime = rt
	a.AdapterSender.Send = a.send
	return a, nil
}

func (a *botAdapter) connect(ctx context.Context) (*platforms.Socket, error) {
	socket, err := platforms.DialPlatformSocket(ctx, a.cfg.WebSocketURL, nil)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = socket.SetReadDeadline(deadline)
	id := platforms.NewRequestID()
	err = socket.JSON(ctx, map[string]any{"cmd": "aibot_subscribe", "headers": packetHeaders{id},
		"body": map[string]string{"bot_id": a.cfg.BotID, "secret": a.cfg.Secret, "device_id": platforms.NewRequestID()}})
	if err == nil {
		for {
			var p packet
			if socket.ReadJSON(&p) != nil {
				break
			}
			if p.Headers.ReqID == id {
				if p.ErrCode == 0 {
					return socket, nil
				}
				break
			}
		}
	}
	_ = socket.Close()
	return nil, platforms.PublicConnectionError("WeCom did not accept the WebSocket subscription.")
}

func (a *botAdapter) TestConnection(ctx context.Context) error {
	socket, err := a.connect(ctx)
	if err == nil {
		_ = socket.Close()
	}
	return err
}

func (a *botAdapter) Start(ctx context.Context) error { return a.StartSocket(ctx, a.connect, a.read) }

func (a *botAdapter) read(ctx context.Context, socket *platforms.Socket) {
	a.mu.Lock()
	a.socket = socket
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.socket = nil
		for id, ack := range a.pending {
			close(ack)
			delete(a.pending, id)
		}
		a.mu.Unlock()
	}()
	stop := platforms.RunSocketHeartbeat(ctx, socket, a.heartbeatInterval, func(ctx context.Context) error {
		return socket.JSON(ctx, map[string]any{"cmd": "ping", "headers": packetHeaders{platforms.NewRequestID()}, "body": map[string]any{}})
	})
	defer stop()
	for {
		_ = socket.SetReadDeadline(time.Now().Add(75 * time.Second))
		var p packet
		if socket.ReadJSON(&p) != nil {
			return
		}
		switch p.Cmd {
		case "aibot_msg_callback", "aibot_callback", "aibot_event_callback":
			a.inbound(p, socket)
		default:
			a.mu.Lock()
			if ack := a.pending[p.Headers.ReqID]; ack != nil {
				ack <- p.ErrCode
				delete(a.pending, p.Headers.ReqID)
			}
			a.mu.Unlock()
			if p.ErrCode == 846609 {
				return
			}
		}
	}
}

func (a *botAdapter) inbound(p packet, socket *platforms.Socket) {
	var m struct {
		MsgID, MsgType, ChatID, ChatType string
		From                             struct{ UserID string }
		Text                             struct{ Content string }
	}
	if json.Unmarshal(p.Body, &m) != nil || m.From.UserID == "" || m.From.UserID == a.cfg.BotID || (m.MsgType != "text" && m.Text.Content == "") {
		return
	}
	chat := m.ChatID
	if chat == "" {
		chat = m.From.UserID
	}
	if m.MsgID == "" {
		m.MsgID = p.Headers.ReqID
	}
	group := m.ChatType == "group"
	// WeCom only delivers group messages addressed to the bot on this callback.
	message := platforms.InboundMessage{ChatID: chat, SenderID: m.From.UserID, MessageID: m.MsgID,
		IsGroup: group, IsMentioned: true, Text: strings.TrimSpace(m.Text.Content)}
	if a.Policy.Allows(message) && p.Headers.ReqID != "" {
		a.replies.Put(chat, replyContext{p.Headers.ReqID, socket})
		message.Metadata = map[string]string{"reqID": p.Headers.ReqID}
	}
	a.Dispatch(message, a, nil)
}

func (a *botAdapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	reply := a.replies.Get(chat)
	if reqID := meta["reqID"]; reqID != "" {
		reply.id = reqID
	}
	if reply.id == "" {
		return platforms.PublicConnectionError("WeCom has no active reply context for this chat.")
	}
	for _, chunk := range platforms.SplitPlatformText(a.Platform(), text) {
		if err := a.respond(ctx, reply, chunk); err != nil {
			return err
		}
	}
	return nil
}

func (a *botAdapter) respond(ctx context.Context, reply replyContext, text string) error {
	a.mu.Lock()
	socket := a.socket
	if socket == nil || socket != reply.socket || a.pending[reply.id] != nil {
		a.mu.Unlock()
		return platforms.PublicConnectionError("WeCom reply context is currently unavailable.")
	}
	ack := make(chan int, 1)
	a.pending[reply.id] = ack
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.pending[reply.id] == ack {
			delete(a.pending, reply.id)
		}
		a.mu.Unlock()
	}()
	payload := map[string]any{"cmd": "aibot_respond_msg", "headers": packetHeaders{reply.id},
		"body": map[string]any{"msgtype": "markdown", "markdown": map[string]string{"content": text}}}
	if err := socket.JSON(ctx, payload); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case code, ok := <-ack:
		if ok && code == 0 {
			return nil
		}
	case <-ctx.Done():
	}
	return platforms.PublicConnectionError("WeCom did not acknowledge the reply.")
}
