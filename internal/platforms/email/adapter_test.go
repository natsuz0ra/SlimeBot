package email

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

const sampleMail = "From: Peer <peer@example.test>\r\n" +
	"Subject: =?UTF-8?B?5rWL6K+V?=\r\n" +
	"Message-ID: <current@example.test>\r\n" +
	"In-Reply-To: <previous@example.test>\r\n" +
	"References: <root@example.test> <previous@example.test>\r\n" +
	"Content-Type: multipart/mixed; boundary=outer\r\n\r\n" +
	"--outer\r\nContent-Type: multipart/alternative; boundary=inner\r\n\r\n" +
	"--inner\r\nContent-Type: text/html\r\n\r\n<p>ignored</p>\r\n" +
	"--inner\r\nContent-Type: text/plain; charset=UTF-8\r\n" +
	"Content-Transfer-Encoding: quoted-printable\r\n\r\nhello=20mail\r\n--inner--\r\n" +
	"--outer\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\nYW5vdGhlciBsaW5l\r\n" +
	"--outer\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=notes.txt\r\n\r\nignored attachment\r\n--outer--\r\n"

func TestIMAPStartTLSAndSMTPThreadedReply(t *testing.T) {
	certSource := httptest.NewTLSServer(nil)
	serverTLS := &tls.Config{Certificates: certSource.TLS.Certificates, MinVersion: tls.VersionTLS12}
	roots := x509.NewCertPool()
	roots.AddCert(certSource.Certificate())
	certSource.Close()

	imap := listenMail(t)
	smtp := listenMail(t)
	marked := make(chan string, 4)
	sent := make(chan string, 4)
	go func() {
		for i := range 2 {
			conn, err := imap.Accept()
			if err != nil {
				return
			}
			serveIMAP(t, conn, serverTLS, i == 0, marked)
		}
	}()
	go func() {
		for i := range 2 {
			conn, err := smtp.Accept()
			if err != nil {
				return
			}
			serveSMTP(t, conn, serverTLS, i == 0, sent)
		}
	}()
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"address":"self@example.test","password":"p\\\"ass","imapHost":"127.0.0.1","imapPort":%d,"smtpHost":"127.0.0.1","smtpPort":%d}`,
		imap.Addr().(*net.TCPAddr).Port, smtp.Addr().(*net.TCPAddr).Port), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.tlsConfig.RootCAs = roots
	platformtest.Probe(t, a)
	platformtest.Start(t, a)
	out := platformtest.Await(t, sent)
	msg, err := mail.ReadMessage(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("To") != "peer@example.test" || msg.Header.Get("In-Reply-To") != "<current@example.test>" ||
		msg.Header.Get("References") != "<root@example.test> <previous@example.test> <current@example.test>" {
		t.Fatalf("wrong email thread: %v", msg.Header)
	}
	normalized, ok := parseMessage([]byte(strings.Replace(out, "Auto-Submitted: auto-replied", "Auto-Submitted: no", 1)), "peer@example.test")
	if !ok || normalized.Text != "reply: hello mail\n\nanother line" || normalized.Metadata["subject"] != "Re: 测试" {
		t.Fatalf("wrong email body or subject: %+v", normalized)
	}
	for _, uid := range []string{"2", "3"} {
		if got := platformtest.Await(t, marked); got != uid {
			t.Fatalf("UID marked seen = %q, want %q", got, uid)
		}
	}
	platformtest.Stop(t, a)
	if len(sent) != 0 {
		t.Fatal("own email dispatched")
	}
}

func listenMail(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func serveIMAP(t *testing.T, conn net.Conn, cfg *tls.Config, probe bool, marked chan<- string) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(platformtest.Timeout))
	reader := bufio.NewReader(conn)
	fmt.Fprint(conn, "* OK IMAP4rev1 mock\r\n")
	secure := false
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		tag, command, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		switch {
		case command == "CAPABILITY":
			fmt.Fprint(conn, "* CAPABILITY IMAP4rev1 STARTTLS\r\n")
		case command == "STARTTLS":
			fmt.Fprintf(conn, "%s OK ready\r\n", tag)
			upgrade := tls.Server(conn, cfg)
			if err := upgrade.Handshake(); err != nil {
				t.Error(err)
				return
			}
			conn, secure = upgrade, true
			reader.Reset(upgrade)
			continue
		case strings.HasPrefix(command, "LOGIN "):
			if !secure || command != "LOGIN \"self@example.test\" \"p\\\\\\\"ass\"" {
				t.Errorf("unexpected IMAP login: %q, TLS=%v", command, secure)
			}
		case command == "SELECT INBOX":
			fmt.Fprint(conn, "* 2 EXISTS\r\n")
		case command == "UID SEARCH UNSEEN":
			fmt.Fprint(conn, "* SEARCH 2 3\r\n")
		case strings.HasPrefix(command, "UID FETCH "):
			data := sampleMail
			if command == "UID FETCH 3 (BODY.PEEK[])" {
				data = strings.Replace(data, "peer@example.test", "self@example.test", 1)
			} else if command != "UID FETCH 2 (BODY.PEEK[])" {
				t.Errorf("unexpected IMAP FETCH: %s", command)
			}
			fmt.Fprintf(conn, "* 1 FETCH (BODY[] {%d}\r\n%s)\r\n", len(data), data)
		case strings.HasPrefix(command, "UID STORE "):
			fields := strings.Fields(command)
			if len(fields) != 5 || fields[3] != "+FLAGS.SILENT" || fields[4] != "(\\Seen)" {
				t.Errorf("unexpected IMAP STORE: %s", command)
			} else {
				marked <- fields[2]
			}
		default:
			t.Errorf("unexpected IMAP command: %s", command)
			return
		}
		fmt.Fprintf(conn, "%s OK mock\r\n", tag)
		if probe && strings.HasPrefix(command, "LOGIN ") {
			return
		}
	}
}

func serveSMTP(t *testing.T, conn net.Conn, cfg *tls.Config, probe bool, sent chan<- string) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(platformtest.Timeout))
	reader := textproto.NewReader(bufio.NewReader(conn))
	fmt.Fprint(conn, "220 localhost SMTP mock\r\n")
	secure := false
	for {
		line, err := reader.ReadLine()
		if err != nil {
			return
		}
		switch {
		case strings.HasPrefix(line, "EHLO "):
			if secure {
				fmt.Fprint(conn, "250-localhost\r\n250 AUTH PLAIN\r\n")
			} else {
				fmt.Fprint(conn, "250-localhost\r\n250 STARTTLS\r\n")
			}
		case line == "STARTTLS":
			fmt.Fprint(conn, "220 ready\r\n")
			upgrade := tls.Server(conn, cfg)
			if err := upgrade.Handshake(); err != nil {
				t.Error(err)
				return
			}
			conn, secure = upgrade, true
			reader = textproto.NewReader(bufio.NewReader(upgrade))
		case strings.HasPrefix(line, "AUTH PLAIN "):
			got, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, "AUTH PLAIN "))
			if err != nil || !secure || probe || string(got) != "\x00self@example.test\x00p\\\"ass" {
				t.Errorf("unexpected SMTP AUTH: %q (%v)", got, err)
			}
			fmt.Fprint(conn, "235 authenticated\r\n")
		case line == "MAIL FROM:<self@example.test>", line == "RCPT TO:<peer@example.test>":
			fmt.Fprint(conn, "250 OK\r\n")
		case line == "DATA":
			fmt.Fprint(conn, "354 send data\r\n")
			data, err := io.ReadAll(reader.DotReader())
			if err != nil {
				t.Error(err)
				return
			}
			fmt.Fprint(conn, "250 queued\r\n")
			sent <- string(data)
		case line == "QUIT":
			fmt.Fprint(conn, "221 bye\r\n")
			return
		default:
			t.Errorf("unexpected SMTP command: %s", line)
			fmt.Fprint(conn, "500 unexpected\r\n")
			return
		}
	}
}
