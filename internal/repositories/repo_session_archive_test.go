package repositories

import (
	"context"
	"strings"
	"testing"

	"slimebot/internal/domain"
)

func TestSessionArchiveUnpinsAndSearchFiltersArchiveAndCodeBlocks(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "session_archive_search"))
	ctx := context.Background()

	active, err := repo.CreateSession(ctx, "Active Debug", "/repo/a")
	if err != nil {
		t.Fatal(err)
	}
	archived, err := repo.CreateSession(ctx, "Archived Notes", "/repo/b")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetSessionPinned(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetSessionArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}
	gotArchived, err := repo.GetSessionByID(ctx, archived.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !gotArchived.IsArchived || gotArchived.ArchivedAt == nil || gotArchived.IsPinned || gotArchived.PinnedAt != nil {
		t.Fatalf("expected archive to set archived_at and clear pin: %+v", gotArchived)
	}

	activeList, err := repo.ListSessions(ctx, 20, 0, "")
	if err != nil || len(activeList) != 1 || activeList[0].ID != active.ID {
		t.Fatalf("expected ListSessions to exclude archived sessions, got %+v err=%v", activeList, err)
	}
	archivedList, err := repo.ListArchivedSessions(ctx, 20, 0, "")
	if err != nil || len(archivedList) != 1 || archivedList[0].ID != archived.ID {
		t.Fatalf("expected ListArchivedSessions to return only archived sessions, got %+v err=%v", archivedList, err)
	}

	_, err = repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: active.ID,
		Role:      "assistant",
		Content:   "Outside text mentions WidgetFactory.\n```go\nfunc BuildSpecialToken() string { return \"ok\" }\n```",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: archived.ID,
		Role:      "user",
		Content:   "Legacy WidgetFactory question",
	})
	if err != nil {
		t.Fatal(err)
	}

	allHits, err := repo.SearchChatsWithFilter(ctx, "WidgetFactory", "all", "all", 20, 0)
	if err != nil || len(allHits) != 2 {
		t.Fatalf("expected 2 hits across active+archived, got %d err=%v", len(allHits), err)
	}
	activeOnly, err := repo.SearchChatsWithFilter(ctx, "WidgetFactory", "all", "active", 20, 0)
	if err != nil || len(activeOnly) != 1 || activeOnly[0].SessionID != active.ID {
		t.Fatalf("expected only active hit, got %+v err=%v", activeOnly, err)
	}
	archivedOnly, err := repo.SearchChatsWithFilter(ctx, "WidgetFactory", "all", "archived", 20, 0)
	if err != nil || len(archivedOnly) != 1 || archivedOnly[0].SessionID != archived.ID || !archivedOnly[0].IsArchived {
		t.Fatalf("expected only archived hit, got %+v err=%v", archivedOnly, err)
	}

	// Code scope matches inside fenced code blocks and excludes plain prose.
	codeHits, err := repo.SearchChatsWithFilter(ctx, "BuildSpecialToken", "code", "all", 20, 0)
	if err != nil || len(codeHits) != 1 || !strings.Contains(codeHits[0].Content, "BuildSpecialToken") {
		t.Fatalf("expected code block hit, got %+v err=%v", codeHits, err)
	}
	proseInCodeScope, err := repo.SearchChatsWithFilter(ctx, "WidgetFactory", "code", "all", 20, 0)
	if err != nil || len(proseInCodeScope) != 0 {
		t.Fatalf("prose outside code fence should not match code scope: %+v err=%v", proseInCodeScope, err)
	}
}
