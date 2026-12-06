package app

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDesktopBrowserBridge(t *testing.T) {
	token := strings.Repeat("b", 64)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/automation" ||
			r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Content-Type") != "application/json" {
			t.Error("invalid bridge request")
		}
		var input struct{ SessionID, Command string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.SessionID != "session-a" {
			t.Errorf("invalid request payload: %+v, %v", input, err)
		}
		switch input.Command {
		case "snapshot":
			_, _ = io.WriteString(w, `{"output":{"title":"fixture"},"imageUrl":"data:image/jpeg;base64,YQ=="}`)
		case "click":
			_, _ = io.WriteString(w, `{"error":"Stale browser ref."}`)
		case "wait_for":
			<-r.Context().Done()
		}
	}))
	defer host.Close()
	bridge, err := newBrowserBridge(browserStartup{Port: host.Listener.Addr().(*net.TCPAddr).Port, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ command, output, message, image string }{
		{"snapshot", `{"title":"fixture"}`, "", "data:image/jpeg;base64,YQ=="},
		{"click", "", "Stale browser ref.", ""},
		{"wait_for", "", "The desktop browser timed out.", ""},
		{"unknown", "", "The desktop browser returned an invalid response.", ""},
	} {
		if tc.command == "wait_for" {
			bridge.client.Timeout = 50 * time.Millisecond
		} else {
			bridge.client.Timeout = 2 * time.Second
		}
		got, err := bridge.BrowserAction(t.Context(), "session-a", tc.command, nil)
		if err != nil || got.Output != tc.output || got.Error != tc.message || got.ImageURL != tc.image {
			t.Fatalf("%s: %+v, %v", tc.command, got, err)
		}
	}
	host.Close()
	got, err := bridge.BrowserAction(t.Context(), "session-a", "status", nil)
	if err != nil || got.Error != "The desktop browser host disconnected." {
		t.Fatalf("disconnected: %+v, %v", got, err)
	}
}
