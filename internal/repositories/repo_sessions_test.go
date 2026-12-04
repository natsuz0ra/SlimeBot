package repositories

import (
	"context"
	"testing"
	"time"

	"slimebot/internal/domain"

	"github.com/google/uuid"
)

func TestUpdateSessionTitle_LocksTheSessionOnTheFirstUpdate(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_sessions_update_title"))
	ctx := context.Background()

	session, err := repo.CreateSession(ctx, "New Chat")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	updated, err := repo.UpdateSessionTitle(ctx, session.ID, "新的标题")
	if err != nil {
		t.Fatalf("update title failed: %v", err)
	}
	if !updated {
		t.Fatal("expected title update to report true")
	}

	reloaded, err := repo.GetSessionByID(ctx, session.ID)
	if err != nil {
		t.Fatalf("reload session failed: %v", err)
	}
	if reloaded == nil || reloaded.Name != "新的标题" || !reloaded.IsTitleLocked {
		t.Fatalf("unexpected session title after update: %+v", reloaded)
	}

	updated, err = repo.UpdateSessionTitle(ctx, session.ID, "第二个标题")
	if err != nil {
		t.Fatalf("second generated title update failed: %v", err)
	}
	if updated {
		t.Fatal("expected second generated title update to report false")
	}

	if err := repo.RenameSessionByUser(context.Background(), session.ID, "用户标题"); err != nil {
		t.Fatalf("rename session by user failed: %v", err)
	}
	updated, err = repo.UpdateSessionTitle(ctx, session.ID, "自动标题")
	if err != nil {
		t.Fatalf("update title on locked session failed: %v", err)
	}
	if updated {
		t.Fatal("expected locked session update to report false")
	}

	reloaded, err = repo.GetSessionByID(ctx, session.ID)
	if err != nil {
		t.Fatalf("reload locked session failed: %v", err)
	}
	if reloaded == nil || reloaded.Name != "用户标题" || !reloaded.IsTitleLocked {
		t.Fatalf("unexpected locked session state: %+v", reloaded)
	}
}

func TestUpdateSessionTitle_LocksAnUnchangedInitialTitle(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_sessions_lock_initial_title"))
	ctx := t.Context()
	session, err := repo.CreateSession(ctx, "New Chat")
	if err != nil {
		t.Fatal(err)
	}
	if updated, err := repo.UpdateSessionTitle(ctx, session.ID, session.Name); err != nil || !updated {
		t.Fatalf("locking initial title: updated=%v, err=%v", updated, err)
	}
	got, err := repo.GetSessionByID(ctx, session.ID)
	if err != nil || got.Name != "New Chat" || !got.IsTitleLocked {
		t.Fatalf("unexpected locked session: %+v, %v", got, err)
	}
}

func TestUpdateProvisionalSessionTitle(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_sessions_provisional_title"))
	ctx := t.Context()
	session, err := repo.CreateSession(ctx, "New Chat")
	if err != nil {
		t.Fatal(err)
	}
	previousUpdate := time.Unix(1, 0)
	if err := repo.db.Model(session).UpdateColumn("updated_at", previousUpdate).Error; err != nil {
		t.Fatal(err)
	}
	if updated, err := repo.UpdateProvisionalSessionTitle(ctx, session.ID, "临时标题"); err != nil || !updated {
		t.Fatalf("setting provisional title: updated=%v, err=%v", updated, err)
	}
	got, err := repo.GetSessionByID(ctx, session.ID)
	if err != nil || got.Name != "临时标题" || got.IsTitleLocked || !got.UpdatedAt.After(previousUpdate) {
		t.Fatalf("unexpected provisional title: %+v, %v", got, err)
	}
	if updated, err := repo.UpdateSessionTitle(ctx, session.ID, "AI 标题"); err != nil || !updated {
		t.Fatalf("upgrading provisional title: updated=%v, err=%v", updated, err)
	}
	got, err = repo.GetSessionByID(ctx, session.ID)
	if err != nil || got.Name != "AI 标题" || !got.IsTitleLocked {
		t.Fatalf("unexpected upgraded title: %+v, %v", got, err)
	}

	renamed, err := repo.CreateSession(ctx, "New Chat")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.RenameSessionByUser(ctx, renamed.ID, "用户标题"); err != nil {
		t.Fatal(err)
	}
	if updated, err := repo.UpdateProvisionalSessionTitle(ctx, renamed.ID, "另一临时标题"); err != nil || updated {
		t.Fatalf("setting provisional title on a renamed session: updated=%v, err=%v", updated, err)
	}
	got, err = repo.GetSessionByID(ctx, renamed.ID)
	if err != nil || got.Name != "用户标题" || !got.IsTitleLocked {
		t.Fatalf("unexpected renamed title: %+v, %v", got, err)
	}
}

func TestDeleteSession_DeletesSessionAndRelatedRecords(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_sessions_delete_ok"))
	sessionID := uuid.NewString()

	if _, err := repo.CreateSessionWithID(context.Background(), sessionID, "to-delete"); err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	if err := repo.db.Create(&domain.PlatformSession{SessionID: sessionID, Conversation: "test-platform", Active: true}).Error; err != nil {
		t.Fatalf("create platform binding: %v", err)
	}
	if err := repo.db.Create(&domain.Message{
		ID:        uuid.NewString(),
		SessionID: sessionID,
		Role:      "user",
		Content:   "hello",
		CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("create message failed: %v", err)
	}
	if err := repo.db.Create(&domain.ToolCallRecord{
		ID:               uuid.NewString(),
		SessionID:        sessionID,
		RequestID:        uuid.NewString(),
		ToolCallID:       "call-1",
		ToolName:         "shell",
		Command:          "echo",
		ParamsJSON:       "{}",
		Status:           "done",
		RequiresApproval: false,
		StartedAt:        time.Now(),
	}).Error; err != nil {
		t.Fatalf("create tool call failed: %v", err)
	}

	if err := repo.DeleteSession(context.Background(), sessionID); err != nil {
		t.Fatalf("delete session failed: %v", err)
	}

	var sessionCount int64
	if err := repo.db.Model(&domain.Session{}).Where("id = ?", sessionID).Count(&sessionCount).Error; err != nil {
		t.Fatalf("count session failed: %v", err)
	}
	if sessionCount != 0 {
		t.Fatalf("expected session deleted, count=%d", sessionCount)
	}

	var messageCount int64
	if err := repo.db.Model(&domain.Message{}).Where("session_id = ?", sessionID).Count(&messageCount).Error; err != nil {
		t.Fatalf("count message failed: %v", err)
	}
	if messageCount != 0 {
		t.Fatalf("expected messages deleted, count=%d", messageCount)
	}

	var toolCallCount int64
	if err := repo.db.Model(&domain.ToolCallRecord{}).Where("session_id = ?", sessionID).Count(&toolCallCount).Error; err != nil {
		t.Fatalf("count tool calls failed: %v", err)
	}
	if toolCallCount != 0 {
		t.Fatalf("expected tool calls deleted, count=%d", toolCallCount)
	}
	var platformCount int64
	if err := repo.db.Model(&domain.PlatformSession{}).Where("session_id = ?", sessionID).Count(&platformCount).Error; err != nil || platformCount != 0 {
		t.Fatalf("expected platform binding deleted, count=%d, error=%v", platformCount, err)
	}
}

func TestDeleteSession_RollsBackWhenToolCallDeleteFails(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_sessions_delete_rollback"))
	sessionID := uuid.NewString()

	if _, err := repo.CreateSessionWithID(context.Background(), sessionID, "rollback-case"); err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	if err := repo.db.Create(&domain.PlatformSession{SessionID: sessionID, Conversation: "test-platform", Active: true}).Error; err != nil {
		t.Fatalf("create platform binding: %v", err)
	}
	if err := repo.db.Create(&domain.Message{
		ID:        uuid.NewString(),
		SessionID: sessionID,
		Role:      "user",
		Content:   "persist me",
		CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("create message failed: %v", err)
	}
	if err := repo.db.Create(&domain.ToolCallRecord{
		ID:               uuid.NewString(),
		SessionID:        sessionID,
		RequestID:        uuid.NewString(),
		ToolCallID:       "call-rollback",
		ToolName:         "shell",
		Command:          "echo",
		ParamsJSON:       "{}",
		Status:           "done",
		RequiresApproval: false,
		StartedAt:        time.Now(),
	}).Error; err != nil {
		t.Fatalf("create tool call failed: %v", err)
	}

	if err := repo.db.Exec(`
CREATE TRIGGER block_tool_call_delete
BEFORE DELETE ON tool_call_records
BEGIN
  SELECT RAISE(ABORT, 'blocked for rollback test');
END;
`).Error; err != nil {
		t.Fatalf("create trigger failed: %v", err)
	}

	if err := repo.DeleteSession(context.Background(), sessionID); err == nil {
		t.Fatal("expected delete session to fail when tool call delete is blocked")
	}

	var sessionCount int64
	if err := repo.db.Model(&domain.Session{}).Where("id = ?", sessionID).Count(&sessionCount).Error; err != nil {
		t.Fatalf("count session failed: %v", err)
	}
	if sessionCount != 1 {
		t.Fatalf("expected session rollback to keep row, count=%d", sessionCount)
	}
	var platformCount int64
	if err := repo.db.Model(&domain.PlatformSession{}).Where("session_id = ?", sessionID).Count(&platformCount).Error; err != nil || platformCount != 1 {
		t.Fatalf("expected platform binding rollback, count=%d, error=%v", platformCount, err)
	}

	var messageCount int64
	if err := repo.db.Model(&domain.Message{}).Where("session_id = ?", sessionID).Count(&messageCount).Error; err != nil {
		t.Fatalf("count message failed: %v", err)
	}
	if messageCount != 1 {
		t.Fatalf("expected message rollback to keep row, count=%d", messageCount)
	}
}

func TestMigrateScheduledRunContextsPreservesSourceChats(t *testing.T) {
	db := NewSQLiteDBTest(t, "task_context_migration")
	repo := New(db)
	ctx := context.Background()
	for _, id := range []string{"source", "execution", "other-source", "chat"} {
		if _, err := repo.CreateSessionWithID(ctx, id, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, task := range []domain.ScheduledTask{{ID: "task", SessionID: "source"}, {ID: "other-task", SessionID: "other-source"}} {
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"source", "execution", "other-source"} {
		run := domain.ScheduledTaskRun{ID: uuid.NewString(), TaskID: "task", SessionID: id, RequestID: uuid.NewString(), Status: domain.ScheduledTaskRunStatusOK, Answer: "kept", StartedAt: time.Now().Add(time.Duration(i) * time.Second)}
		if err := db.Create(&run).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := migrateScheduledRunContexts(db); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"source", "execution", "other-source", "chat"} {
		session, err := repo.GetSessionByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		expected := domain.SessionKindChat
		if id == "execution" {
			expected = domain.SessionKindTaskRun
		}
		if session.Kind != expected {
			t.Fatalf("%s: kind %s", id, session.Kind)
		}
	}
	var count int64
	if err := db.Model(&domain.ScheduledTaskRun{}).Where("answer = ?", "kept").Count(&count).Error; err != nil || count != 3 {
		t.Fatalf("records lost: %d, %v", count, err)
	}
}
