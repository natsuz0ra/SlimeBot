package signal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type config struct{ HTTPURL, Account string }

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    config
	client *http.Client
	api    string
}

type envelope struct {
	Source, SourceNumber, SourceUUID, SourceName string
	Timestamp                                    int64
	SyncMessage                                  json.RawMessage
	DataMessage                                  *struct {
		Message   string
		Timestamp int64
		GroupInfo struct{ GroupID string }
		Mentions  []struct{ Number, UUID string }
	}
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{client: platforms.AdapterHTTPClient(15 * time.Second)}
	rt, err := platforms.NewAdapterRuntime("signal", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	a.api = strings.TrimRight(a.cfg.HTTPURL, "/") + "/api/v1"
	return a, nil
}

func (a *adapter) TestConnection(ctx context.Context) error {
	return platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/check", nil, nil, nil)
}

func (a *adapter) Start(ctx context.Context) error {
	h := http.Header{"Accept": {"text/event-stream"}}
	endpoint := a.api + "/events?" + url.Values{"account": {a.cfg.Account}}.Encode()
	return a.StartHTTPStream(ctx, platforms.AdapterHTTPClient(0), endpoint, h, func(r io.Reader) {
		a.read(r, h)
	})
}

func (a *adapter) read(r io.Reader, headers http.Header) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), platforms.MaxPlatformPayload)
	var data bytes.Buffer
	id := headers.Get("Last-Event-ID")
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if data.Len() != 0 {
				a.inbound(data.Bytes())
				data.Reset()
			}
			if id == "" {
				headers.Del("Last-Event-ID")
			} else {
				headers.Set("Last-Event-ID", id)
			}
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "id":
			if !strings.ContainsAny(value, "\x00\r\n") {
				id = value
			}
		case "data":
			if data.Len()+len(value)+1 > platforms.MaxPlatformPayload {
				return
			}
			data.WriteString(value)
			data.WriteByte('\n')
		}
	}
}

func (a *adapter) inbound(data []byte) {
	var event struct {
		receivedEvent
		Params *receivedEvent
	}
	if json.Unmarshal(data, &event) != nil {
		return
	}
	received := event.receivedEvent
	if event.Params != nil {
		received = *event.Params
	}
	if received.Account != "" && received.Account != a.cfg.Account {
		return
	}
	e := received.Envelope
	if e == nil {
		e = &envelope{}
		if json.Unmarshal(data, e) != nil {
			return
		}
	}
	if m, ok := a.message(*e); ok {
		a.Dispatch(m, a, nil)
	}
}

type receivedEvent struct {
	Account  string
	Envelope *envelope
}

func (a *adapter) message(e envelope) (platforms.InboundMessage, bool) {
	d := e.DataMessage
	if d == nil || len(e.SyncMessage) != 0 && string(e.SyncMessage) != "null" ||
		a.cfg.Account == e.SourceNumber || a.cfg.Account == e.Source || strings.EqualFold(a.cfg.Account, e.SourceUUID) {
		return platforms.InboundMessage{}, false
	}
	sender := e.SourceNumber
	if sender == "" {
		sender = e.SourceUUID
	}
	if sender == "" {
		sender = e.Source
	}
	text := strings.TrimSpace(d.Message)
	chat := sender
	group := d.GroupInfo.GroupID != ""
	if group {
		chat = "group:" + d.GroupInfo.GroupID
	}
	mentioned := false
	for _, mention := range d.Mentions {
		if mention.Number == a.cfg.Account || strings.EqualFold(mention.UUID, a.cfg.Account) {
			mentioned = true
			break
		}
	}
	address := "@" + a.cfg.Account
	if rest, ok := strings.CutPrefix(text, address); ok && (rest == "" || strings.ContainsRune(" :,\t\n", rune(rest[0]))) {
		mentioned = true
		text = strings.TrimLeft(rest, " :,\t\n")
	}
	stamp := d.Timestamp
	if stamp == 0 {
		stamp = e.Timestamp
	}
	id := ""
	if stamp != 0 {
		id = sender + ":" + strconv.FormatInt(stamp, 10)
	}
	return platforms.InboundMessage{ChatID: chat, SenderID: sender, SenderName: e.SourceName, MessageID: id,
		IsGroup: group, IsMentioned: mentioned, Text: text}, sender != "" && text != ""
}

func (a *adapter) send(ctx context.Context, chat, text string, _ map[string]string) error {
	params := map[string]any{"account": a.cfg.Account}
	if group, ok := strings.CutPrefix(chat, "group:"); ok {
		params["groupId"] = group
	} else {
		params["recipient"] = []string{chat}
	}
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, true)), func(chunk string) error {
		params["message"] = chunk
		input := map[string]any{"jsonrpc": "2.0", "id": platforms.NewRequestID(), "method": "send", "params": params}
		var response struct {
			Error  json.RawMessage
			Result json.RawMessage
		}
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/rpc", nil, input, &response); err != nil {
			return err
		}
		if len(response.Error) != 0 && string(response.Error) != "null" || len(response.Result) == 0 {
			return platforms.PublicConnectionError("Signal rejected the message.")
		}
		return nil
	})
}
