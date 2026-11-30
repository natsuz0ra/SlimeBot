package irc

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestSASLJoinPingMentionAndSafeReplies(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	outbound := make(chan string, 10)
	probeDone, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		for probe := range 2 {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			simulateIRC(t, conn, probe == 0, outbound)
			if probe == 0 {
				close(probeDone)
			}
		}
		close(stopped)
	}()

	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(fmt.Sprintf(`{"server":"127.0.0.1","port":%d,"useTls":false,"nick":"SlimeBot","password":"server-pass","saslUsername":"bot","saslPassword":"sasl-pass","channels":"#test"}`,
		listener.Addr().(*net.TCPAddr).Port), deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	platformtest.Probe(t, a)
	platformtest.Await(t, probeDone)
	platformtest.Start(t, a)
	if got := platformtest.Await(t, outbound); got != "PRIVMSG #test :reply: hello" {
		t.Fatalf("unexpected IRC reply: %q", got)
	}
	if err := a.SendTextWithContext(t.Context(), "#test", "first\r\nJOIN #other\rthird\x00", nil); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"PRIVMSG #test :first", "PRIVMSG #test :JOIN #other", "PRIVMSG #test :third"} {
		if got := platformtest.Await(t, outbound); got != expected {
			t.Fatalf("unexpected IRC frame: %q, want %q", got, expected)
		}
	}
	if err := a.SendTextWithContext(t.Context(), "#test\r\nJOIN #other", "x", nil); err == nil {
		t.Fatal("invalid IRC target accepted")
	}
	platformtest.Stop(t, a)
	platformtest.Await(t, stopped)
	if len(outbound) != 0 {
		t.Fatal("unexpected IRC output")
	}
}

func simulateIRC(t *testing.T, conn net.Conn, probe bool, outbound chan<- string) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(platformtest.Timeout))
	reader := bufio.NewReader(conn)
	expect := func(want string) bool {
		line, err := reader.ReadString('\n')
		if err != nil || strings.TrimRight(line, "\r\n") != want {
			t.Errorf("IRC registration command = %q (%v), want %q", line, err, want)
			return false
		}
		return true
	}
	send := func(line string) {
		if _, err := fmt.Fprint(conn, line+"\r\n"); err != nil {
			t.Error(err)
		}
	}
	if !expect("PASS :server-pass") || !expect("CAP REQ :sasl") || !expect("NICK SlimeBot") || !expect("USER SlimeBot 0 * :SlimeBot") {
		return
	}
	send(":irc CAP SlimeBot ACK :sasl")
	if !expect("AUTHENTICATE PLAIN") {
		return
	}
	send("AUTHENTICATE +")
	sasl := base64.StdEncoding.EncodeToString([]byte("\x00bot\x00sasl-pass"))
	if !expect("AUTHENTICATE " + sasl) {
		return
	}
	send(":irc 903 SlimeBot :SASL successful")
	if !expect("CAP END") {
		return
	}
	send(":irc 001 SlimeBot :Welcome")
	if probe {
		expect("QUIT :Connection test complete")
		return
	}
	if !expect("JOIN #test") {
		return
	}
	send("PING :123")
	if !expect("PONG :123") {
		return
	}
	send(":SLIMEBOT!user@host PRIVMSG #test :SlimeBot: own")
	send(":peer!user@host PRIVMSG #test :unmentioned SlimeBot2")
	send("@msgid=1 :peer!user@host PRIVMSG #test :slimebot: hello")
	send("@msgid=1 :peer!user@host PRIVMSG #test :slimebot: hello")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				t.Error("IRC adapter did not promptly close the connection")
			}
			return
		}
		outbound <- strings.TrimRight(line, "\r\n")
	}
}
