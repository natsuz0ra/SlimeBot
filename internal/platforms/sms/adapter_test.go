package sms

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"slimebot/internal/platforms"
	"slimebot/internal/platforms/platformtest"
)

func TestTwilioSignatureTwiMLAndREST(t *testing.T) {
	sends := make(chan url.Values, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sid, token, ok := r.BasicAuth()
		if !ok || sid != "AClocal" || token != "token" {
			t.Error("wrong Twilio Basic Auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /2010-04-01/Accounts/AClocal.json":
		case "POST /2010-04-01/Accounts/AClocal/Messages.json":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			sends <- r.PostForm
		default:
			t.Errorf("unexpected Twilio request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	deps := platforms.AdapterDeps{Dispatcher: platforms.NewDispatcher(platformtest.EchoChat{}, platforms.NewApprovalBroker())}
	rt, err := NewRuntimeAdapter(`{"accountSid":"AClocal","authToken":"token","fromNumber":"+15550101","webhookUrl":"https://example.test/sms?source=twilio"}`, deps)
	if err != nil {
		t.Fatal(err)
	}
	a := rt.(*adapter)
	a.client = platformtest.Client(t, server, "api.twilio.com")
	platformtest.Probe(t, a)
	platformtest.Start(t, a)

	webhook := func(from, id, message string, tamper bool) *httptest.ResponseRecorder {
		t.Helper()
		mac := hmac.New(sha1.New, []byte("token"))
		_, _ = io.WriteString(mac, "https://example.test/sms?source=twilio"+"Body"+message+"From"+from+"MessageSid"+id)
		sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		if tamper {
			message += " edited"
		}
		body := url.Values{"From": {from}, "Body": {message}, "MessageSid": {id}}.Encode()
		return platformtest.Webhook(a, http.MethodPost, "/internal", body, map[string]string{"X-Twilio-Signature": sig,
			"Content-Type": "application/x-www-form-urlencoded"})
	}
	if rec := webhook("+15550102", "SM1", "hello", true); rec.Code != http.StatusForbidden {
		t.Fatalf("tampered Twilio event: %d", rec.Code)
	}
	if rec := webhook("+15550101", "own", "echo", false); rec.Code != http.StatusOK {
		t.Fatalf("own SMS: %d", rec.Code)
	}
	for range 2 {
		rec := webhook("+15550102", "SM1", "hello", false)
		if rec.Code != http.StatusOK || rec.Body.String() != "<Response></Response>" {
			t.Fatalf("unexpected TwiML: %d %s", rec.Code, rec.Body)
		}
	}
	got := platformtest.Await(t, sends)
	if got.Get("From") != "+15550101" || got.Get("To") != "+15550102" || got.Get("Body") != "reply: hello" {
		t.Fatalf("unexpected Twilio reply: %v", got)
	}
	platformtest.Stop(t, a)
	if len(sends) != 0 {
		t.Fatal("duplicate or own SMS dispatched")
	}
	a.cfg.WebhookURL = ""
	req := httptest.NewRequest(http.MethodPost, "https://example.test/sms?x=1", strings.NewReader(""))
	if got := a.requestURL(req); got != "https://example.test/sms?x=1" {
		t.Fatalf("derived signature URL: %q", got)
	}
}
