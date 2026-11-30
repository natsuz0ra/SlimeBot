package yuanbao

import (
	"encoding/json"
	"io"
	"runtime"
	"strings"

	"slimebot/internal/platforms/pbwire"
)

const (
	request uint64 = iota
	response
	push
	pushAck
)

const (
	connModule = "conn_access"
	bizModule  = "yuanbao_openclaw_proxy"
)

type connMessage struct {
	kind, seq, status   uint64
	command, id, module string
	needAck             bool
	body                []byte
}

func (m connMessage) encode() []byte {
	var head []byte
	if m.kind != 0 {
		head = pbwire.AppendVarint(head, 1, m.kind)
	}
	head = addString(head, 2, m.command)
	if m.seq != 0 {
		head = pbwire.AppendVarint(head, 3, m.seq)
	}
	head = addString(head, 4, m.id)
	head = addString(head, 5, m.module)
	if m.needAck {
		head = pbwire.AppendVarint(head, 6, 1)
	}
	if m.status != 0 {
		head = pbwire.AppendVarint(head, 10, m.status)
	}
	raw := pbwire.AppendMessage(nil, 1, head)
	if len(m.body) != 0 {
		raw = pbwire.AppendBytes(raw, 2, m.body)
	}
	return raw
}

func decodeConn(data []byte) (connMessage, error) {
	var m connMessage
	err := fields(data, func(f pbwire.Field) error {
		switch f.Number {
		case 1:
			return fields(f.Data, func(f pbwire.Field) error {
				switch f.Number {
				case 1:
					m.kind = f.Uint64
				case 2:
					m.command = f.String()
				case 3:
					m.seq = f.Uint64
				case 4:
					m.id = f.String()
				case 5:
					m.module = f.String()
				case 6:
					m.needAck = f.Uint64 != 0
				case 10:
					m.status = f.Uint64
				}
				return nil
			})
		case 2:
			m.body = f.Data
		}
		return nil
	})
	return m, err
}

func addString(dst []byte, n int, value string) []byte {
	if value == "" {
		return dst
	}
	return pbwire.AppendString(dst, n, value)
}

func fields(data []byte, visit func(pbwire.Field) error) error {
	r := pbwire.NewReader(data)
	for {
		f, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := visit(f); err != nil {
			return err
		}
	}
}

func authBind(bot, source, token, version, env string) []byte {
	auth := pbwire.AppendString(nil, 1, bot)
	auth = pbwire.AppendString(auth, 2, source)
	auth = pbwire.AppendString(auth, 3, token)
	device := pbwire.AppendString(nil, 1, version)
	device = pbwire.AppendString(device, 2, runtime.GOOS)
	device = pbwire.AppendString(device, 10, "17")
	device = pbwire.AppendString(device, 24, version)
	body := pbwire.AppendString(nil, 1, "ybBot")
	body = pbwire.AppendMessage(body, 2, auth)
	body = pbwire.AppendMessage(body, 3, device)
	return addString(body, 5, env)
}

func bindAccepted(m connMessage) bool {
	var code uint64
	var connection string
	err := fields(m.body, func(f pbwire.Field) error {
		switch f.Number {
		case 1:
			code = f.Uint64
		case 3:
			connection = f.String()
		}
		return nil
	})
	return m.status == 0 && err == nil && code == 0 && connection != ""
}

func textElement(text string) []byte {
	content := pbwire.AppendString(nil, 1, text)
	return pbwire.AppendMessage(pbwire.AppendString(nil, 1, "TIMTextElem"), 2, content)
}

func sendC2C(id, peer, bot, text, group string) []byte {
	body := pbwire.AppendString(nil, 1, id)
	body = pbwire.AppendString(body, 2, peer)
	body = pbwire.AppendString(body, 3, bot)
	body = pbwire.AppendMessage(body, 5, textElement(text))
	return addString(body, 6, group)
}

func sendGroup(id, group, bot, text, reference string) []byte {
	body := pbwire.AppendString(nil, 1, id)
	body = pbwire.AppendString(body, 2, group)
	body = pbwire.AppendString(body, 3, bot)
	body = pbwire.AppendMessage(body, 6, textElement(text))
	return addString(body, 7, reference)
}

type messageElement struct{ kind, text, custom string }
type inboundPush struct {
	command, from, name, group, groupID, privateGroup, key, id string
	seq                                                        uint64
	body                                                       []messageElement
}

func decodePush(data []byte) (inboundPush, error) {
	if len(data) > 0 && data[0] == '{' {
		return decodeJSONPush(data)
	}
	var m inboundPush
	err := fields(data, func(f pbwire.Field) error {
		switch f.Number {
		case 1:
			m.command = f.String()
		case 2:
			m.from = f.String()
		case 4:
			m.name = f.String()
		case 5:
			m.groupID = f.String()
		case 6:
			m.group = f.String()
		case 8:
			m.seq = f.Uint64
		case 11:
			m.key = f.String()
		case 12:
			m.id = f.String()
		case 13:
			elem, err := decodeElement(f.Data)
			if err != nil {
				return err
			}
			m.body = append(m.body, elem)
		case 19:
			m.privateGroup = f.String()
		}
		return nil
	})
	return m, err
}

func decodeElement(data []byte) (messageElement, error) {
	var e messageElement
	err := fields(data, func(f pbwire.Field) error {
		switch f.Number {
		case 1:
			e.kind = f.String()
		case 2:
			return fields(f.Data, func(f pbwire.Field) error {
				switch f.Number {
				case 1:
					e.text = f.String()
				case 4:
					e.custom = f.String()
				}
				return nil
			})
		}
		return nil
	})
	return e, err
}

func decodeJSONPush(data []byte) (inboundPush, error) {
	type element struct {
		Type          string          `json:"msg_type"`
		Content       json.RawMessage `json:"msg_content"`
		LegacyType    string          `json:"MsgType"`
		LegacyContent json.RawMessage `json:"MsgContent"`
	}
	var raw struct {
		Command      string    `json:"callback_command"`
		From         string    `json:"from_account"`
		LegacyFrom   string    `json:"From_Account"`
		Name         string    `json:"sender_nickname"`
		Group        string    `json:"group_code"`
		GroupID      string    `json:"group_id"`
		LegacyGroup  string    `json:"GroupId"`
		PrivateGroup string    `json:"private_from_group_code"`
		ID           string    `json:"msg_id"`
		Key          string    `json:"msg_key"`
		LegacyKey    string    `json:"MsgKey"`
		Seq          uint64    `json:"msg_seq"`
		LegacySeq    uint64    `json:"MsgSeq"`
		Body         []element `json:"msg_body"`
		LegacyBody   []element `json:"MsgBody"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return inboundPush{}, err
	}
	m := inboundPush{command: raw.Command, from: first(raw.From, raw.LegacyFrom), name: raw.Name, group: first(raw.Group, raw.LegacyGroup, raw.GroupID),
		privateGroup: raw.PrivateGroup, id: raw.ID, key: first(raw.Key, raw.LegacyKey), seq: max(raw.Seq, raw.LegacySeq)}
	if len(raw.Body) == 0 {
		raw.Body = raw.LegacyBody
	}
	for _, part := range raw.Body {
		data := part.Content
		if len(data) == 0 {
			data = part.LegacyContent
		}
		var content struct{ Text, Data string }
		if json.Unmarshal(data, &content) != nil {
			var nested string
			if json.Unmarshal(data, &nested) != nil {
				continue
			}
			if json.Unmarshal([]byte(nested), &content) != nil {
				content.Text = nested
			}
		}
		m.body = append(m.body, messageElement{first(part.Type, part.LegacyType), content.Text, content.Data})
	}
	return m, nil
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (m inboundPush) text(bot string) (string, bool) {
	var text strings.Builder
	mentioned := false
	for _, e := range m.body {
		switch e.kind {
		case "TIMTextElem":
			text.WriteString(e.text)
		case "TIMCustomElem":
			var mention struct {
				Type int    `json:"elem_type"`
				User string `json:"user_id"`
			}
			if json.Unmarshal([]byte(e.custom), &mention) == nil && mention.Type == 1002 && bot != "" && mention.User == bot {
				mentioned = true
			}
		}
	}
	return strings.TrimSpace(text.String()), mentioned
}
