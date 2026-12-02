package email

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type imapClient struct {
	conn   net.Conn
	reader *bufio.Reader
	close  func()
	seq    int
}

func (a *adapter) openIMAP(ctx context.Context) (*imapClient, error) {
	raw, closeConn, err := dialMail(ctx, a.cfg.IMAPHost, a.cfg.IMAPPort)
	if err != nil {
		return nil, err
	}
	conn := raw
	_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	if a.cfg.IMAPPort == 993 {
		secure := tls.Client(raw, a.tlsFor(a.cfg.IMAPHost))
		if secure.HandshakeContext(ctx) != nil {
			closeConn()
			return nil, platforms.PublicConnectionError("IMAP TLS handshake failed.")
		}
		conn = secure
	}
	c := &imapClient{conn: conn, close: closeConn, reader: bufio.NewReaderSize(conn, 64<<10)}
	if err := a.loginIMAP(ctx, c); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (a *adapter) loginIMAP(ctx context.Context, c *imapClient) error {
	line, err := c.line()
	if err != nil {
		return err
	}
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != "*" {
		return platforms.PublicConnectionError("IMAP returned an invalid greeting.")
	}
	switch strings.ToUpper(f[1]) {
	case "PREAUTH":
		return nil
	case "OK":
	default:
		return platforms.PublicConnectionError("IMAP server rejected the connection.")
	}
	if a.cfg.IMAPPort != 993 {
		lines, _, err := c.command("CAPABILITY")
		if err != nil {
			return err
		}
		if hasStartTLS(lines) {
			if _, _, err := c.command("STARTTLS"); err != nil {
				return err
			}
			secure := tls.Client(c.conn, a.tlsFor(a.cfg.IMAPHost))
			if secure.HandshakeContext(ctx) != nil {
				return platforms.PublicConnectionError("IMAP STARTTLS handshake failed.")
			}
			c.conn = secure
			c.reader.Reset(secure)
		}
	}
	_, _, err = c.command("LOGIN " + quoteIMAP(a.cfg.Address) + " " + quoteIMAP(a.cfg.Password))
	return err
}

func hasStartTLS(lines []string) bool {
	for _, line := range lines {
		f := strings.Fields(strings.ToUpper(line))
		if len(f) >= 2 && f[0] == "*" && f[1] == "CAPABILITY" {
			for _, capability := range f[2:] {
				if capability == "STARTTLS" {
					return true
				}
			}
		}
	}
	return false
}

func quoteIMAP(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func (c *imapClient) line() (string, error) {
	line, err := c.reader.ReadSlice('\n')
	if err != nil {
		return "", platforms.PublicConnectionError("Unable to read the IMAP response.")
	}
	return strings.TrimRight(string(line), "\r\n"), nil
}

func (c *imapClient) command(command string) ([]string, []byte, error) {
	c.seq++
	tag := fmt.Sprintf("A%04d", c.seq)
	_ = c.conn.SetDeadline(time.Now().Add(dialTimeout))
	if _, err := io.WriteString(c.conn, tag+" "+command+"\r\n"); err != nil {
		return nil, nil, platforms.PublicConnectionError("Unable to write the IMAP command.")
	}
	var lines []string
	var body []byte
	size := 0
	for {
		line, err := c.line()
		if err != nil {
			return nil, nil, err
		}
		if reply, ok := strings.CutPrefix(line, tag+" "); ok {
			status, _, _ := strings.Cut(reply, " ")
			if !strings.EqualFold(status, "OK") {
				return nil, nil, platforms.PublicConnectionError("The IMAP server rejected a command.")
			}
			return lines, body, nil
		}
		if strings.HasPrefix(strings.ToUpper(line), "* BYE") {
			return nil, nil, platforms.PublicConnectionError("The IMAP server closed the connection.")
		}
		size += len(line) + 1
		if size > platforms.MaxPlatformPayload {
			return nil, nil, platforms.PublicConnectionError("The IMAP response is too large.")
		}
		lines = append(lines, line)
		if !strings.HasSuffix(line, "}") {
			continue
		}
		start := strings.LastIndexByte(line, '{')
		if start < 0 {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSuffix(line[start+1:len(line)-1], "+"), 10, 32)
		if err != nil {
			return nil, nil, platforms.PublicConnectionError("The IMAP server returned an invalid message size.")
		}
		if int64(n) > platforms.MaxPlatformPayload {
			// Drain the literal within the command deadline so one large mail
			// does not stop the rest of the inbox from being processed.
			if _, err := io.CopyN(io.Discard, c.reader, int64(n)); err != nil {
				return nil, nil, platforms.PublicConnectionError("Unable to read the IMAP message.")
			}
			continue
		}
		literal := make([]byte, int(n))
		if _, err := io.ReadFull(c.reader, literal); err != nil {
			return nil, nil, platforms.PublicConnectionError("Unable to read the IMAP message.")
		}
		if strings.Contains(strings.ToUpper(line), "BODY[]") {
			body = literal
		}
	}
}
