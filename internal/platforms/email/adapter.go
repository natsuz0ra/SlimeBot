package email

import (
	"context"
	"crypto/tls"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

const dialTimeout = 15 * time.Second

type config struct {
	Address, Password, IMAPHost, SMTPHost string
	IMAPPort, SMTPPort, PollIntervalSec   int
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg          config
	tlsConfig    *tls.Config
	pollInterval time.Duration
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{
		cfg:       config{IMAPPort: 993, SMTPPort: 587, PollIntervalSec: 30},
		tlsConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
	rt, err := platforms.NewAdapterRuntime("email", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	x, err := mail.ParseAddress(a.cfg.Address)
	if err != nil || x.Address != a.cfg.Address || strings.ContainsAny(a.cfg.Address+a.cfg.Password, "\r\n\x00") ||
		a.cfg.IMAPHost == "" || a.cfg.SMTPHost == "" || !validPort(a.cfg.IMAPPort) || !validPort(a.cfg.SMTPPort) ||
		a.cfg.PollIntervalSec < 1 || int64(a.cfg.PollIntervalSec) > (1<<63-1)/int64(time.Second) {
		return nil, platforms.PublicConnectionError("Invalid email platform configuration.")
	}
	a.pollInterval = time.Duration(a.cfg.PollIntervalSec) * time.Second
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	return a, nil
}

func validPort(port int) bool { return port > 0 && port <= 65535 }

func (a *adapter) tlsFor(host string) *tls.Config {
	cfg := a.tlsConfig.Clone()
	cfg.ServerName = host
	return cfg
}

func dialMail(ctx context.Context, host string, port int) (net.Conn, func(), error) {
	dialer := &net.Dialer{Timeout: dialTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, nil, platforms.PublicConnectionError("Unable to reach the mail server.")
	}
	cancelClose := context.AfterFunc(ctx, func() { _ = raw.Close() })
	return raw, func() {
		cancelClose()
		_ = raw.Close()
	}, nil
}

func (a *adapter) TestConnection(ctx context.Context) error {
	imap, err := a.openIMAP(ctx)
	if err != nil {
		return err
	}
	imap.close()
	client, closeSMTP, err := a.openSMTP(ctx)
	if err != nil {
		return err
	}
	defer closeSMTP()
	_ = client.Quit()
	return nil
}

func (a *adapter) Start(ctx context.Context) error {
	return a.StartWorker(ctx, a.run)
}

func (a *adapter) run(ctx context.Context) {
	var backoff platforms.PlatformBackoff
	connected := false
	for ctx.Err() == nil {
		err := a.poll(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			if !connected {
				a.Connected(nil)
				connected = true
			}
			backoff.Reset()
			if !platforms.SleepPlatform(ctx, a.pollInterval) {
				return
			}
		} else {
			connected = false
			a.Connected(err)
			if !backoff.Wait(ctx) {
				return
			}
		}
	}
}

func (a *adapter) poll(ctx context.Context) error {
	c, err := a.openIMAP(ctx)
	if err != nil {
		return err
	}
	defer c.close()
	if _, _, err := c.command("SELECT INBOX"); err != nil {
		return err
	}
	replies, _, err := c.command("UID SEARCH UNSEEN")
	if err != nil {
		return err
	}
	for _, line := range replies {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "*" || !strings.EqualFold(f[1], "SEARCH") {
			continue
		}
		for _, uid := range f[2:] {
			n, err := strconv.ParseUint(uid, 10, 32)
			if err != nil || n == 0 {
				continue
			}
			uid = strconv.FormatUint(n, 10)
			_, body, err := c.command("UID FETCH " + uid + " (BODY.PEEK[])")
			if err != nil {
				return err
			}
			if len(body) == 0 {
				continue
			}
			m, ok := parseMessage(body, a.cfg.Address)
			if ok {
				if m.MessageID == "" {
					m.MessageID = "imap:" + uid
				}
				if !a.TryDispatch(m, a) {
					return nil
				}
			}
			if _, _, err := c.command("UID STORE " + uid + " +FLAGS.SILENT (\\Seen)"); err != nil {
				return err
			}
		}
	}
	return nil
}
