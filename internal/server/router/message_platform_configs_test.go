package router

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"slimebot/internal/server/controller"
	"slimebot/internal/server/ws"

	"github.com/go-chi/chi/v5"
)

func TestPlatformRoutesAuthAndRateLimits(t *testing.T) {
	const cliToken = "platform-route-test"
	router := New(&controller.HTTPController{}, &ws.Controller{}, nil, RouterConfig{Headless: true, CLIToken: cliToken})
	call := func(method, path, token string) int {
		t.Helper()
		rec := httptest.NewRecorder()
		req := localRequest(method, path, nil)
		if token != "" {
			req.Header.Set("X-CLI-Token", token)
		}
		router.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/message-platform-configs/catalog"},
		{http.MethodPost, "/api/message-platform-configs/test"},
		{http.MethodPost, "/api/message-platform-configs/weixin/qr-start"},
		{http.MethodGet, "/api/message-platform-configs/weixin/qr-poll"},
	} {
		if code := call(route.method, route.path, ""); code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s = %d", route.path, code)
		}
	}
	if code := call(http.MethodGet, "/api/message-platform-configs/catalog", cliToken); code != http.StatusOK {
		t.Fatalf("authenticated catalog = %d", code)
	}
	if code := call(http.MethodGet, "/api/message-platform-configs/weixin/qr-poll", cliToken); code != http.StatusBadRequest {
		t.Fatalf("authenticated QR poll without a QR code = %d", code)
	}
	for i := range 120 {
		method := http.MethodPost
		if i%2 == 0 {
			method = http.MethodGet
		}
		if code := call(method, "/api/webhooks/platforms/webhook", ""); code != http.StatusNotFound {
			t.Fatalf("public webhook %d = %d", i, code)
		}
	}
	if code := call(http.MethodPost, "/api/webhooks/platforms/webhook", ""); code != http.StatusTooManyRequests {
		t.Fatalf("public webhook after limit = %d", code)
	}
}

func TestWebhookBodyLimit(t *testing.T) {
	const limit = 4 << 20
	router := chi.NewRouter()
	calls := 0
	router.Post("/{platform}", platformWebhookHandler(func(platform string, w http.ResponseWriter, r *http.Request) {
		calls++
		if platform != "webhook" {
			t.Fatalf("platform = %q", platform)
		}
		count, err := io.Copy(io.Discard, r.Body)
		var limitErr *http.MaxBytesError
		if errors.As(err, &limitErr) {
			if count != limit || limitErr.Limit != limit {
				t.Fatalf("read = %d, limit = %d", count, limitErr.Limit)
			}
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	for _, test := range []struct {
		size    int
		chunked bool
		status  int
		calls   int
	}{
		{limit, false, 202, 1}, {limit + 1, false, 413, 1}, {limit + 1, true, 413, 2},
	} {
		req := localRequest(http.MethodPost, "/webhook", strings.NewReader(strings.Repeat(" ", test.size)))
		if test.chunked {
			req.ContentLength = -1
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != test.status || calls != test.calls {
			t.Fatalf("size %d, chunked %v: code = %d, adapter calls = %d", test.size, test.chunked, rec.Code, calls)
		}
	}
}
