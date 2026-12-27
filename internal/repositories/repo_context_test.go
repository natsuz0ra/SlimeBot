package repositories

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"
	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
)

func TestCheckpointTransactionRollsBackHeadAndReplacement(t *testing.T) {
	db := NewSQLiteDBTest(t, "checkpoint_rollback")
	repo := New(db)
	ctx := context.Background()
	head := domain.ContextHead{ScopeID: "scope", HistoryRevision: 7, ProjectionRevision: 2}
	old := domain.ContextCheckpoint{ID: "old", ScopeID: "scope", SourceIDs: "[1]", Status: "committed", Active: true}
	newCP := domain.ContextCheckpoint{ID: "new", ScopeID: "scope", SourceIDs: "[1,2]", Status: "pending", HistoryRevision: 7, ProjectionRevision: 2, Summary: "validated summary"}
	for _, value := range []any{&head, &old, &newCP} {
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("simulated checkpoint disk write failure")
	if err := db.Callback().Update().Before("gorm:update").Register("test:checkpoint_write_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "context_checkpoints" {
			if values, ok := tx.Statement.Dest.(map[string]any); ok && values["status"] == "committed" {
				tx.AddError(failure)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.CommitContextCheckpoint(ctx, &newCP, []string{old.ID}); !errors.Is(err, failure) {
		t.Fatalf("commit error lost: %v", err)
	}
	snapshot, err := repo.GetContextSnapshot(ctx, "scope")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Head.ProjectionRevision != 2 || snapshot.Head.HistoryRevision != 7 || len(snapshot.Checkpoints) != 1 || snapshot.Checkpoints[0].ID != old.ID || snapshot.CompactedUntilSeq != 0 {
		t.Fatalf("failed commit changed active projection: %+v", snapshot)
	}
	if err := repo.FinishContextAttempt(ctx, newCP.ID, "failed", "storage failure"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteSession(ctx, "scope"); err != nil {
		t.Fatal(err)
	}
	for _, model := range []any{&domain.ContextHead{}, &domain.ContextCheckpoint{}, &domain.ContextEntry{}} {
		var count int64
		if err := db.Model(model).Where("scope_id = ?", "scope").Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("session delete left context state: %T count=%d err=%v", model, count, err)
		}
	}
}

func TestInvalidateContextPreservesCheckpointsBeforeTruncation(t *testing.T) {
	db := NewSQLiteDBTest(t, "checkpoint_truncation")
	repo := New(db)
	ctx := context.Background()
	const scope = "scope"
	entries := []domain.ContextEntry{
		{ID: 20, ScopeID: scope, MessageSeq: 1, Payload: "{}"},
		{ID: 30, ScopeID: scope, MessageSeq: 2, Payload: "{}"},
		{ID: 40, ScopeID: scope, MessageSeq: 3, Payload: "{}"},
		{ID: 10, ScopeID: "other", MessageSeq: 3, Payload: "{}"},
	}
	if err := db.Create(&entries).Error; err != nil {
		t.Fatal(err)
	}
	checkpoints := []domain.ContextCheckpoint{
		{ID: "early", ScopeID: scope, SourceIDs: "[20]", Status: "committed", Active: true},
		{ID: "obsolete-parent", ScopeID: scope, SourceIDs: "[30]", Status: "superseded"},
		{ID: "obsolete-child", ScopeID: scope, SourceIDs: "[20]", ParentIDs: `["obsolete-parent"]`, Status: "superseded"},
		{ID: "descendant", ScopeID: scope, SourceIDs: "[20]", ParentIDs: `["obsolete-child"]`, Status: "committed", Active: true},
		{ID: "direct", ScopeID: scope, SourceIDs: "[40]", Status: "committed", Active: true},
		{ID: "failed", ScopeID: scope, SourceIDs: "[40]", Status: "failed"},
		{ID: "other-scope", ScopeID: "other", SourceIDs: "[10]", Status: "committed", Active: true},
	}
	if err := db.Create(&checkpoints).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Transaction(func(tx *gorm.DB) error { return invalidateContext(tx, scope, 2) }); err != nil {
		t.Fatal(err)
	}
	snapshot, err := repo.GetContextSnapshot(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Checkpoints) != 1 || snapshot.Checkpoints[0].ID != "early" || len(snapshot.Entries) != 1 || snapshot.Entries[0].ID != 20 || snapshot.CompactedUntilSeq != 1 {
		t.Fatalf("unexpected projection after truncation: %+v", snapshot)
	}
	for id, status := range map[string]string{"descendant": "superseded", "direct": "superseded", "failed": "failed", "other-scope": "committed"} {
		var checkpoint domain.ContextCheckpoint
		if err := db.Where("id = ?", id).Take(&checkpoint).Error; err != nil {
			t.Fatal(err)
		}
		if checkpoint.Status != status || checkpoint.Active != (id == "other-scope") {
			t.Fatalf("%s: status=%s active=%v", id, checkpoint.Status, checkpoint.Active)
		}
	}
}

func TestActiveContextCompactedUntilSeqUsesOnlyCommittedActiveSourcesInScope(t *testing.T) {
	db := NewSQLiteDBTest(t, "checkpoint_boundary")
	repo := New(db)
	ctx := context.Background()
	entries := []domain.ContextEntry{
		{ID: 10, ScopeID: "session", MessageSeq: 8, Payload: "{}"},
		{ID: 20, ScopeID: "session", MessageSeq: 4, Payload: "{}"},
		{ID: 30, ScopeID: "session", MessageSeq: 12, Payload: "{}"},
		{ID: 40, ScopeID: "other", MessageSeq: 19, Payload: "{}"},
	}
	if err := db.Create(&entries).Error; err != nil {
		t.Fatal(err)
	}
	checkpoints := []domain.ContextCheckpoint{
		{ID: "active-later", ScopeID: "session", SourceIDs: "[10,40,99]", Status: "committed", Active: true},
		{ID: "active-earlier", ScopeID: "session", SourceIDs: "[20]", Status: "committed", Active: true},
		{ID: "inactive", ScopeID: "session", SourceIDs: "[30]", Status: "committed"},
		{ID: "pending", ScopeID: "session", SourceIDs: "[30]", Status: "pending", Active: true},
		{ID: "missing", ScopeID: "other", SourceIDs: "[10,99]", Status: "committed", Active: true},
	}
	if err := db.Create(&checkpoints).Error; err != nil {
		t.Fatal(err)
	}
	for scope, want := range map[string]int64{"session": 8, "other": 0, "unknown": 0} {
		actual, err := repo.ActiveContextCompactedUntilSeq(ctx, scope)
		if err != nil || actual != want {
			t.Fatalf("scope %s: boundary=%d, want %d, err=%v", scope, actual, want, err)
		}
	}
}

func TestUserMessageEditsOnlyRejectCoveredMessages(t *testing.T) {
	db := NewSQLiteDBTest(t, "compacted_rollback")
	repo := New(db)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "compacted")
	if err != nil {
		t.Fatal(err)
	}
	user, _ := addRollbackTestTurn(t, repo, session.ID, "original")
	source := domain.ContextEntry{ScopeID: session.ID, MessageSeq: user.Seq, SourceMessageID: user.ID, Payload: "{}"}
	if err := db.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	checkpoint := domain.ContextCheckpoint{ScopeID: session.ID, ID: "active", SourceIDs: fmt.Sprintf("[%d]", source.ID), Status: "committed", Active: true}
	if err := db.Create(&checkpoint).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RollbackFromUserMessage(ctx, session.ID, user.ID); !errors.Is(err, apperrors.ErrCompactedMessageEdit) {
		t.Fatalf("rollback error = %v", err)
	}
	if _, err := repo.UpdateUserMessageAndPruneAfter(ctx, session.ID, user.ID, "edited"); !errors.Is(err, apperrors.ErrCompactedMessageEdit) {
		t.Fatalf("edit error = %v", err)
	}
	messages, err := repo.ListAllSessionMessages(ctx, session.ID, -1)
	if err != nil || len(messages) != 2 || messages[0].ID != user.ID {
		t.Fatalf("rejected rollback changed history: %+v, err = %v", messages, err)
	}

	recent, _ := addRollbackTestTurn(t, repo, session.ID, "recent")
	edited, err := repo.UpdateUserMessageAndPruneAfter(ctx, session.ID, recent.ID, "edited recent")
	if err != nil || edited.Content != "edited recent" {
		t.Fatalf("edit after boundary: message=%+v err=%v", edited, err)
	}
	snapshot, err := repo.GetContextSnapshot(ctx, session.ID)
	if err != nil || snapshot.CompactedUntilSeq != user.Seq || len(snapshot.Checkpoints) != 1 || snapshot.Checkpoints[0].ID != checkpoint.ID {
		t.Fatalf("edit after boundary changed compacted projection: %+v, err=%v", snapshot, err)
	}
}
