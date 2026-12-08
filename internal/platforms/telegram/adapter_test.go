package telegram

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSendTextRetriesRejectedHTML(t *testing.T) {
	type outbound struct {
		Text      string
		ParseMode string `json:"parse_mode"`
		Thread    int    `json:"message_thread_id"`
	}
	var calls []outbound
	a := &Adapter{token: "test-token", http: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		var body outbound
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		calls = append(calls, body)
		status, response := http.StatusOK, `{"ok":true}`
		if len(calls) == 1 {
			status, response = http.StatusBadRequest, `{"ok":false,"description":"can't parse entities"}`
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response)), Header: make(http.Header)}, nil
	})}}
	if err := a.SendTextWithContext(t.Context(), "chat", "**bold** [docs](https://example.com)", map[string]string{"message_thread_id": "9"}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != (outbound{`<b>bold</b> <a href="https://example.com">docs</a>`, "HTML", 9}) ||
		calls[1] != (outbound{"bold docs (https://example.com)", "", 9}) {
		t.Fatalf("unexpected Telegram payloads: %+v", calls)
	}
}
