package email

import (
	"context"
	"crypto/tls"
	"net"
	"net/smtp"
	"time"

	"slimebot/internal/platforms"
)

func (a *adapter) openSMTP(ctx context.Context) (*smtp.Client, func(), error) {
	raw, closeConn, err := dialMail(ctx, a.cfg.SMTPHost, a.cfg.SMTPPort)
	if err != nil {
		return nil, nil, err
	}
	_ = raw.SetDeadline(time.Now().Add(dialTimeout))
	var conn net.Conn = raw
	cfg := a.tlsFor(a.cfg.SMTPHost)
	if a.cfg.SMTPPort == 465 {
		secure := tls.Client(raw, cfg)
		if secure.HandshakeContext(ctx) != nil {
			closeConn()
			return nil, nil, platforms.PublicConnectionError("SMTP TLS handshake failed.")
		}
		conn = secure
	}
	c, err := smtp.NewClient(conn, a.cfg.SMTPHost)
	if err != nil {
		closeConn()
		return nil, nil, platforms.PublicConnectionError("SMTP server rejected the connection.")
	}
	if a.cfg.SMTPPort != 465 && c.StartTLS(cfg) != nil {
		closeConn()
		return nil, nil, platforms.PublicConnectionError("SMTP STARTTLS handshake failed.")
	}
	return c, closeConn, nil
}

func (a *adapter) deliver(ctx context.Context, to string, message []byte) error {
	c, closeConn, err := a.openSMTP(ctx)
	if err != nil {
		return err
	}
	defer closeConn()
	const sendError = platforms.PublicConnectionError("SMTP server rejected the email.")
	if c.Auth(smtp.PlainAuth("", a.cfg.Address, a.cfg.Password, a.cfg.SMTPHost)) != nil {
		return platforms.PublicConnectionError("SMTP authentication failed.")
	}
	if c.Mail(a.cfg.Address) != nil || c.Rcpt(to) != nil {
		return sendError
	}
	writer, err := c.Data()
	if err != nil {
		return sendError
	}
	if _, err := writer.Write(message); err != nil {
		return sendError
	}
	if err := writer.Close(); err != nil {
		return sendError
	}
	_ = c.Quit()
	return nil
}
