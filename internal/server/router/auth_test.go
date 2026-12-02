package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"slimebot/internal/server/controller"
	"slimebot/internal/server/ws"
)

func localRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.RemoteAddr = "127.0.0.1:54321"
	return req
}

func TestLocalRouterRejectsLegacyAndRemoteCredentials(t *testing.T) {
	handler := New(&controller.HTTPController{}, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: "local"})
	for _, test := range []struct {
		method, path, addr, header, value string
		status                            int
	}{
		{http.MethodGet, "/api/message-platform-configs/catalog?token=local", "", "", "", http.StatusUnauthorized},
		{http.MethodGet, "/api/message-platform-configs/catalog", "", "Authorization", "Bearer local", http.StatusUnauthorized},
		{http.MethodGet, "/api/message-platform-configs/catalog", "192.0.2.1:1234", "X-CLI-Token", "local", http.StatusUnauthorized},
		{http.MethodGet, "/api/message-platform-configs/catalog", "", "X-CLI-Token", "local", http.StatusOK},
		{http.MethodPost, "/api/login", "", "X-CLI-Token", "local", http.StatusNotFound},
		{http.MethodPut, "/api/account", "", "X-CLI-Token", "local", http.StatusNotFound},
		{http.MethodGet, "/", "", "", "", http.StatusNotFound},
	} {
		req := localRequest(test.method, test.path, nil)
		if test.addr != "" {
			req.RemoteAddr = test.addr
		}
		if test.header != "" {
			req.Header.Set(test.header, test.value)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != test.status {
			t.Errorf("%s %s with %s = %d, want %d", test.method, test.path, test.header, rec.Code, test.status)
		}
	}
}
