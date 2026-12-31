package clicmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/runtime"

	"github.com/gorilla/websocket"
)

func (f *fixture) mockHost(handler http.HandlerFunc) {
	t := f.t
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CLI-Token") != "test-token" {
			t.Error("missing loopback authentication")
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	leases := 0
	f.opts.connect = func(ctx context.Context, db string) (runtime.LocalHostState, func(), error) {
		if db != filepath.Join(f.home, "storage", "data.db") {
			t.Fatalf("unexpected db %s", db)
		}
		leases++
		return runtime.LocalHostState{Address: server.Listener.Addr().String(), Token: "test-token"}, func() { leases-- }, nil
	}
	t.Cleanup(func() {
		if leases != 0 {
			t.Fatalf("leaked %d leases", leases)
		}
	})
}

func TestHeadlessStreamsAndApprovals(t *testing.T) {
	f := setup(t)
	project, err := filepath.EvalSymlinks(f.home)
	if err != nil {
		t.Fatal(err)
	}
	f.json("provider", "add", "test", "--api-key", "private-value", "--base-url", "https://example.test")
	f.json("model", "add", "test", "one")
	f.json("model", "use", "test:one")
	f.json("config", "set", "thinkingLevel", "high")
	f.mockHost(func(w http.ResponseWriter, r *http.Request) {
		cwd, _ := url.PathUnescape(r.Header.Get("X-CLI-Working-Directory"))
		if cwd != project {
			t.Errorf("incorrect cwd %s", cwd)
		}
		s := domain.Session{ID: "s", WorkingDirectory: project}
		switch r.URL.Path {
		case "/api/sessions":
			if r.Method == "GET" {
				json.NewEncoder(w).Encode(map[string]any{"sessions": []domain.Session{s}})
				return
			}
			var created domain.Session
			if err := json.NewDecoder(r.Body).Decode(&created); err != nil || created.WorkingDirectory != project {
				t.Errorf("create: %+v %v", created, err)
			}
			json.NewEncoder(w).Encode(s)
		case "/api/sessions/s":
			json.NewEncoder(w).Encode(s)
		case "/ws/run":
			if r.URL.Query().Get("approval") != "ask" || r.URL.Query().Get("sandbox") != "workspace-write" {
				t.Errorf("options: %v", r.URL.Query())
			}
			upgrader := websocket.Upgrader{}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var request map[string]string
			if err = conn.ReadJSON(&request); err != nil || request["sessionId"] != "s" || request["content"] != "review\n\ndiff" || request["thinkingLevel"] != "high" || request["modelId"] != "test:one" {
				t.Errorf("chat: %v, %v", request, err)
				return
			}
			conn.WriteJSON(event{Type: "start", SessionID: "s", TurnID: "turn"})
			conn.WriteJSON(map[string]any{"type": "tool_call_start", "sessionId": "s", "toolCallId": "t", "toolName": "exec", "requiresApproval": true, "params": map[string]string{"token": "private-value"}})
			var response map[string]any
			if err = conn.ReadJSON(&response); err != nil || response["approved"] != false || response["toolCallId"] != "t" {
				t.Errorf("pipe approved operation: %v, %v", response, err)
				return
			}
			conn.WriteJSON(event{Type: "chunk", SessionID: "other", Content: "unexpected"})
			conn.WriteJSON(event{Type: "chunk", SessionID: "s", Content: "hello"})
			conn.WriteJSON(event{Type: "chunk", SessionID: "s", Content: " world"})
			conn.WriteJSON(event{Type: "done", SessionID: "s", Answer: "<!-- THINKING:internal -->\nhello world"})
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	})
	for _, args := range [][]string{{"run", "review"}, {"-p", "review", "--session", "s", "--json"}, {"--print", "review", "--continue", "--format=jsonl"}} {
		out, err := f.call("diff", append(args, "--cwd", project, "--approval", "ask", "--sandbox", "workspace-write")...)
		if err != nil || strings.Contains(out, "private-value") || strings.Contains(out, "unexpected") {
			t.Fatal(out, err)
		}
		switch args[0] {
		case "run":
			if out != "hello world\n" {
				t.Fatal(out)
			}
		case "-p":
			if !json.Valid([]byte(out)) || !strings.Contains(out, `"answer":"hello world"`) {
				t.Fatal(out)
			}
		case "--print":
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if len(lines) != 5 {
				t.Fatal(out)
			}
			for _, line := range lines {
				if !json.Valid([]byte(line)) {
					t.Fatal(line)
				}
			}
		}
	}
}

func TestSessionManagementAndTUIResume(t *testing.T) {
	f := setup(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	current := domain.Session{ID: "current", Name: "Recent", WorkingDirectory: cwd, UpdatedAt: time.Now()}
	f.mockHost(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sessions":
			// Project filtering happens before the requested limit, across pages.
			if r.URL.Query().Get("offset") == "0" {
				json.NewEncoder(w).Encode(map[string]any{"sessions": []domain.Session{{ID: "other", WorkingDirectory: "elsewhere"}, {ID: "old", IsPinned: true, WorkingDirectory: cwd}}, "hasMore": true})
			} else {
				json.NewEncoder(w).Encode(map[string]any{"sessions": []domain.Session{current}})
			}
		case "/api/sessions/current":
			if r.Method == "DELETE" {
				w.WriteHeader(204)
				return
			}
			json.NewEncoder(w).Encode(current)
		case "/api/sessions/search":
			if r.URL.Query().Get("q") != "a & b" {
				t.Error("unescaped search")
			}
			io.WriteString(w, `{"hits":[{"sessionId":"current"}]}`)
		case "/api/sessions/current/export":
			if r.URL.Query().Get("format") == "markdown" {
				io.WriteString(w, "# Recent")
				return
			}
			io.WriteString(w, `{"messages":[]}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	})
	if out := f.json("session", "list", "--project", cwd, "--limit", "2"); strings.Contains(out, "other") || !strings.Contains(out, "current") {
		t.Fatal(out)
	}
	if out := f.json("session", "search", "a & b"); !strings.Contains(out, "current") {
		t.Fatal(out)
	}
	if out := f.json("session", "export", "current"); out != `{"messages":[]}` {
		t.Fatal(out)
	}
	path := filepath.Join(f.home, "export.md")
	f.json("session", "export", "current", "--format", "md", "-o", path)
	if b, err := os.ReadFile(path); err != nil || string(b) != "# Recent" {
		t.Fatal(string(b), err)
	}
	var resumed []string
	f.opts.Resume = func(id, name string) error { resumed = append(resumed, id+":"+name); return nil }
	for _, args := range [][]string{{"--continue"}, {"--resume", "current"}, {"--resume"}} {
		if _, err := f.call("", args...); err != nil {
			t.Fatal(err)
		}
	}
	if fmt.Sprint(resumed) != "[current:Recent current:Recent :]" {
		t.Fatal(resumed)
	}
	f.json("session", "delete", "current")
}
