package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/pbwire"
)

type frameHeader struct{ key, value string }

type frame struct {
	seq, log, service, method uint64
	headers                   []frameHeader
	encoding, typ, logNew     string
	payload                   []byte
}

func (f frame) header(key string) string {
	for _, h := range f.headers {
		if h.key == key {
			return h.value
		}
	}
	return ""
}

func (f frame) encode() []byte {
	var raw []byte
	raw = pbwire.AppendVarint(raw, 1, f.seq)
	raw = pbwire.AppendVarint(raw, 2, f.log)
	raw = pbwire.AppendVarint(raw, 3, f.service)
	raw = pbwire.AppendVarint(raw, 4, f.method)
	for _, h := range f.headers {
		data := pbwire.AppendString(nil, 1, h.key)
		raw = pbwire.AppendMessage(raw, 5, pbwire.AppendString(data, 2, h.value))
	}
	if f.encoding != "" {
		raw = pbwire.AppendString(raw, 6, f.encoding)
	}
	if f.typ != "" {
		raw = pbwire.AppendString(raw, 7, f.typ)
	}
	if f.payload != nil {
		raw = pbwire.AppendBytes(raw, 8, f.payload)
	}
	if f.logNew != "" {
		raw = pbwire.AppendString(raw, 9, f.logNew)
	}
	return raw
}

func decodeFrame(raw []byte) (frame, error) {
	f := frame{}
	r := pbwire.NewReader(raw)
	for {
		field, err := r.Next()
		if err == io.EOF {
			return f, nil
		}
		if err != nil {
			return frame{}, err
		}
		switch field.Number {
		case 1:
			f.seq = field.Uint64
		case 2:
			f.log = field.Uint64
		case 3:
			f.service = field.Uint64
		case 4:
			f.method = field.Uint64
		case 5:
			h, err := decodeHeader(field.Message())
			if err != nil {
				return frame{}, err
			}
			f.headers = append(f.headers, h)
		case 6:
			f.encoding = field.String()
		case 7:
			f.typ = field.String()
		case 8:
			f.payload = field.Data
		case 9:
			f.logNew = field.String()
		}
	}
}

func decodeHeader(r *pbwire.Reader) (frameHeader, error) {
	var header frameHeader
	for {
		f, err := r.Next()
		if err == io.EOF {
			return header, nil
		}
		if err != nil {
			return frameHeader{}, err
		}
		switch f.Number {
		case 1:
			header.key = f.String()
		case 2:
			header.value = f.String()
		}
	}
}

func (a *adapter) connect(ctx context.Context) (*platforms.Socket, error) {
	var response struct {
		Code int
		Data struct {
			URL          string
			ClientConfig struct{ PingInterval int }
		}
	}
	h := http.Header{"Locale": {"en"}}
	payload := map[string]string{"AppID": a.cfg.AppID, "AppSecret": a.cfg.AppSecret}
	if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/callback/ws/endpoint", h, payload, &response); err != nil {
		return nil, err
	}
	u, err := url.Parse(response.Data.URL)
	if response.Code != 0 || err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "wss" && u.Scheme != "ws") {
		return nil, platforms.PublicConnectionError("Feishu did not return a valid WebSocket endpoint.")
	}
	service, err := strconv.ParseInt(u.Query().Get("service_id"), 10, 32)
	if err != nil {
		return nil, platforms.PublicConnectionError("Feishu did not return a valid WebSocket service ID.")
	}
	a.service = uint64(service)
	a.ping = pingInterval(response.Data.ClientConfig.PingInterval)
	return platforms.DialPlatformSocket(ctx, u.String(), nil)
}

func pingInterval(seconds int) time.Duration {
	if seconds <= 0 {
		return 120 * time.Second
	}
	return time.Duration(min(seconds, 300)) * time.Second
}

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	interval := a.ping
	ping := frame{service: a.service, headers: []frameHeader{{"type", "ping"}}}
	if socket.Write(ctx, websocket.BinaryMessage, ping.encode()) != nil {
		return
	}
	stop := platforms.RunSocketHeartbeat(ctx, socket, interval, func(ctx context.Context) error {
		return socket.Write(ctx, websocket.BinaryMessage, ping.encode())
	})
	defer stop()
	fragments := make(map[string]*frameParts)
	for {
		_ = socket.SetReadDeadline(time.Now().Add(2*interval + 10*time.Second))
		kind, data, err := socket.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			continue
		}
		f, err := decodeFrame(data)
		if err != nil {
			continue
		}
		typ := f.header("type")
		if f.method == 0 && typ == "ping" {
			f.headers = []frameHeader{{"type", "pong"}}
			if socket.Write(ctx, websocket.BinaryMessage, f.encode()) != nil {
				return
			}
			continue
		}
		if f.method != 1 || (typ != "event" && typ != "card") {
			continue
		}
		body := assembleFrame(fragments, f)
		if body == nil {
			continue
		}
		f.payload = []byte(`{"code":200}`)
		f.headers = append(f.headers, frameHeader{"biz_rt", "0"})
		if socket.Write(ctx, websocket.BinaryMessage, f.encode()) != nil {
			return
		}
		var e eventPayload
		if json.Unmarshal(body, &e) == nil {
			a.handle(e, typ, body)
		}
	}
}

type frameParts struct {
	expires     time.Time
	parts       [][]byte
	count, size int
}

func assembleFrame(pending map[string]*frameParts, f frame) []byte {
	s, err := strconv.Atoi(f.header("sum"))
	if f.header("sum") == "" || s == 1 {
		return f.payload
	}
	seq, seqErr := strconv.Atoi(f.header("seq"))
	id := f.header("message_id")
	if err != nil || seqErr != nil || s < 2 || s > 64 || seq < 0 || seq >= s || id == "" {
		return nil
	}
	now := time.Now()
	for key, p := range pending {
		if !now.Before(p.expires) {
			delete(pending, key)
		}
	}
	p := pending[id]
	if p == nil {
		if len(pending) >= 16 {
			return nil
		}
		p = &frameParts{expires: now.Add(30 * time.Second), parts: make([][]byte, s)}
		pending[id] = p
	}
	if len(p.parts) != s || p.parts[seq] != nil {
		return nil
	}
	p.size += len(f.payload)
	if p.size > platforms.MaxPlatformPayload {
		delete(pending, id)
		return nil
	}
	p.parts[seq] = append([]byte{}, f.payload...)
	p.count++
	if p.count != s {
		return nil
	}
	delete(pending, id)
	return bytes.Join(p.parts, nil)
}
