package router

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"slimebot/internal/domain"
	"slimebot/internal/repositories"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/ws"
	chatsvc "slimebot/internal/services/chat"
	sessionsvc "slimebot/internal/services/session"
)

func TestSessionWorkbenchRoutes(t *testing.T) {
	ctx := context.Background()
	db := repositories.NewSQLiteDBTest(t, "session_workbench")
	repo := repositories.New(db)
	t.Cleanup(func() { _ = repo.Close() })
	sessions := sessionsvc.NewSessionService(repo)
	old, err := sessions.Create(ctx, "审查 / Branch")
	if err != nil {
		t.Fatal(err)
	}
	newer, err := sessions.Create(ctx, "New chat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: old.ID, Role: "user", Content: "First message"}); err != nil {
		t.Fatal(err)
	}
	answer, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: old.ID, Role: "assistant", Content: "Answer"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&domain.ThinkingRecord{
		ID: "thinking", SessionID: old.ID, AssistantMessageID: &answer.ID, ThinkingID: "block", Content: "Private reasoning",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&domain.ToolCallRecord{
		ID: "tool", SessionID: old.ID, AssistantMessageID: &answer.ID, ToolCallID: "call",
		ToolName: "read_file", Status: "success", Output: "Tool result", ParamsJSON: `{"path":"README.md"}`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	const token = "session-workbench-test"
	h := &controller.HTTPController{}
	h.SetSessionWorkbenchService(sessions)
	handler := New(h, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: token})
	request := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := localRequest(method, "/api"+path, strings.NewReader(body))
		req.Header.Set("X-CLI-Token", token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s status %d: %s", method, path, res.Code, res.Body)
		}
		return res
	}
	path := "/sessions/" + old.ID
	request(http.MethodPatch, path+"/pin", `{}`, http.StatusBadRequest)
	first := request(http.MethodPatch, path+"/pin", `{"pinned":true}`, http.StatusOK)
	second := request(http.MethodPatch, path+"/pin", `{"pinned":true}`, http.StatusOK)
	var a, b domain.Session
	if json.Unmarshal(first.Body.Bytes(), &a) != nil || json.Unmarshal(second.Body.Bytes(), &b) != nil ||
		!a.IsPinned || a.PinnedAt == nil || b.PinnedAt == nil || !a.PinnedAt.Equal(*b.PinnedAt) {
		t.Fatalf("pin is not idempotent: %s / %s", first.Body, second.Body)
	}
	list, err := sessions.List(ctx, 10, 0, "")
	if err != nil || len(list.Sessions) != 2 || list.Sessions[0].ID != old.ID || list.Sessions[1].ID != newer.ID {
		t.Fatalf("unexpected pinned ordering: %+v %v", list, err)
	}
	request(http.MethodPatch, path+"/pin", `{"pinned":false}`, http.StatusOK)
	res := request(http.MethodGet, path+"/export?format=json&includeTools=false", "", http.StatusOK)
	if body := res.Body.String(); strings.Contains(body, "Private reasoning") || strings.Contains(body, "Tool result") || !strings.Contains(body, "First message") {
		t.Fatalf("unexpected JSON export: %s", body)
	}
	res = request(http.MethodGet, path+"/export?includeThinking=true", "", http.StatusOK)
	if body := res.Body.String(); !strings.Contains(body, "<details><summary>Thinking") || !strings.Contains(body, "Tool result") || strings.Index(body, "First message") > strings.Index(body, "Answer") {
		t.Fatalf("unexpected Markdown export: %s", body)
	}
	_, params, err := mime.ParseMediaType(res.Header().Get("Content-Disposition"))
	if err != nil || !strings.HasPrefix(params["filename"], "slimebot-审查-Branch-") || !strings.HasSuffix(params["filename"], ".md") {
		t.Fatalf("filename header: %v, %v", params, err)
	}
	request(http.MethodGet, path+"/export?format=xml", "", http.StatusBadRequest)
}

func TestForkSessionRoute(t *testing.T) {
	ctx := t.Context()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "fork_route"))
	t.Cleanup(func() { _ = repo.Close() })
	sessions := sessionsvc.NewSessionService(repo)
	source, err := sessions.Create(ctx, "Source")
	if err != nil {
		t.Fatal(err)
	}
	uploads := chatsvc.NewChatUploadService(t.TempDir())
	staged, err := uploads.RegisterLocalFiles(source.ID, []chatsvc.LocalAttachmentFile{{Name: "note.txt", Data: []byte("notes")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := uploads.Commit(staged); err != nil {
		t.Fatal(err)
	}
	note := staged[0]
	user, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: source.ID, Role: "user", Content: "Question",
		Attachments: []domain.MessageAttachment{{ID: note.ID, Name: note.Name, ContentHash: note.ContentHash}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: source.ID, Role: "assistant", Content: "Reply"}); err != nil {
		t.Fatal(err)
	}
	h := controller.NewHTTPController(sessions, nil, nil, nil, nil, nil, nil, nil, uploads)
	handler := New(h, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: "fork-test"})
	for _, tc := range []struct {
		name, id, body, forkName string
		status, messageCount     int
	}{
		{"empty body", source.ID, "", "Source (Fork)", http.StatusOK, 2},
		{"partial", source.ID, `{"upToMessageId":"` + user.ID + `","name":" Branch "}`, "Branch", http.StatusOK, 1},
		{"missing source", "missing", "", "", http.StatusNotFound, 0},
		{"missing message", source.ID, `{"upToMessageId":"missing"}`, "", http.StatusNotFound, 0},
		{"malformed", source.ID, `{"name":`, "", http.StatusBadRequest, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := localRequest(http.MethodPost, "/api/sessions/"+tc.id+"/fork", strings.NewReader(tc.body))
			req.Header.Set("X-CLI-Token", "fork-test")
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", res.Code, tc.status, res.Body)
			}
			if tc.status != http.StatusOK {
				return
			}
			var fork domain.Session
			if err := json.Unmarshal(res.Body.Bytes(), &fork); err != nil || fork.ID == source.ID || fork.Name != tc.forkName || !fork.IsTitleLocked {
				t.Fatalf("fork = %+v, %v", fork, err)
			}
			history, err := sessions.GetMessageHistory(ctx, fork.ID, 10, nil, nil, nil, nil)
			if err != nil || len(history.Messages) != tc.messageCount {
				t.Fatalf("fork messages = %+v, %v", history.Messages, err)
			}
			if data, err := uploads.ReadPersisted(fork.ID, note.ContentHash, note.Name); err != nil || string(data) != "notes" {
				t.Fatalf("fork attachment = %q, %v", data, err)
			}
		})
	}
}

func TestSessionContentSearchRoute(t *testing.T) {
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "session_content_search"))
	t.Cleanup(func() { _ = repo.Close() })
	sessions := sessionsvc.NewSessionService(repo)
	session, err := sessions.Create(t.Context(), "Search route")
	if err != nil {
		t.Fatal(err)
	}
	message, err := repo.AddMessageWithInput(t.Context(), domain.AddMessageInput{
		SessionID: session.ID, Role: "assistant", Content: "部署 ÄPI / äpi",
	})
	if err != nil {
		t.Fatal(err)
	}
	h := controller.NewHTTPController(sessions, nil, nil, nil, nil, nil, nil, nil, nil)
	handler := New(h, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: "test-token"})
	request := func(path, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := localRequest(http.MethodGet, "/api/sessions/"+path, nil)
		req.Header.Set("X-CLI-Token", token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("search status %d, want %d: %s", res.Code, status, res.Body)
		}
		return res
	}
	res := request(session.ID+"/messages/search?q=%C3%A4pi", "test-token", http.StatusOK)
	var found domain.SessionContentSearch
	if err := json.Unmarshal(res.Body.Bytes(), &found); err != nil || found.Total != 2 || len(found.Matches) != 1 ||
		found.Matches[0].MessageID != message.ID || found.Matches[0].MatchCount != 2 {
		t.Fatalf("search payload %s: %v", res.Body, err)
	}
	request(session.ID+"/messages/search?q=x", "", http.StatusUnauthorized)
	request("missing/messages/search?q=x", "test-token", http.StatusNotFound)
	request(session.ID+"/messages/search?q="+strings.Repeat("a", 101), "test-token", http.StatusBadRequest)
}

func TestCompactSessionMessages(t *testing.T) {
	ctx := t.Context()
	db := repositories.NewSQLiteDBTest(t, "compact_session_messages")
	repo := repositories.New(db)
	t.Cleanup(func() { _ = repo.Close() })
	sessions := sessionsvc.NewSessionService(repo)
	session, err := sessions.Create(ctx, "history")
	if err != nil {
		t.Fatal(err)
	}
	other, err := sessions.Create(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "assistant", Content: "answer"})
	if err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("é", 2048)
	for _, id := range []string{"large", "small", "failed", "different", "nested", "duplicate", "second"} {
		row := domain.ToolCallRecord{ID: id, RequestID: id, SessionID: session.ID, AssistantMessageID: &msg.ID, ToolCallID: id, ToolName: "exec", Command: "run", Status: "completed", ParamsJSON: `{"command":"test"}`, MetadataJSON: `{"key":"value"}`, Output: large}
		switch id {
		case "small":
			row.Output = strings.Repeat("s", 4095)
		case "failed":
			row.Status = "error"
		case "different":
			row.ToolName = "read_file"
		case "nested":
			row.ParentToolCallID = "parent"
		case "second":
			row.ToolCallID = "duplicate"
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	h := controller.NewHTTPController(sessions, nil, nil, nil, nil, nil, nil, nil, nil)
	handler := New(h, ws.NewController(nil, nil), nil, RouterConfig{Headless: true, CLIToken: "test"})
	get := func(path string, status int, dest any) {
		t.Helper()
		req := localRequest(http.MethodGet, "/api/sessions/"+path, nil)
		req.Header.Set("X-CLI-Token", "test")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s got %d: %.300s", path, res.Code, res.Body.String())
		}
		if dest != nil {
			if err := json.Unmarshal(res.Body.Bytes(), dest); err != nil {
				t.Fatal(err)
			}
		}
	}
	path := session.ID + "/messages"
	for _, tc := range []struct {
		query                   string
		includeSession, compact bool
	}{
		{"", false, false},
		{"?includeSession=true", true, false},
		{"?compactTools=true", false, true},
		{"?includeSession=true&compactTools=true", true, true},
	} {
		var page struct {
			Session                       *domain.Session
			ToolCallsByAssistantMessageID map[string][]sessionsvc.ToolCallHistory
		}
		get(path+tc.query, 200, &page)
		if (page.Session != nil) != tc.includeSession || tc.includeSession && page.Session.ID != session.ID {
			t.Fatalf("unexpected session for %q", tc.query)
		}
		calls := page.ToolCallsByAssistantMessageID[msg.ID]
		if len(calls) != 7 {
			t.Fatalf("got %d calls", len(calls))
		}
		for _, call := range calls {
			deferred := tc.compact && call.ToolCallID == "large"
			if call.OutputDeferred != deferred || (call.Output == "") != deferred || call.Params["command"] != "test" || call.Metadata == nil {
				t.Fatalf("invalid projection for %s compact=%v", call.ToolCallID, tc.compact)
			}
		}
	}
	detail := "/messages/" + msg.ID + "/tools/"
	var output struct{ Output string }
	get(session.ID+detail+"large/output", 200, &output)
	if output.Output != large {
		t.Fatal("output changed")
	}
	get(session.ID+detail+"duplicate/output", 409, nil)
	get(session.ID+detail+"missing/output", 404, nil)
	get(other.ID+detail+"large/output", 404, nil)
	get(path+"/missing/tools/large/output", 404, nil)
	get("missing/messages?includeSession=true", 404, nil)
}
