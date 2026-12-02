package simplex

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
)

const correlationPrefix = "slimebot-"

type config struct {
	WSURL      string
	AutoAccept bool
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    config
	socket atomic.Pointer[platforms.Socket]
}

type response struct {
	Type           string
	ContactRequest struct{ ContactRequestID int64 }
	ChatItems      []chatItem
	ChatItem       chatItem
}

type chatItem struct {
	ChatInfo struct {
		Type    string
		Contact struct {
			ContactID int64
			Profile   profile
		}
		GroupInfo struct{ GroupID int64 }
	}
	ChatItem struct {
		ChatDir struct {
			Type        string
			GroupMember struct {
				GroupMemberID int64
				MemberID      json.RawMessage
				MemberProfile profile
			}
		}
		Meta    struct{ ItemID int64 }
		Content struct {
			Type       string
			MsgContent struct{ Type, Text string }
		}
	}
}

type profile struct{ DisplayName, FullName string }

func (p profile) name() string {
	if p.DisplayName != "" {
		return p.DisplayName
	}
	return p.FullName
}

type command struct {
	CorrID string `json:"corrId"`
	Cmd    string `json:"cmd"`
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{cfg: config{WSURL: "ws://127.0.0.1:5225", AutoAccept: true}}
	rt, err := platforms.NewAdapterRuntime("simplex", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.cfg.WSURL) == "" {
		a.cfg.WSURL = "ws://127.0.0.1:5225"
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	return a, nil
}

func (a *adapter) TestConnection(ctx context.Context) error {
	socket, err := a.connect(ctx)
	if err == nil {
		_ = socket.Close()
	}
	return err
}

func (a *adapter) connect(ctx context.Context) (*platforms.Socket, error) {
	socket, err := platforms.DialPlatformSocket(ctx, a.cfg.WSURL, nil)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(10 * time.Second)
	if earlier, ok := ctx.Deadline(); ok && earlier.Before(deadline) {
		deadline = earlier
	}
	_ = socket.SetReadDeadline(deadline)
	id := correlationPrefix + platforms.NewRequestID()
	if socket.JSON(ctx, command{CorrID: id, Cmd: "/u"}) == nil {
		for {
			var e wireEvent
			if socket.ReadJSON(&e) != nil {
				break
			}
			if e.CorrID == id || e.CorrID == "" && e.payload().Type == "activeUser" {
				if e.payload().Type == "activeUser" {
					return socket, nil
				}
				break
			}
		}
	}
	_ = socket.Close()
	return nil, platforms.PublicConnectionError("SimpleX did not return an active user.")
}

func (a *adapter) Start(ctx context.Context) error {
	err := a.StartSocket(ctx, func(ctx context.Context) (*platforms.Socket, error) {
		socket, err := a.connect(ctx)
		if err == nil {
			a.socket.Store(socket)
		}
		return socket, err
	}, a.read)
	if err != nil {
		a.socket.Store(nil)
	}
	return err
}

type wireEvent struct {
	CorrID string
	Resp   *response
	response
}

func (e wireEvent) payload() response {
	if e.Resp != nil {
		return *e.Resp
	}
	return e.response
}

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	defer a.socket.CompareAndSwap(socket, nil)
	_ = socket.SetReadDeadline(time.Now().Add(90 * time.Second))
	socket.SetPongHandler(func(string) error { return socket.SetReadDeadline(time.Now().Add(90 * time.Second)) })
	stop := platforms.RunSocketHeartbeat(ctx, socket, 30*time.Second, func(ctx context.Context) error {
		return socket.Write(ctx, websocket.PingMessage, nil)
	})
	defer stop()
	for {
		var e wireEvent
		if socket.ReadJSON(&e) != nil {
			return
		}
		if strings.HasPrefix(e.CorrID, correlationPrefix) {
			continue
		}
		payload := e.payload()
		switch payload.Type {
		case "receivedContactRequest", "contactRequest":
			id := payload.ContactRequest.ContactRequestID
			if a.cfg.AutoAccept && id > 0 {
				if err := writeCommand(ctx, socket, "/_accept "+strconv.FormatInt(id, 10)); err != nil {
					return
				}
			}
		case "newChatItems":
			for _, i := range payload.ChatItems {
				a.inbound(i)
			}
		case "newChatItem":
			a.inbound(payload.ChatItem)
		}
	}
}

func (a *adapter) inbound(i chatItem) {
	if m, ok := i.message(); ok {
		a.Dispatch(m, a, nil)
	}
}

func (i chatItem) message() (platforms.InboundMessage, bool) {
	item := i.ChatItem
	text := strings.TrimSpace(item.Content.MsgContent.Text)
	if item.Content.Type != "rcvMsgContent" || text == "" {
		return platforms.InboundMessage{}, false
	}
	m := platforms.InboundMessage{Text: text}
	if item.Meta.ItemID > 0 {
		m.MessageID = strconv.FormatInt(item.Meta.ItemID, 10)
	}
	switch i.ChatInfo.Type {
	case "direct":
		contact := i.ChatInfo.Contact
		if item.ChatDir.Type != "directRcv" || contact.ContactID <= 0 {
			return platforms.InboundMessage{}, false
		}
		m.ChatID = strconv.FormatInt(contact.ContactID, 10)
		m.SenderID, m.SenderName = m.ChatID, contact.Profile.name()
	case "group":
		group, member := i.ChatInfo.GroupInfo, item.ChatDir.GroupMember
		if item.ChatDir.Type != "groupRcv" || group.GroupID <= 0 {
			return platforms.InboundMessage{}, false
		}
		m.ChatID, m.IsGroup = "group:"+strconv.FormatInt(group.GroupID, 10), true
		m.SenderName = member.MemberProfile.name()
		if member.GroupMemberID > 0 {
			m.SenderID = strconv.FormatInt(member.GroupMemberID, 10)
		} else if json.Unmarshal(member.MemberID, &m.SenderID) != nil {
			var id int64
			if json.Unmarshal(member.MemberID, &id) == nil && id > 0 {
				m.SenderID = strconv.FormatInt(id, 10)
			}
		}
	default:
		return platforms.InboundMessage{}, false
	}
	return m, m.SenderID != ""
}

func writeCommand(ctx context.Context, socket *platforms.Socket, text string) error {
	return socket.JSON(ctx, command{CorrID: correlationPrefix + platforms.NewRequestID(), Cmd: text})
}

func (a *adapter) send(ctx context.Context, chat, text string, _ map[string]string) error {
	target := "@"
	if group, ok := strings.CutPrefix(chat, "group:"); ok {
		chat, target = group, "#"
	}
	id, err := strconv.ParseInt(chat, 10, 64)
	if err != nil || id <= 0 {
		return platforms.PublicConnectionError("Invalid SimpleX chat ID.")
	}
	socket := a.socket.Load()
	if socket == nil {
		return platforms.PublicConnectionError("SimpleX is not connected.")
	}
	target += strconv.FormatInt(id, 10)
	for _, chunk := range platforms.SplitPlatformText(a.Platform(), text) {
		if err := writeCommand(ctx, socket, "/_send "+target+" text "+chunk); err != nil {
			return err
		}
	}
	return nil
}
