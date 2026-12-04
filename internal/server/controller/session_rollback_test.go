package controller_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/repositories"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/router"
	"slimebot/internal/server/ws"
	chatsvc "slimebot/internal/services/chat"
	sessionsvc "slimebot/internal/services/session"
)

func TestRollbackSessionMessage(t *testing.T) {
	ctx := context.Background()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "session_rollback"))
	t.Cleanup(func() { _ = repo.Close() })
	session, err := repo.CreateSession(ctx, "rollback")
	if err != nil {
		t.Fatal(err)
	}
	user, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "user", Content: "Review @docs/test.md"})
	if err != nil {
		t.Fatal(err)
	}
	assistant, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "assistant", Content: "answer"})
	if err != nil {
		t.Fatal(err)
	}

	chat := chatsvc.NewChatServiceWithDeps(chatsvc.ChatServiceDeps{Store: repo})
	httpController := controller.NewHTTPController(sessionsvc.NewSessionService(repo), nil, nil, nil, nil, nil, nil, nil, nil)
	httpController.SetFileCheckpointService(chat)
	handler := router.New(httpController, &ws.Controller{}, nil, router.RouterConfig{DesktopToken: "test-token", Headless: true})

	rollback := func(t *testing.T, sessionID, messageID string, want int) *httptest.ResponseRecorder {
		t.Helper()
		path := "/api/sessions/" + url.PathEscape(sessionID) + "/messages/" + url.PathEscape(messageID) + "/rollback"
		request := httptest.NewRequest(http.MethodPost, path, nil)
		request.RemoteAddr = "127.0.0.1:12345"
		request.Header.Set("Authorization", "Bearer test-token")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("rollback status = %d, want %d: %s", response.Code, want, response.Body.String())
		}
		return response
	}

	t.Run("platform sessions", func(t *testing.T) {
		rollback(t, constants.MessagePlatformSessionID, user.ID, http.StatusBadRequest)
		rollback(t, constants.MessagePlatformSessionIDFor("telegram")+":chat-id", user.ID, http.StatusBadRequest)
	})
	t.Run("empty ID", func(t *testing.T) {
		rollback(t, " ", user.ID, http.StatusBadRequest)
		rollback(t, session.ID, " ", http.StatusBadRequest)
	})
	t.Run("active turn", func(t *testing.T) {
		release, err := chat.ReserveSessionMaintenance(session.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		rollback(t, session.ID, user.ID, http.StatusConflict)
	})
	t.Run("invalid message", func(t *testing.T) {
		rollback(t, session.ID, assistant.ID, http.StatusBadRequest)
		rollback(t, session.ID, "missing", http.StatusNotFound)
	})
	t.Run("success and retry", func(t *testing.T) {
		response := rollback(t, session.ID, user.ID, http.StatusOK)
		var body struct {
			MessageID string `json:"messageId"`
			Content   string `json:"content"`
			Seq       int64  `json:"seq"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.MessageID != user.ID || body.Content != user.Content || body.Seq != user.Seq {
			t.Fatalf("rollback response = %+v, err = %v", body, err)
		}
		if remaining, err := repo.ListAllSessionMessages(ctx, session.ID, 0); err != nil || len(remaining) != 0 {
			t.Fatalf("remaining history = %+v, err = %v", remaining, err)
		}
		rollback(t, session.ID, user.ID, http.StatusNotFound)
	})
}
