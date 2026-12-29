package controller

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/repositories"
	sessionsvc "slimebot/internal/services/session"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func TestCreateSession_ReturnsBadRequestForMalformedJSON(t *testing.T) {
	controller := NewHTTPController(nil, nil, nil, nil, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/sessions", bytes.NewBufferString(`{"name":`))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()

	controller.CreateSession(NewChiContext(resp, req))

	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d body=%s", resp.Code, resp.Body.String())
	}
}

func TestDeleteSessionClearsTurnLearningAfterCommit(t *testing.T) {
	ctx := t.Context()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "session_learning_cleanup"))
	t.Cleanup(func() { _ = repo.Close() })
	session, err := repo.CreateSession(ctx, "queued learning")
	if err != nil {
		t.Fatal(err)
	}
	controller := NewHTTPController(sessionsvc.NewSessionService(repo), nil, nil, nil, nil, nil, nil, nil, nil)
	var forgotten []string
	controller.SetTurnLearningCleanup(func(id string) {
		forgotten = append(forgotten, id)
		if _, err := repo.GetSessionByID(ctx, id); !errors.Is(err, apperrors.ErrNotFound) {
			t.Errorf("learning cleanup ran before deletion committed: %v", err)
		}
	})
	router := chi.NewRouter()
	router.Delete("/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		controller.DeleteSession(NewChiContext(w, r))
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/sessions/"+session.ID, nil))
	if response.Code != http.StatusNoContent || len(forgotten) != 1 || forgotten[0] != session.ID {
		t.Fatalf("delete status = %d, learning cleanup calls = %v", response.Code, forgotten)
	}
}

func TestLegacyPlatformSessionsCanBeRenamedAndDeleted(t *testing.T) {
	ctx := context.Background()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "legacy_platform_sessions"))
	t.Cleanup(func() { _ = repo.Close() })
	controller := NewHTTPController(sessionsvc.NewSessionService(repo), nil, nil, nil, nil, nil, nil, nil, nil)
	router := chi.NewRouter()
	router.Patch("/sessions/{id}/name", func(w http.ResponseWriter, r *http.Request) {
		controller.RenameSession(NewChiContext(w, r))
	})
	router.Delete("/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		controller.DeleteSession(NewChiContext(w, r))
	})

	for _, id := range []string{"im-platform-session", "im-platform-session:feishu"} {
		t.Run(id, func(t *testing.T) {
			if _, err := repo.CreateSessionWithID(ctx, id, "Original name"); err != nil {
				t.Fatal(err)
			}

			path := "/sessions/" + id
			request := httptest.NewRequest(http.MethodPatch, path+"/name", strings.NewReader(`{"name":"New name"}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusNoContent {
				t.Fatalf("rename status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
			}
			session, err := repo.GetSessionByID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if session.Name != "New name" {
				t.Fatalf("renamed session name = %q, want %q", session.Name, "New name")
			}

			response = httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, path, nil))
			if response.Code != http.StatusNoContent {
				t.Fatalf("delete status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
			}
			if _, err := repo.GetSessionByID(ctx, id); !errors.Is(err, apperrors.ErrNotFound) {
				t.Fatalf("deleted session lookup error = %v, want %v", err, apperrors.ErrNotFound)
			}
		})
	}
}

type sessionServiceStub struct {
	compactedUntilSeq int64
	messages          []domain.Message
	toolRecords       []domain.ToolCallRecord
	thinkingRecords   []domain.ThinkingRecord
	teamRuns          []domain.TeamRun
	teamMembers       []domain.TeamMemberRun
}

func (s sessionServiceStub) List(ctx context.Context, limit int, offset int, query string) (sessionsvc.ListResult, error) {
	return sessionsvc.ListResult{}, nil
}

func (s sessionServiceStub) Create(ctx context.Context, name string, workingDirectory ...string) (*domain.Session, error) {
	return nil, nil
}

func (s sessionServiceStub) Fork(context.Context, string, string, string) (*domain.Session, error) {
	return nil, apperrors.ErrNotFound
}

func (s sessionServiceStub) RenameByUser(ctx context.Context, id, name string) error {
	return nil
}

func (s sessionServiceStub) Delete(ctx context.Context, id string) error {
	return nil
}

func (s sessionServiceStub) RollbackFromUserMessage(context.Context, string, string) (*domain.Message, error) {
	return nil, apperrors.ErrNotFound
}

func (s sessionServiceStub) GetHistoryNav(context.Context, string) ([]sessionsvc.HistoryNavItem, error) {
	return []sessionsvc.HistoryNavItem{}, nil
}

func (s sessionServiceStub) ListSessionAttachments(context.Context, string) ([]domain.MessageAttachment, error) {
	return nil, nil
}

func (s sessionServiceStub) FindSessionAttachment(context.Context, string, string) (*domain.MessageAttachment, error) {
	return nil, nil
}

func (s sessionServiceStub) ListSessionHTMLRenderIDs(context.Context, string) ([]string, error) {
	return nil, nil
}

func (sessionServiceStub) GetToolCallOutput(context.Context, string, string, string) (string, error) {
	return "", nil
}

func (s sessionServiceStub) GetMessageHistory(ctx context.Context, sessionID string, limit int, before *time.Time, beforeSeq *int64, after *time.Time, afterSeq *int64, opts ...sessionsvc.HistoryOptions) (sessionsvc.MessageHistoryPage, error) {
	messageIDSet := make(map[string]struct{}, len(s.messages))
	interruptedAssistantIDs := make(map[string]struct{}, len(s.messages))
	for _, message := range s.messages {
		messageIDSet[message.ID] = struct{}{}
		if message.Role == "assistant" && message.IsInterrupted {
			interruptedAssistantIDs[message.ID] = struct{}{}
		}
	}
	return sessionsvc.MessageHistoryPage{
		Messages:                        s.messages,
		ToolCallsByAssistantMessageID:   testBuildToolCallHistory(s.toolRecords, messageIDSet, interruptedAssistantIDs),
		ThinkingByAssistantMessageID:    testBuildThinkingHistory(s.thinkingRecords, messageIDSet, interruptedAssistantIDs),
		ReplyTimingByAssistantMessageID: testBuildReplyTiming(s.messages),
		TeamRuns:                        s.teamRuns,
		TeamMemberRuns:                  s.teamMembers,
		CompactedUntilSeq:               s.compactedUntilSeq,
	}, nil
}

func testFormatHistoryTime(value time.Time) string {
	return value.Format("2006-01-02T15:04:05.000Z07:00")
}

func testBuildToolCallHistory(records []domain.ToolCallRecord, messageIDSet, interruptedAssistantIDs map[string]struct{}) map[string][]sessionsvc.ToolCallHistory {
	byAssistantID := make(map[string][]sessionsvc.ToolCallHistory)
	for _, record := range records {
		if record.AssistantMessageID == nil {
			continue
		}
		key := *record.AssistantMessageID
		if _, ok := messageIDSet[key]; !ok {
			continue
		}
		status := record.Status
		errText := record.Error
		if _, interrupted := interruptedAssistantIDs[key]; interrupted && (status == constants.ToolCallStatusPending || status == constants.ToolCallStatusExecuting) {
			status = constants.ToolCallStatusError
			if errText == "" {
				errText = "Execution cancelled."
			}
		}
		byAssistantID[key] = append(byAssistantID[key], sessionsvc.ToolCallHistory{
			ToolCallID:       record.ToolCallID,
			ToolName:         record.ToolName,
			Command:          record.Command,
			Params:           map[string]any{},
			Status:           status,
			RequiresApproval: record.RequiresApproval,
			ParentToolCallID: record.ParentToolCallID,
			SubagentRunID:    record.SubagentRunID,
			Output:           record.Output,
			Error:            errText,
			StartedAt:        testFormatHistoryTime(record.StartedAt),
		})
	}
	return byAssistantID
}

func testBuildThinkingHistory(records []domain.ThinkingRecord, messageIDSet, interruptedAssistantIDs map[string]struct{}) map[string][]sessionsvc.ThinkingHistory {
	byAssistantID := make(map[string][]sessionsvc.ThinkingHistory)
	for _, record := range records {
		if record.AssistantMessageID == nil {
			continue
		}
		key := *record.AssistantMessageID
		if _, ok := messageIDSet[key]; !ok {
			continue
		}
		status := record.Status
		if _, interrupted := interruptedAssistantIDs[key]; interrupted && status == "streaming" {
			status = "completed"
		}
		byAssistantID[key] = append(byAssistantID[key], sessionsvc.ThinkingHistory{
			ThinkingID:       record.ThinkingID,
			ParentToolCallID: record.ParentToolCallID,
			SubagentRunID:    record.SubagentRunID,
			Content:          record.Content,
			Status:           status,
			StartedAt:        testFormatHistoryTime(record.StartedAt),
			DurationMs:       record.DurationMs,
		})
	}
	return byAssistantID
}

func testBuildReplyTiming(messages []domain.Message) map[string]sessionsvc.ReplyTiming {
	byAssistantID := make(map[string]sessionsvc.ReplyTiming)
	var previousUser *domain.Message
	for idx := range messages {
		message := messages[idx]
		switch message.Role {
		case "user":
			previousUser = &messages[idx]
		case "assistant":
			if previousUser == nil {
				continue
			}
			byAssistantID[message.ID] = sessionsvc.ReplyTiming{
				StartedAt:  testFormatHistoryTime(previousUser.CreatedAt),
				FinishedAt: testFormatHistoryTime(message.CreatedAt),
				DurationMs: message.CreatedAt.Sub(previousUser.CreatedAt).Milliseconds(),
			}
			previousUser = nil
		}
	}
	return byAssistantID
}

func TestListMessages_ReturnsReplyTimingAndCompactionBoundary(t *testing.T) {
	sessionID := "session-1"
	userAt := time.Date(2026, 4, 29, 1, 2, 3, 0, time.UTC)
	assistantAt := userAt.Add(2500 * time.Millisecond)
	controller := NewHTTPController(sessionServiceStub{messages: []domain.Message{
		{ID: "user-1", SessionID: sessionID, Role: "user", Content: "hello", CreatedAt: userAt, Seq: 1},
		{ID: "assistant-1", SessionID: sessionID, Role: "assistant", Content: "hi", CreatedAt: assistantAt, Seq: 2},
	}, compactedUntilSeq: 1}, nil, nil, nil, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/sessions/"+sessionID+"/messages", nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("id", sessionID)
	req = req.WithContext(contextWithRoute(req.Context(), routeCtx))
	resp := httptest.NewRecorder()
	ctx := NewChiContext(resp, req)

	controller.ListMessages(ctx)

	if resp.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", resp.Code, resp.Body.String())
	}
	body := resp.Body.String()
	if !strings.Contains(body, `"compactedUntilSeq":1`) {
		t.Fatalf("expected compaction boundary in history response: %s", body)
	}
	if !bytes.Contains([]byte(body), []byte(`"replyTimingByAssistantMessageId"`)) {
		t.Fatalf("expected reply timing map in response body: %s", body)
	}
	if !bytes.Contains([]byte(body), []byte(`"assistant-1":{"startedAt":"2026-04-29T01:02:03.000Z","finishedAt":"2026-04-29T01:02:05.500Z","durationMs":2500}`)) {
		t.Fatalf("unexpected reply timing body: %s", body)
	}
}

func TestListMessagesReturnsTeamHistoryCollections(t *testing.T) {
	controller := NewHTTPController(sessionServiceStub{
		messages:    []domain.Message{{ID: "assistant-1", SessionID: "session-1", Role: "assistant", Content: "answer"}},
		teamRuns:    []domain.TeamRun{{ID: "team-1", SessionID: "session-1", RequestID: "request-1", Status: domain.TeamRunStatusSucceeded}},
		teamMembers: []domain.TeamMemberRun{{ID: "member-1", TeamRunID: "team-1", ToolCallID: "tool-1", Status: domain.TeamMemberRunStatusSucceeded}},
	}, nil, nil, nil, nil, nil, nil, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/sessions/session-1/messages", nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("id", "session-1")
	req = req.WithContext(contextWithRoute(req.Context(), routeCtx))
	resp := httptest.NewRecorder()

	controller.ListMessages(NewChiContext(resp, req))

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", resp.Code, resp.Body.String())
	}
	body := resp.Body.String()
	if !bytes.Contains([]byte(body), []byte(`"teamRuns":[{"id":"team-1"`)) {
		t.Fatalf("missing team runs: %s", body)
	}
	if !bytes.Contains([]byte(body), []byte(`"teamMemberRuns":[{"id":"member-1"`)) {
		t.Fatalf("missing team members: %s", body)
	}
}

func TestListMessages_NormalizesInterruptedOpenToolAndThinkingHistory(t *testing.T) {
	sessionID := "session-1"
	assistantID := "assistant-1"
	assistantIDPtr := assistantID
	assistantAt := time.Date(2026, 4, 29, 1, 2, 3, 0, time.UTC)
	controller := NewHTTPController(sessionServiceStub{
		messages: []domain.Message{{
			ID:            assistantID,
			SessionID:     sessionID,
			Role:          "assistant",
			Content:       "<!-- TOOL_CALL:parent-tool -->",
			IsInterrupted: true,
			CreatedAt:     assistantAt,
			Seq:           1,
		}},
		toolRecords: []domain.ToolCallRecord{{
			ToolCallID:         "parent-tool",
			ToolName:           "run_subagent",
			Command:            "delegate",
			ParamsJSON:         `{}`,
			Status:             "executing",
			RequiresApproval:   false,
			AssistantMessageID: &assistantIDPtr,
			StartedAt:          assistantAt,
		}},
		thinkingRecords: []domain.ThinkingRecord{{
			ThinkingID:         "think-child",
			ParentToolCallID:   "parent-tool",
			SubagentRunID:      "sub-run",
			Content:            "child reasoning",
			Status:             "streaming",
			AssistantMessageID: &assistantIDPtr,
			StartedAt:          assistantAt,
		}},
	}, nil, nil, nil, nil, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/sessions/"+sessionID+"/messages", nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("id", sessionID)
	req = req.WithContext(contextWithRoute(req.Context(), routeCtx))
	resp := httptest.NewRecorder()

	controller.ListMessages(NewChiContext(resp, req))

	if resp.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", resp.Code, resp.Body.String())
	}
	body := resp.Body.String()
	if !bytes.Contains([]byte(body), []byte(`"status":"error"`)) || !bytes.Contains([]byte(body), []byte(`"error":"Execution cancelled."`)) {
		t.Fatalf("expected interrupted open tool to be returned as error: %s", body)
	}
	if !bytes.Contains([]byte(body), []byte(`"thinkingId":"think-child"`)) || !bytes.Contains([]byte(body), []byte(`"status":"completed"`)) {
		t.Fatalf("expected interrupted streaming thinking to be returned as completed: %s", body)
	}
}

func contextWithRoute(parent context.Context, routeCtx *chi.Context) context.Context {
	return context.WithValue(parent, chi.RouteCtxKey, routeCtx)
}

func (s sessionServiceStub) FindContent(context.Context, string, string) (domain.SessionContentSearch, error) {
	return domain.SessionContentSearch{}, nil
}

func (s sessionServiceStub) Search(ctx context.Context, query, scope string, limit, offset int) (sessionsvc.SearchResult, error) {
	return sessionsvc.SearchResult{Hits: []domain.ChatSearchHit{}}, nil
}

func TestSearchChatsRejectsInvalidQuery(t *testing.T) {
	controller := NewHTTPController(nil, nil, nil, nil, nil, nil, nil, nil, nil)
	for _, query := range []string{"scope=unknown", "offset=-1", "limit=0", "offset=oops", "q=" + strings.Repeat("a", 101)} {
		response := httptest.NewRecorder()
		controller.SearchChats(NewChiContext(response, httptest.NewRequest(http.MethodGet, "/sessions/search?"+query, nil)))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("query %q: %d", query, response.Code)
		}
	}
}

func (s sessionServiceStub) Get(ctx context.Context, id string) (*domain.Session, error) {
	return &domain.Session{ID: id}, nil
}

func TestListSessionsSeparatesActiveAndArchived(t *testing.T) {
	ctx := t.Context()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "controller_list_archived"))
	t.Cleanup(func() { _ = repo.Close() })

	active, err := repo.CreateSession(ctx, "Active Session")
	if err != nil {
		t.Fatal(err)
	}
	archived, err := repo.CreateSession(ctx, "Archived Session")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetSessionArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}

	ctrl := NewHTTPController(sessionsvc.NewSessionService(repo), nil, nil, nil, nil, nil, nil, nil, nil)

	activeResp := httptest.NewRecorder()
	ctrl.ListSessions(NewChiContext(activeResp, httptest.NewRequest(http.MethodGet, "/sessions?limit=50", nil)))
	if activeResp.Code != http.StatusOK {
		t.Fatalf("active status = %d body=%s", activeResp.Code, activeResp.Body.String())
	}
	if !strings.Contains(activeResp.Body.String(), active.ID) || strings.Contains(activeResp.Body.String(), archived.ID) {
		t.Fatalf("expected only active session %s, got %s", active.ID, activeResp.Body.String())
	}

	archivedResp := httptest.NewRecorder()
	ctrl.ListSessions(NewChiContext(archivedResp, httptest.NewRequest(http.MethodGet, "/sessions?limit=50&archived=true", nil)))
	if archivedResp.Code != http.StatusOK {
		t.Fatalf("archived status = %d body=%s", archivedResp.Code, archivedResp.Body.String())
	}
	if !strings.Contains(archivedResp.Body.String(), archived.ID) || strings.Contains(archivedResp.Body.String(), active.ID) {
		t.Fatalf("expected only archived session %s, got %s", archived.ID, archivedResp.Body.String())
	}
}
