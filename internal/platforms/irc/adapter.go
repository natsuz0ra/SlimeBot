package irc

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"slimebot/internal/platforms"
)

type config struct {
	Server, Nick, Password, SASLUsername, SASLPassword, Channels string
	Port                                                         int
	UseTLS                                                       bool
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg      config
	channels []string
	active   atomic.Pointer[connection]
}

type connection struct {
	net.Conn
	raw    net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
	stop   func() bool
	nick   string
}

type frame struct {
	tags, prefix, command string
	args                  []string
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{cfg: config{Port: 6697, UseTLS: true}}
	rt, err := platforms.NewAdapterRuntime("irc", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	a.channels = strings.FieldsFunc(a.cfg.Channels, func(r rune) bool { return r == ',' || r == '\r' || r == '\n' })
	for i, channel := range a.channels {
		a.channels[i] = strings.TrimSpace(channel)
	}
	return a, nil
}

func (a *adapter) TestConnection(ctx context.Context) error {
	c, err := a.register(ctx)
	if err != nil {
		return err
	}
	defer c.close()
	return c.write(ctx, "QUIT :Connection test complete")
}

func (a *adapter) Start(ctx context.Context) error {
	first, err := a.register(ctx)
	if err != nil {
		return err
	}
	err = a.StartWorker(ctx, func(ctx context.Context) {
		c := first
		var err error
		var backoff platforms.PlatformBackoff
		for {
			if err == nil {
				started := time.Now()
				a.listen(ctx, c)
				if time.Since(started) >= time.Minute {
					backoff.Reset()
				}
				err = platforms.PublicConnectionError("IRC disconnected. Reconnecting.")
			}
			if ctx.Err() != nil {
				return
			}
			a.Connected(err)
			if !backoff.Wait(ctx) {
				return
			}
			c, err = a.register(ctx)
		}
	})
	if err != nil {
		first.close()
	}
	return err
}

func validAtom(value string) bool {
	return value != "" && !strings.ContainsAny(value, " \t\r\n\x00:,")
}

func (a *adapter) register(ctx context.Context) (*connection, error) {
	cfg := a.cfg
	if cfg.Server == "" || cfg.Port <= 0 || cfg.Port > 65535 || !validAtom(cfg.Nick) ||
		strings.ContainsAny(cfg.Password, "\r\n\x00") || strings.ContainsRune(cfg.SASLUsername+cfg.SASLPassword, 0) ||
		(cfg.SASLUsername == "") != (cfg.SASLPassword == "") {
		return nil, platforms.PublicConnectionError("Invalid IRC server or authentication configuration.")
	}
	for _, channel := range a.channels {
		if channel != "" && !validAtom(channel) {
			return nil, platforms.PublicConnectionError("Invalid IRC channel.")
		}
	}
	handshake, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	dialer := &net.Dialer{}
	address := net.JoinHostPort(cfg.Server, strconv.Itoa(cfg.Port))
	raw, err := dialer.DialContext(handshake, "tcp", address)
	if err != nil {
		return nil, platforms.PublicConnectionError("Unable to reach the IRC server.")
	}
	var conn net.Conn = raw
	closeOnCancel := context.AfterFunc(ctx, func() { _ = raw.Close() })
	deadline, _ := handshake.Deadline()
	_ = conn.SetDeadline(deadline)
	if cfg.UseTLS {
		secure := tls.Client(raw, &tls.Config{ServerName: cfg.Server, MinVersion: tls.VersionTLS12})
		if secure.HandshakeContext(handshake) != nil {
			closeOnCancel()
			_ = raw.Close()
			return nil, platforms.PublicConnectionError("IRC TLS handshake failed.")
		}
		conn = secure
	}
	c := &connection{Conn: conn, raw: raw, reader: bufio.NewReaderSize(conn, 8192), stop: closeOnCancel, nick: cfg.Nick}
	if err := a.authenticate(handshake, c); err != nil {
		c.close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

func (a *adapter) authenticate(ctx context.Context, c *connection) error {
	cfg := a.cfg
	if cfg.Password != "" {
		if err := c.write(ctx, "PASS :"+cfg.Password); err != nil {
			return err
		}
	}
	sasl := cfg.SASLUsername != ""
	if sasl {
		if err := c.write(ctx, "CAP REQ :sasl"); err != nil {
			return err
		}
	}
	if err := c.write(ctx, "NICK "+cfg.Nick); err != nil {
		return err
	}
	if err := c.write(ctx, "USER "+cfg.Nick+" 0 * :SlimeBot"); err != nil {
		return err
	}
	registered := !sasl
	for {
		f, err := c.read()
		if err != nil {
			return platforms.PublicConnectionError("IRC server did not complete registration.")
		}
		switch f.command {
		case "PING":
			if err := c.pong(ctx, f); err != nil {
				return err
			}
		case "CAP":
			if sasl && len(f.args) >= 3 {
				switch f.args[1] {
				case "ACK":
					if err := c.write(ctx, "AUTHENTICATE PLAIN"); err != nil {
						return err
					}
				case "NAK":
					return platforms.PublicConnectionError("IRC server does not offer SASL authentication.")
				}
			}
		case "AUTHENTICATE":
			if sasl && len(f.args) == 1 && f.args[0] == "+" {
				if err := c.authenticatePlain(ctx, cfg.SASLUsername, cfg.SASLPassword); err != nil {
					return err
				}
			}
		case "903":
			registered = true
			if err := c.write(ctx, "CAP END"); err != nil {
				return err
			}
		case "001":
			if !registered {
				return platforms.PublicConnectionError("IRC SASL authentication did not complete.")
			}
			if len(f.args) > 0 {
				c.nick = f.args[0]
			}
			return nil
		case "431", "432", "433", "436", "464", "465", "902", "904", "905", "906", "907", "ERROR":
			return platforms.PublicConnectionError("IRC server rejected registration or authentication.")
		}
	}
}

func (c *connection) authenticatePlain(ctx context.Context, username, password string) error {
	const chunkSize = 400
	data := base64.StdEncoding.EncodeToString([]byte("\x00" + username + "\x00" + password))
	for len(data) >= chunkSize {
		if err := c.write(ctx, "AUTHENTICATE "+data[:chunkSize]); err != nil {
			return err
		}
		data = data[chunkSize:]
	}
	if data == "" {
		data = "+"
	}
	return c.write(ctx, "AUTHENTICATE "+data)
}

func (c *connection) read() (frame, error) {
	line, err := c.reader.ReadSlice('\n')
	if err != nil {
		return frame{}, err
	}
	return parseFrame(strings.TrimRight(string(line), "\r\n")), nil
}

func parseFrame(line string) frame {
	var f frame
	if strings.HasPrefix(line, "@") {
		f.tags, line, _ = strings.Cut(line[1:], " ")
		line = strings.TrimLeft(line, " ")
	}
	if strings.HasPrefix(line, ":") {
		f.prefix, line, _ = strings.Cut(line[1:], " ")
		line = strings.TrimLeft(line, " ")
	}
	f.command, line, _ = strings.Cut(line, " ")
	f.command = strings.ToUpper(f.command)
	for line = strings.TrimLeft(line, " "); line != ""; line = strings.TrimLeft(line, " ") {
		if tail, ok := strings.CutPrefix(line, ":"); ok {
			f.args = append(f.args, tail)
			break
		}
		var arg string
		arg, line, _ = strings.Cut(line, " ")
		f.args = append(f.args, arg)
	}
	return f
}

func (c *connection) write(ctx context.Context, line string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(line) > 510 || strings.ContainsAny(line, "\r\n\x00") {
		return platforms.PublicConnectionError("Invalid IRC command.")
	}
	deadline := time.Now().Add(8 * time.Second)
	if earlier, ok := ctx.Deadline(); ok && earlier.Before(deadline) {
		deadline = earlier
	}
	_ = c.SetWriteDeadline(deadline)
	if _, err := io.WriteString(c.Conn, line+"\r\n"); err != nil {
		return platforms.PublicConnectionError("IRC write failed.")
	}
	return nil
}

func (c *connection) close() {
	c.stop()
	_ = c.raw.Close()
}

func (c *connection) pong(ctx context.Context, f frame) error {
	if len(f.args) > 0 {
		return c.write(ctx, "PONG :"+f.args[len(f.args)-1])
	}
	return nil
}

func (a *adapter) listen(ctx context.Context, c *connection) {
	stop := context.AfterFunc(ctx, func() { _ = c.raw.Close() })
	defer stop()
	defer c.close()
	for _, channel := range a.channels {
		if channel != "" && c.write(ctx, "JOIN "+channel) != nil {
			return
		}
	}
	a.active.Store(c)
	defer a.active.CompareAndSwap(c, nil)
	a.Connected(nil)
	nick := c.nick
	for {
		f, err := c.read()
		if err != nil {
			return
		}
		switch f.command {
		case "ERROR":
			return
		case "PING":
			if c.pong(ctx, f) != nil {
				return
			}
		case "NICK":
			sender, _, _ := strings.Cut(f.prefix, "!")
			if len(f.args) == 1 && fold(sender) == fold(nick) {
				nick = f.args[0]
			}
		case "PRIVMSG":
			if m, ok := f.message(nick); ok {
				a.Dispatch(m, a, nil)
			}
		}
	}
}

var caseFold = strings.NewReplacer("[", "{", "]", "}", "\\", "|", "^", "~")

func fold(s string) string { return caseFold.Replace(strings.ToLower(s)) }

func (f frame) message(nick string) (platforms.InboundMessage, bool) {
	if len(f.args) != 2 || f.args[0] == "" {
		return platforms.InboundMessage{}, false
	}
	sender, _, _ := strings.Cut(f.prefix, "!")
	if sender == "" || fold(sender) == fold(nick) {
		return platforms.InboundMessage{}, false
	}
	target, text := f.args[0], strings.TrimSpace(f.args[1])
	group := strings.ContainsRune("#&+!", rune(target[0]))
	chat := sender
	mentioned := false
	if group {
		chat = target
		for _, word := range strings.FieldsFunc(fold(text), func(r rune) bool {
			return strings.ContainsRune(" \t\r\n:,.!?()<>@", r)
		}) {
			if word == fold(nick) {
				mentioned = true
				break
			}
		}
		leading := strings.TrimPrefix(text, "@")
		if len(leading) >= len(nick) && fold(leading[:len(nick)]) == fold(nick) &&
			(len(leading) == len(nick) || strings.ContainsRune(":, ", rune(leading[len(nick)]))) {
			text = strings.TrimLeft(leading[len(nick):], ":, ")
		}
	} else if fold(target) != fold(nick) {
		return platforms.InboundMessage{}, false
	}
	id := ""
	for _, tag := range strings.Split(f.tags, ";") {
		if value, ok := strings.CutPrefix(tag, "msgid="); ok {
			id = value
			break
		}
	}
	return platforms.InboundMessage{ChatID: chat, SenderID: sender, MessageID: id, IsGroup: group,
		IsMentioned: mentioned, Text: text}, text != "" && !strings.HasPrefix(text, "\x01")
}

func (a *adapter) send(ctx context.Context, target, text string, _ map[string]string) error {
	if !validAtom(target) || len(target) > 200 {
		return platforms.PublicConnectionError("Invalid IRC message target.")
	}
	c := a.active.Load()
	if c == nil {
		return platforms.PublicConnectionError("IRC is not connected.")
	}
	prefix := "PRIVMSG " + target + " :"
	limit := min(400, 510-len(prefix))
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	for _, line := range strings.Split(text, "\n") {
		line = strings.ReplaceAll(line, "\x00", "")
		for _, chunk := range platforms.SplitPlatformText(a.Platform(), line) {
			for len(chunk) > limit {
				cut := limit
				for !utf8.RuneStart(chunk[cut]) {
					cut--
				}
				if err := c.write(ctx, prefix+chunk[:cut]); err != nil {
					return err
				}
				chunk = chunk[cut:]
			}
			if chunk != "" {
				if err := c.write(ctx, prefix+chunk); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
