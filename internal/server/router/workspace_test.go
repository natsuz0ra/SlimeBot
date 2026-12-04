package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"slimebot/internal/repositories"
	workspaceruntime "slimebot/internal/runtime/workspace"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/ws"
	chatsvc "slimebot/internal/services/chat"
	sessionsvc "slimebot/internal/services/session"
)

func TestWorkspaceRoutesUseOnlyPersistedSessionDirectory(t *testing.T) {
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "workspace_routes"))
	defer repo.Close()
	root, other := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "file.txt"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "draft.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	sessions := sessionsvc.NewSessionService(repo)
	session, err := sessions.Create(context.Background(), "Workspace chat", root)
	if err != nil {
		t.Fatal(err)
	}
	const token = "workspace-route-test"
	h := controller.NewHTTPController(sessions, nil, nil, nil, nil, nil, nil, nil, nil)
	router := New(h, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: token})
	base := "/api/sessions/" + session.ID + "/workspace/"
	req := localRequest(http.MethodGet, base+"file?path=file.txt", nil)
	q := req.URL.Query()
	q.Set("cwd", other)
	q.Set("workingDirectory", other)
	req.URL.RawQuery = q.Encode()
	req.Header.Set("X-CLI-Token", token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "inside") || strings.Contains(w.Body.String(), "outside") {
		t.Fatalf("root override was accepted: %d %s", w.Code, w.Body)
	}
	req = localRequest(http.MethodGet, base+"file?path=%2e%2e%2ffile.txt", nil)
	req.Header.Set("X-CLI-Token", token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("traversal = %d %s", w.Code, w.Body)
	}
	query := "?workingDirectory=" + url.QueryEscape(other)
	for _, tc := range []struct{ endpoint, want string }{
		{base + "files" + query, `["file.txt"]`},
		{"/api/working-directory/files" + query + "&q=dra", `["draft.md"]`},
	} {
		w = httptest.NewRecorder()
		req = localRequest(http.MethodGet, tc.endpoint, nil)
		req.Header.Set("X-CLI-Token", token)
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != tc.want {
			t.Fatalf("%s = %d %s", tc.endpoint, w.Code, w.Body)
		}
	}
}

func TestDraftWorkspacePreviewRoutes(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "draft notes.md"), []byte("draft preview"), 0600); err != nil {
		t.Fatal(err)
	}
	const token = "draft-preview-test"
	h := controller.NewHTTPController(nil, nil, nil, nil, nil, nil, nil, nil, nil)
	mux := New(h, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: token})
	preview := func(method, path, directory, credential string) *httptest.ResponseRecorder {
		query := url.Values{"path": {path}, "workingDirectory": {directory}}
		req := localRequest(http.MethodGet, "/api/working-directory/"+method+"?"+query.Encode(), nil)
		req.Header.Set("X-CLI-Token", credential)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, req)
		return response
	}
	for _, path := range []string{"draft notes.md", filepath.Join(root, "draft notes.md")} {
		if response := preview("file", path, root, token); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "draft preview") {
			t.Fatalf("file preview for %q = %d %s", path, response.Code, response.Body)
		}
	}
	if response := preview("tree", "", root, token); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "draft notes.md") {
		t.Fatalf("file tree = %d %s", response.Code, response.Body)
	}
	if response := preview("file", "draft notes.md", "relative", token); response.Code != http.StatusBadRequest {
		t.Fatalf("relative working directory accepted: %d %s", response.Code, response.Body)
	}
	if response := preview("file", "draft notes.md", root, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated preview = %d %s", response.Code, response.Body)
	}
}

func TestWorkspaceBranchSwitchRouteReservesTheWholeCheckout(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "file.txt"), []byte("source\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=Workspace", "-c", "user.email=workspace@example.test"}, args...)...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("add", ".")
	git("commit", "-m", "initial")
	git("branch", "feature/router")

	repo := repositories.New(repositories.NewSQLiteDBTest(t, "workspace_branch_switch"))
	defer repo.Close()
	sessions := sessionsvc.NewSessionService(repo)
	session, err := sessions.Create(t.Context(), "Project", project)
	if err != nil {
		t.Fatal(err)
	}
	service := chatsvc.NewChatServiceWithDeps(chatsvc.ChatServiceDeps{
		Store: repo, SettingsStore: repo, FileCheckpoints: workspaceruntime.NewCheckpoints(t.TempDir()),
	})
	h := controller.NewHTTPController(sessions, nil, nil, nil, nil, nil, nil, nil, nil)
	h.SetFileCheckpointService(service)
	const token = "branch-route-test"
	mux := New(h, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: token})
	base := "/api/sessions/" + session.ID + "/workspace/"
	request := func(method, endpoint, credential string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := localRequest(method, base+endpoint, strings.NewReader(`{"branch":"feature/router"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CLI-Token", credential)
		mux.ServeHTTP(w, r)
		return w
	}
	if w := request(http.MethodGet, "git-branches", token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"feature/router"`) {
		t.Fatalf("branches = %d %s", w.Code, w.Body)
	}
	if w := request(http.MethodPost, "git-switch", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated switch = %d %s", w.Code, w.Body)
	}
	release, err := service.ReserveWorkspaceMaintenance(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	w := request(http.MethodPost, "git-switch", token)
	release()
	if w.Code != http.StatusConflict || git("branch", "--show-current") != "main" {
		t.Fatalf("reserved switch = %d %s", w.Code, w.Body)
	}
	if w := request(http.MethodPost, "git-switch", token); w.Code != http.StatusNoContent || git("branch", "--show-current") != "feature/router" {
		t.Fatalf("switch = %d %s", w.Code, w.Body)
	}
}
