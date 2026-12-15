// Package platformtest provides local protocol fixtures for adapter tests.
package platformtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"slimebot/internal/domain"
	"slimebot/internal/platforms"
	"slimebot/internal/services/chat"
)

const Timeout = 5 * time.Second

// Client maps only the listed production hosts to the local mock.
func Client(t *testing.T, server *httptest.Server, hosts ...string) *http.Client {
	t.Helper()
	local, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	base := server.Client()
	return &http.Client{
		Timeout:       Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != local.Host && !slices.Contains(hosts, req.URL.Host) {
				t.Errorf("unexpected HTTP host %q", req.URL.Host)
				return nil, fmt.Errorf("unexpected HTTP host")
			}
			req = req.Clone(req.Context())
			req.Host = req.URL.Host
			req.URL.Scheme, req.URL.Host = local.Scheme, local.Host
			return base.Transport.RoundTrip(req)
		}),
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func Start(t *testing.T, a platforms.RuntimeAdapter) {
	t.Helper()
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Stop(t, a) })
}

func Stop(t *testing.T, a platforms.RuntimeAdapter) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	if err := a.Stop(ctx); err != nil {
		t.Error(err)
	}
}

func Await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(Timeout)
	defer timer.Stop()
	select {
	case value := <-ch:
		return value
	case <-timer.C:
		t.Fatal("timed out waiting for mock event")
		var zero T
		return zero
	}
}

func Webhook(handler platforms.WebhookAdapter, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	handler.HandleWebhook(rec, req)
	return rec
}

func JSON(t *testing.T, r *http.Request, value any) bool {
	t.Helper()
	if err := json.NewDecoder(r.Body).Decode(value); err != nil {
		t.Errorf("decode %s %s: %v", r.Method, r.URL.Path, err)
		return false
	}
	return true
}

func Upgrade(t *testing.T, w http.ResponseWriter, r *http.Request) *websocket.Conn {
	t.Helper()
	upgrader := websocket.Upgrader{}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		t.Errorf("upgrade: %v", err)
		return nil
	}
	_ = conn.SetReadDeadline(time.Now().Add(Timeout))
	_ = conn.SetWriteDeadline(time.Now().Add(Timeout))
	conn.SetReadLimit(platforms.MaxPlatformPayload)
	return conn
}

func ExpectClosed(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	_, _, err := conn.ReadMessage()
	// Closing with unread data can reset TCP instead of yielding a WebSocket EOF.
	if errors.Is(err, syscall.ECONNRESET) {
		return
	}
	if closeErr, ok := err.(*websocket.CloseError); !ok || (closeErr.Code != websocket.CloseAbnormalClosure && closeErr.Code != websocket.CloseNormalClosure) {
		t.Errorf("expected adapter to close socket, got %v", err)
	}
}

func ReadSocketJSON(t *testing.T, conn *websocket.Conn, target any) bool {
	t.Helper()
	if err := conn.ReadJSON(target); err != nil {
		t.Errorf("read WebSocket JSON: %v", err)
		return false
	}
	return true
}

func WriteSocketJSON(t *testing.T, conn *websocket.Conn, jsonText string) bool {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(jsonText)); err != nil {
		t.Errorf("write WebSocket JSON: %v", err)
		return false
	}
	return true
}

func Probe(t *testing.T, a platforms.ConnectionTester) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), Timeout)
	defer cancel()
	if err := a.TestConnection(ctx); err != nil {
		t.Fatalf("connection probe: %v", err)
	}
}

func WaitApproval(t *testing.T, broker platforms.ApprovalBroker, name, id string, approved bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), Timeout)
	defer cancel()
	got, err := broker.WaitForPlatform(ctx, name, id)
	if err != nil || got.ToolCallID != id || got.Approved != approved {
		t.Fatalf("approval response = %+v, error = %v", got, err)
	}
}

type EchoChat struct{}

func (EchoChat) EnsureMessagePlatformSession(_ context.Context, name string) (*domain.Session, error) {
	return &domain.Session{ID: name}, nil
}

func (EchoChat) ResolvePlatformModel(context.Context) (string, error) { return "mock", nil }

func (EchoChat) ResolvePlatformRuntimeSettings(context.Context) (string, string, error) {
	return "", "", nil
}

func (EchoChat) RunTurn(_ context.Context, req chat.ChatTurnRequest, _ chat.AgentCallbacks) (*chat.ChatStreamResult, error) {
	return &chat.ChatStreamResult{Answer: "reply: " + req.Content}, nil
}
