package router

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"slimebot/internal/repositories"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/ws"
	sessionsvc "slimebot/internal/services/session"
	"slimebot/internal/tools"
)

func TestSessionHTMLRenderRoute(t *testing.T) {
	storage := t.TempDir()
	store := tools.NewHTMLRenderStore(storage)
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "html_render_routes"))
	defer repo.Close()
	sessions := sessionsvc.NewSessionService(repo)
	session, err := sessions.Create(t.Context(), "A visual", filepath.Clean(storage))
	if err != nil {
		t.Fatal(err)
	}
	const source = "<h1>Chart</h1><script>document.body.dataset.ready = 'true'</script>"
	tool, _ := tools.Get("html_render")
	ctx := tools.WithTurnToolRuntime(t.Context(), tools.TurnToolRuntime{SessionID: session.ID, HTMLRenders: store})
	result, err := tool.Execute(ctx, "render", map[string]any{"title": "Chart", "html": source})
	if err != nil || result.Error != "" {
		t.Fatalf("render = %#v, %v", result, err)
	}
	renderID := result.Metadata.(map[string]any)["htmlRender"].(map[string]any)["id"].(string)

	h := controller.NewHTTPController(sessions, nil, nil, nil, nil, nil, nil, nil, nil)
	h.SetHTMLRenderStore(store)
	const token = "html-render-route-test"
	router := New(h, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: token})
	request := func(method, path, credential string) *httptest.ResponseRecorder {
		t.Helper()
		req := localRequest(method, path, nil)
		req.Header.Set("X-CLI-Token", credential)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	sessionPath := "/api/sessions/" + session.ID
	path := sessionPath + "/html-renders/" + renderID
	for _, tt := range []struct {
		path, credential string
		status           int
	}{
		{path, "", http.StatusUnauthorized},
		{path, token, http.StatusOK},
		{sessionPath + "/html-renders/" + uuid.NewString(), token, http.StatusNotFound},
		{sessionPath + "/html-renders/%2e%2e%5c" + renderID, token, http.StatusNotFound},
		{"/api/sessions/%2e%2e%2f" + session.ID + "/html-renders/" + renderID, token, http.StatusNotFound},
	} {
		rec := request(http.MethodGet, tt.path, tt.credential)
		if rec.Code != tt.status {
			t.Fatalf("GET %s = %d, want %d: %s", tt.path, rec.Code, tt.status, rec.Body.String())
		}
		if tt.status == http.StatusOK && (rec.Body.String() != source ||
			rec.Header().Get("Content-Type") != "text/html; charset=utf-8" || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox")) {
			t.Fatalf("unexpected HTML response: %v, %s", rec.Header(), rec.Body.String())
		}
	}
	if rec := request(http.MethodDelete, sessionPath, token); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE session = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodGet, path, token); rec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted session render = %d: %s", rec.Code, rec.Body.String())
	}
}
