package qqbot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"

	"slimebot/internal/logging"
	"slimebot/internal/platforms"
)

const intents = (1 << 25) | (1 << 30) | (1 << 12) | (1 << 26)
const codeTokenExpiredOrMissing = 11244

type config struct {
	AppID, ClientSecret string
	Sandbox             bool
	MarkdownSupport     bool
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg           config
	client        *http.Client
	api, oauth    string
	token         platforms.ExpiringToken
	interval      time.Duration
	session, self string
	seq           atomic.Int64
	latest        platforms.ContextCache[*reply]
	replies       platforms.ContextCache[*reply]
}

type reply struct {
	id       string
	sequence atomic.Uint32
}

type gatewayFrame struct {
	Op   int             `json:"op"`
	Data json.RawMessage `json:"d"`
	Seq  *int64          `json:"s"`
	Type string          `json:"t"`
}

type inboundMessage struct {
	ID, Content string
	ChannelID   string `json:"channel_id"`
	GuildID     string `json:"guild_id"`
	GroupOpenID string `json:"group_openid"`
	Author      struct {
		ID, Username string
		Bot          bool
		OpenID       string `json:"user_openid"`
		MemberID     string `json:"member_openid"`
	}
}

var botMention = regexp.MustCompile(`^<@!?[0-9]+>\s*`)
var linkHost = regexp.MustCompile(`(?i)(?:https?://|\bwww\.)(?:\[[a-f0-9:.]+\]|[\pL\pN_-]+(?:\.[\pL\pN_-]+)*)`)

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{
		cfg:    config{MarkdownSupport: true},
		client: platforms.AdapterHTTPClient(15 * time.Second),
		api:    "https://api.sgroup.qq.com",
		oauth:  "https://bots.qq.com/app/getAppAccessToken",
	}
	rt, err := platforms.NewAdapterRuntime("qqbot", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	if a.cfg.Sandbox {
		a.api = "https://sandbox.api.sgroup.qq.com"
	}
	a.seq.Store(-1)
	a.AdapterRuntime = rt
	a.AdapterSender.Send = a.send
	return a, nil
}

func (a *adapter) access(ctx context.Context) (string, error) {
	return a.token.Get(ctx, func(ctx context.Context) (string, time.Duration, error) {
		var response struct {
			Token   string      `json:"access_token"`
			Expires json.Number `json:"expires_in"`
		}
		payload := map[string]string{"appId": a.cfg.AppID, "clientSecret": a.cfg.ClientSecret}
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.oauth, nil, payload, &response); err != nil {
			return "", 0, err
		}
		seconds, _ := response.Expires.Int64()
		return response.Token, time.Duration(seconds) * time.Second, nil
	})
}

func (a *adapter) auth(token string) http.Header {
	return http.Header{"Authorization": {"QQBot " + token}}
}

func (a *adapter) gateway(ctx context.Context, token string) (string, error) {
	var response struct{ URL string }
	if err := platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/gateway", a.auth(token), nil, &response); err != nil {
		return "", err
	}
	u, err := url.Parse(response.URL)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "wss" && u.Scheme != "ws") {
		return "", platforms.PublicConnectionError("QQ Bot did not return a valid Gateway endpoint.")
	}
	return u.String(), nil
}

func (a *adapter) TestConnection(ctx context.Context) error {
	token, err := a.access(ctx)
	if err != nil {
		return err
	}
	_, err = a.gateway(ctx, token)
	return err
}

func (a *adapter) Start(ctx context.Context) error { return a.StartSocket(ctx, a.connect, a.read) }

func (a *adapter) connect(ctx context.Context) (*platforms.Socket, error) {
	token, err := a.access(ctx)
	if err != nil {
		return nil, err
	}
	endpoint, err := a.gateway(ctx, token)
	if err != nil {
		var status platforms.PlatformHTTPError
		if errors.As(err, &status) && int(status) == http.StatusUnauthorized {
			a.token.Invalidate(token)
		}
		return nil, err
	}
	socket, err := platforms.DialPlatformSocket(ctx, endpoint, nil)
	if err != nil {
		return nil, err
	}
	_ = socket.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello gatewayFrame
	var data struct {
		Interval int `json:"heartbeat_interval"`
	}
	if socket.ReadJSON(&hello) != nil || hello.Op != 10 || json.Unmarshal(hello.Data, &data) != nil || data.Interval <= 0 {
		_ = socket.Close()
		return nil, platforms.PublicConnectionError("QQ Bot Gateway did not complete Hello.")
	}
	a.interval = time.Duration(min(data.Interval, 300000)) * time.Millisecond * 4 / 5
	op := 2
	var payload any = map[string]any{"token": "QQBot " + token, "intents": intents, "shard": []int{0, 1},
		"properties": map[string]string{"$os": runtime.GOOS, "$browser": "SlimeBot", "$device": "SlimeBot"}}
	if a.session != "" && a.seq.Load() >= 0 {
		op = 6
		payload = map[string]any{"token": "QQBot " + token, "session_id": a.session, "seq": a.seq.Load()}
	}
	if err := socket.JSON(ctx, map[string]any{"op": op, "d": payload}); err != nil {
		_ = socket.Close()
		return nil, err
	}
	return socket, nil
}

func (a *adapter) reset() { a.session = ""; a.seq.Store(-1) }

func (a *adapter) read(ctx context.Context, socket *platforms.Socket) {
	var pending atomic.Bool
	ping := func(ctx context.Context) error {
		var seq any
		if s := a.seq.Load(); s >= 0 {
			seq = s
		}
		pending.Store(true)
		return socket.JSON(ctx, map[string]any{"op": 1, "d": seq})
	}
	stop := platforms.RunSocketHeartbeat(ctx, socket, a.interval, func(ctx context.Context) error {
		if pending.Load() {
			return platforms.PublicConnectionError("QQ Bot Gateway missed a heartbeat acknowledgement.")
		}
		return ping(ctx)
	})
	defer stop()
	for {
		_ = socket.SetReadDeadline(time.Now().Add(2*a.interval + 10*time.Second))
		var f gatewayFrame
		if err := socket.ReadJSON(&f); err != nil {
			if websocket.IsCloseError(err, 4004, 4006, 4007, 4009) {
				a.reset()
			}
			return
		}
		if f.Seq != nil {
			a.seq.Store(*f.Seq)
		}
		switch f.Op {
		case 0:
			if f.Type == "READY" {
				var ready struct {
					Session string `json:"session_id"`
					User    struct{ ID string }
				}
				if json.Unmarshal(f.Data, &ready) == nil {
					a.session, a.self = ready.Session, ready.User.ID
				}
				continue
			}
			var m inboundMessage
			if json.Unmarshal(f.Data, &m) == nil {
				a.inbound(f.Type, m)
			}
		case 1:
			if ping(ctx) != nil {
				return
			}
		case 7:
			return
		case 9:
			var resume bool
			_ = json.Unmarshal(f.Data, &resume)
			if !resume {
				a.reset()
			}
			return
		case 11:
			pending.Store(false)
		}
	}
}

func (a *adapter) inbound(kind string, e inboundMessage) {
	if e.Author.Bot || a.self != "" && e.Author.ID == a.self {
		return
	}
	m := platforms.InboundMessage{MessageID: e.ID, SenderID: e.Author.ID, SenderName: e.Author.Username, Text: strings.TrimSpace(e.Content)}
	switch kind {
	case "C2C_MESSAGE_CREATE":
		m.SenderID = e.Author.OpenID
		if m.SenderID == "" {
			m.SenderID = e.Author.ID
		}
		if m.SenderID == "" {
			return
		}
		m.ChatID = "c2c:" + m.SenderID
	case "GROUP_AT_MESSAGE_CREATE":
		if e.GroupOpenID == "" {
			return
		}
		m.SenderID = e.Author.MemberID
		if m.SenderID == "" {
			m.SenderID = e.Author.ID
		}
		m.ChatID, m.IsGroup, m.IsMentioned = "group:"+e.GroupOpenID, true, true
	case "AT_MESSAGE_CREATE", "GUILD_AT_MESSAGE_CREATE", "GUILD_MESSAGE_CREATE":
		if e.ChannelID == "" {
			return
		}
		m.ChatID, m.IsGroup, m.IsMentioned = "channel:"+e.ChannelID, true, kind != "GUILD_MESSAGE_CREATE"
	case "DIRECT_MESSAGE_CREATE":
		if e.GuildID == "" {
			return
		}
		m.ChatID = "dms:" + e.GuildID
	default:
		return
	}
	if m.IsMentioned {
		m.Text = strings.TrimSpace(botMention.ReplaceAllString(m.Text, ""))
	}
	if a.Policy.Allows(m) && m.SenderID != "" && m.MessageID != "" {
		key := m.ChatID + "\x00" + m.MessageID
		if a.replies.Get(key) == nil {
			r := &reply{id: m.MessageID}
			a.replies.Put(key, r)
			a.latest.Put(m.ChatID, r)
		}
		m.Metadata = map[string]string{"messageID": m.MessageID}
	}
	a.Dispatch(m, a, nil)
}

func replyPath(chat string) (string, error) {
	kind, id, ok := strings.Cut(chat, ":")
	if !ok || id == "" || id == "." || id == ".." {
		return "", platforms.PublicConnectionError("Invalid QQ Bot chat ID.")
	}
	id = url.PathEscape(id)
	switch kind {
	case "c2c":
		return "/v2/users/" + id + "/messages", nil
	case "group":
		return "/v2/groups/" + id + "/messages", nil
	case "channel":
		return "/channels/" + id + "/messages", nil
	case "dms":
		return "/dms/" + id + "/messages", nil
	}
	return "", platforms.PublicConnectionError("Invalid QQ Bot conversation type.")
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	path, err := replyPath(chat)
	if err != nil {
		return err
	}
	var r *reply
	if id := meta["messageID"]; id != "" {
		r = a.replies.Get(chat + "\x00" + id)
		if r == nil {
			return platforms.PublicConnectionError("QQ Bot reply context expired.")
		}
	} else {
		r = a.latest.Get(chat)
	}
	v2 := strings.HasPrefix(path, "/v2/")
	nativeMarkdown := v2 && a.cfg.MarkdownSupport
	tryMarkdown := nativeMarkdown
	var chunks []string
	if nativeMarkdown {
		chunks = platforms.SplitMarkdownText(a.Platform(), text)
	} else {
		chunks = platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, false))
	}
	var sendPlain func(string) error
	sendPlain = func(chunk string) error {
		err := a.deliver(ctx, path, replyPayload(chunk, r, v2))
		var rejection *platforms.PlatformResponseError
		if !errors.As(err, &rejection) {
			return err
		}
		if isLinkRejection(rejection) {
			defanged := defangLinks(chunk)
			if defanged != chunk {
				logging.Warn("qqbot_message_link_rejected", "chat_id", chat, "http_status", int(rejection.Status),
					"provider_code", rejection.Code, "provider_message", rejection.BodySnippet)
				chunk = defanged
				err = a.deliver(ctx, path, replyPayload(chunk, r, v2))
				if !errors.As(err, &rejection) {
					return err
				}
			}
		}
		if isLengthRejection(rejection) {
			return retryShorterMessage(chat, chunk, false, rejection, sendPlain)
		}
		return err
	}
	var sendChunk func(string) error
	sendChunk = func(chunk string) error {
		if tryMarkdown {
			payload := replyPayload(chunk, r, true)
			delete(payload, "content")
			payload["msg_type"] = 2
			payload["markdown"] = map[string]string{"content": chunk}
			err := a.deliver(ctx, path, payload)
			var rejected *platforms.PlatformResponseError
			if !errors.As(err, &rejected) {
				return err
			}
			if isLengthRejection(rejected) {
				return retryShorterMessage(chat, chunk, true, rejected, sendChunk)
			}
			if !canFallbackToText(rejected.Status) {
				return err
			}
			// The provider explicitly rejected Markdown. Use text for the
			// rest of this reply as well.
			tryMarkdown = false
		}
		if nativeMarkdown {
			chunk = platforms.StripMarkdown(chunk, false)
			if chunk == "" {
				return nil
			}
		}
		return sendPlain(chunk)
	}
	return platforms.SendTextChunks(chunks, sendChunk)
}

func retryShorterMessage(chat, chunk string, markdown bool, rejection *platforms.PlatformResponseError, send func(string) error) error {
	const minSplitRunes = 200
	size := utf8.RuneCountInString(chunk)
	if size <= minSplitRunes {
		return rejection
	}
	left, right := platforms.BisectMessageText(chunk, markdown)
	if left == "" || right == "" || utf8.RuneCountInString(left) >= size || utf8.RuneCountInString(right) >= size {
		return rejection
	}
	logging.Warn("qqbot_message_length_rejected", "chat_id", chat, "http_status", int(rejection.Status),
		"provider_code", rejection.Code, "provider_message", rejection.BodySnippet, "runes", size)
	return platforms.SendTextChunks([]string{left, right}, send)
}

func canFallbackToText(status platforms.PlatformHTTPError) bool {
	return status == 0 || status == http.StatusBadRequest || status == http.StatusForbidden || status == http.StatusUnprocessableEntity
}

func replyPayload(content string, r *reply, v2 bool) map[string]any {
	payload := map[string]any{"content": content}
	if v2 {
		payload["msg_type"] = 0
	}
	if r != nil {
		payload["msg_id"] = r.id
		if v2 {
			payload["msg_seq"] = r.sequence.Add(1)
		}
	}
	return payload
}

func isLinkRejection(err *platforms.PlatformResponseError) bool {
	message := strings.ToLower(err.BodySnippet)
	return err.Code == 40054005 || err.Code == 304003 || strings.Contains(message, "url") ||
		strings.Contains(message, "link") || strings.Contains(message, "链接") || strings.Contains(message, "外链")
}

var lengthMetric = regexp.MustCompile(`\b(length|bytes?|characters?|size)\b|长度|字数|字符|字节`)
var upperLimit = regexp.MustCompile(`\b(exceed\w*|limit\w*|max(?:imum)?)\b|超|限制|上限|最多`)
var authDiagnostic = regexp.MustCompile(`\b(token|authorization|authentication|credentials?|signature|app[_ ]?id)\b|unauthori[sz]ed|鉴权|授权|凭证|密钥|签名`)

func isLengthRejection(err *platforms.PlatformResponseError) bool {
	switch err.Status {
	case 0, http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
	default:
		return false
	}
	switch err.Code {
	case http.StatusUnauthorized, http.StatusForbidden, codeTokenExpiredOrMissing:
		return false
	}
	message := strings.ToLower(err.BodySnippet)
	if isLinkRejection(err) || authDiagnostic.MatchString(message) {
		return false
	}
	return err.Status == http.StatusRequestEntityTooLarge || err.Code == http.StatusRequestEntityTooLarge ||
		strings.Contains(message, "too long") || strings.Contains(message, "too large") ||
		strings.Contains(message, "过长") || strings.Contains(message, "超长") ||
		lengthMetric.MatchString(message) && upperLimit.MatchString(message)
}

func defangLinks(content string) string {
	return linkHost.ReplaceAllStringFunc(content, func(link string) string {
		if _, host, ok := strings.Cut(link, "://"); ok {
			link = host
		}
		return strings.ReplaceAll(link, ".", "[.]")
	})
}

func (a *adapter) deliver(ctx context.Context, path string, payload any) error {
	return a.token.RetryWithFreshToken(ctx, a.access, func(token string, _ bool) (bool, error) {
		var response struct {
			Code    json.Number
			Message string
		}
		err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+path, a.auth(token), payload, &response)
		if err != nil {
			var rejection *platforms.PlatformResponseError
			if errors.As(err, &rejection) {
				rejection.BodySnippet = platforms.SanitizePlatformDiagnostic(rejection.BodySnippet, a.cfg.ClientSecret)
			}
			var status platforms.PlatformHTTPError
			return errors.As(err, &status) && int(status) == http.StatusUnauthorized, err
		}
		if code, _ := response.Code.Int64(); code != 0 {
			return false, &platforms.PlatformResponseError{Code: int(code),
				BodySnippet: platforms.SanitizePlatformDiagnostic(response.Message, token, a.cfg.ClientSecret)}
		}
		return false, nil
	})
}
