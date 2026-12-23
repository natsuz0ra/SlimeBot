package repositories

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
)

func TestListSearchableSessionsFiltersAndPreviews(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "searchable_sessions"))
	ctx := t.Context()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for i, id := range []string{"chat", "old", "other-dir", "current", "excluded", "subagent", "deleted", "task"} {
		session := domain.Session{ID: id, Name: id, WorkingDirectory: `G:\work\repo_100%`, UpdatedAt: now.Add(time.Duration(i) * time.Minute)}
		switch id {
		case "old":
			session.UpdatedAt = now.Add(-time.Hour)
		case "other-dir":
			session.WorkingDirectory = `G:\work\repoX100abc`
		case "subagent":
			session.Kind = domain.SessionKindSubagent
		case "deleted":
			session.DeletedAt = &now
		case "task":
			session.Kind = domain.SessionKindTaskRun
		}
		createSearchFixtureSession(t, repo, session)
	}
	createSearchFixtureMessages(t, repo, "chat", []domain.Message{
		{Role: "user", Content: "visible <!-- TOOL_CALL:hidden -->preview"},
		{Role: "assistant", Content: "<!-- THINKING:marker-only -->"},
		{Role: "tool", Content: "not a preview"},
		{Role: "assistant", Content: "stop placeholder", IsStopPlaceholder: true},
	})
	filters := domain.SessionSearchFilters{
		CurrentSessionID: "current", ExcludeSessionIDs: []string{"excluded"},
		WorkingDirectory: `work\repo_100%`, Since: &now,
	}
	page, err := repo.ListSearchableSessions(ctx, filters)
	if err != nil || len(page.Items) != 1 || page.Total != 1 || page.HasMore {
		t.Fatalf("browsing chats: %+v, %v", page, err)
	}
	got := page.Items[0]
	if got.SessionID != "chat" || got.Kind != domain.SessionKindChat ||
		got.WorkingDirectory != `G:\work\repo_100%` || got.Preview != "visible preview" ||
		got.MessageCount != 3 || !got.UpdatedAt.Equal(now) || got.CreatedAt.IsZero() {
		t.Fatalf("unexpected chat summary: %+v", got)
	}
	include := true
	filters.IncludeTaskRuns = &include
	filters.Limit = 1
	page, err = repo.ListSearchableSessions(ctx, filters)
	if err != nil || page.Total != 2 || !page.HasMore || len(page.Items) != 1 || page.Items[0].SessionID != "chat" {
		t.Fatalf("browsing with task runs: %+v, %v", page, err)
	}
	filters.Limit = 100
	page, err = repo.ListSearchableSessions(ctx, filters)
	if err != nil || len(page.Items) != 2 || page.Items[1].Kind != domain.SessionKindTaskRun || page.HasMore {
		t.Fatalf("task run should be browsable after chats: %+v, %v", page, err)
	}
}

func TestSearchSessionsRequiresVisibleTermsAndRanksChatFirst(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "session_search_discovery"))
	ctx := t.Context()
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	for i, session := range []domain.Session{
		{ID: "phrase", Name: "database"},
		{ID: "split", Name: "SQLite discussion"},
		{ID: "title", Name: "中文 SQLite"},
		{ID: "noise", Name: "SQLite internal markers"},
		{ID: "task", Kind: domain.SessionKindTaskRun, Name: "SQLite 中文"},
		{ID: "hidden", Kind: domain.SessionKindSubagent, Name: "SQLite 中文"},
		{ID: "deleted", Name: "SQLite 中文", DeletedAt: &now},
		{ID: "current", Name: "SQLite 中文"},
		{ID: "excluded", Name: "SQLite 中文"},
	} {
		session.UpdatedAt = now.Add(time.Duration(i) * time.Minute)
		createSearchFixtureSession(t, repo, session)
	}
	createSearchFixtureMessages(t, repo, "phrase", []domain.Message{
		{Role: "user", Content: strings.Repeat("问", 700)},
		{Role: "assistant", Content: strings.Repeat("甲", 700) + "sQLite<!-- THINKING:marker --> 中文" + strings.Repeat("乙", 700)},
		{Role: "assistant", Content: "中文 only"},
	})
	createSearchFixtureMessages(t, repo, "split", []domain.Message{
		{Role: "user", Content: "SQLite across the session"},
		{Role: "assistant", Content: "中文 details"},
	})
	createSearchFixtureMessages(t, repo, "noise", []domain.Message{
		{Role: "assistant", Content: "<!-- TOOL_CALL:中文 -->"},
		{Role: "tool", Content: "SQLite 中文"},
		{Role: "assistant", Content: "SQLite 中文", IsStopPlaceholder: true},
	})

	filters := domain.SessionSearchFilters{CurrentSessionID: "current", ExcludeSessionIDs: []string{"excluded"}, Since: &now}
	page, err := repo.SearchSessions(ctx, "SQLITE  中文", filters)
	if err != nil || page.Total != 4 || len(page.Items) != 4 || page.HasMore {
		t.Fatalf("search results: %+v, %v", page, err)
	}
	for i, id := range []string{"phrase", "title", "split", "task"} {
		if got := page.Items[i].SessionID; got != id {
			t.Fatalf("result %d = %s, want %s", i, got, id)
		}
	}
	best := page.Items[0]
	if best.Match == nil || best.Match.Seq != 2 || best.MatchSource != "message" || best.MessageCount != 3 ||
		!best.Match.Truncated || utf8.RuneCountInString(best.Match.Content) != 600 ||
		!strings.Contains(best.Match.Content, "sQLite 中文") || strings.Contains(best.Match.Content, "THINKING") ||
		!strings.HasPrefix(best.Match.Content, "…") || !strings.HasSuffix(best.Match.Content, "…") {
		t.Fatalf("discovery should center the best visible match: %+v", best.Match)
	}
	if best.Context == nil || best.Context.Seq != 1 || utf8.RuneCountInString(best.Context.Content) != 400 || !best.Context.Truncated {
		t.Fatalf("unexpected surrounding preview: %+v", best.Context)
	}
	if page.Items[1].MatchSource != "title" || page.Items[1].Match != nil || page.Items[2].Context != nil {
		t.Fatalf("unexpected title or context results: %+v", page.Items)
	}
	filters.Limit = 1
	page, err = repo.SearchSessions(ctx, "sqlITE 中文", filters)
	if err != nil || len(page.Items) != 1 || page.Items[0].SessionID != "phrase" || page.Total != 4 || !page.HasMore {
		t.Fatalf("limited discovery: %+v, %v", page, err)
	}
	filters.IncludeTaskRuns = new(bool)
	filters.Limit = 0
	page, err = repo.SearchSessions(ctx, "sqlITE 中文", filters)
	if err != nil || page.Total != 3 {
		t.Fatalf("exclude task runs: %+v, %v", page, err)
	}
}

func TestSessionSearchListLimitsAndExclusionCap(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "session_search_list_limits"))
	ctx := t.Context()
	filters := domain.SessionSearchFilters{}
	for i := range 25 {
		id := fmt.Sprintf("chat-%02d", i)
		createSearchFixtureSession(t, repo, domain.Session{ID: id, Name: "match"})
		filters.ExcludeSessionIDs = append(filters.ExcludeSessionIDs, id)
	}
	browse, err := repo.ListSearchableSessions(ctx, domain.SessionSearchFilters{})
	if err != nil || len(browse.Items) != 10 || browse.Total != 25 || !browse.HasMore {
		t.Fatalf("browse defaults: %+v, %v", browse, err)
	}
	search, err := repo.SearchSessions(ctx, "match", domain.SessionSearchFilters{})
	if err != nil || len(search.Items) != 5 || search.Total != 25 || !search.HasMore {
		t.Fatalf("search defaults: %+v, %v", search, err)
	}
	browse, err = repo.ListSearchableSessions(ctx, domain.SessionSearchFilters{Limit: 99})
	if err != nil || len(browse.Items) != 20 || !browse.HasMore {
		t.Fatalf("browse limit: %+v, %v", browse, err)
	}
	search, err = repo.SearchSessions(ctx, "match", domain.SessionSearchFilters{Limit: 99})
	if err != nil || len(search.Items) != 20 || !search.HasMore {
		t.Fatalf("search limit: %+v, %v", search, err)
	}
	search, err = repo.SearchSessions(ctx, "match", filters)
	if err != nil || len(search.Items) != 5 || search.Total != 5 ||
		!strings.HasPrefix(search.Items[0].SessionID, "chat-2") || search.HasMore {
		t.Fatalf("exclude only first 20 sessions: %+v, %v", search, err)
	}
}

func TestSessionSearchDirectReadsAndScroll(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "session_search_scoped"))
	ctx := t.Context()
	createSearchFixtureSession(t, repo, domain.Session{ID: "chat", Name: "chat"})
	var messages []domain.Message
	for i := range 55 {
		content := "English <!-- STEERING:metadata -->中文" + strings.Repeat("长", 4600)
		messages = append(messages, domain.Message{Role: "user", Seq: int64(i*2 + 1), Content: content})
	}
	messages = append(messages, domain.Message{Role: "tool", Seq: 2, Content: "English 中文"})
	createSearchFixtureMessages(t, repo, "chat", messages)

	search, err := repo.SearchSessionMessages(ctx, "chat", "ENGLISH 中文", 30)
	if err != nil || len(search.Items) != 20 || search.Total != 55 || !search.HasMore ||
		search.Items[0].Seq != 109 || !search.Items[0].Truncated ||
		utf8.RuneCountInString(search.Items[0].Content) != 600 ||
		!strings.HasPrefix(search.Items[0].Content, "English 中文") {
		t.Fatalf("search message count=%d total=%d more=%v err=%v", len(search.Items), search.Total, search.HasMore, err)
	}
	search, err = repo.SearchSessionMessages(ctx, "chat", "metadata", 0)
	if err != nil || len(search.Items) != 0 || search.Total != 0 {
		t.Fatalf("marker produced a hit: %+v, %v", search, err)
	}

	read, err := repo.ReadSessionMessages(ctx, "chat", 0, 0, false)
	if err != nil || len(read.Items) != 20 || read.Total != 55 || !read.HasMore || read.Items[0].Seq != 1 ||
		!read.Items[0].Truncated || utf8.RuneCountInString(read.Items[0].Content) != 2000 ||
		strings.Contains(read.Items[0].Content, "STEERING") {
		t.Fatalf("default read count=%d total=%d more=%v err=%v", len(read.Items), read.Total, read.HasMore, err)
	}
	read, err = repo.ReadSessionMessages(ctx, "chat", 1, 2, true)
	if err != nil || len(read.Items) != 2 || read.Items[0].Seq != 105 || read.Items[1].Seq != 107 || !read.HasMore {
		t.Fatalf("tail read count=%d total=%d more=%v err=%v", len(read.Items), read.Total, read.HasMore, err)
	}
	read, err = repo.ReadSessionMessages(ctx, "chat", 0, 100, false)
	if err != nil || len(read.Items) != 50 || !read.HasMore {
		t.Fatalf("read cap count=%d more=%v err=%v", len(read.Items), read.HasMore, err)
	}
	read, err = repo.ReadSessionMessages(ctx, "chat", 100, 10, false)
	if err != nil || len(read.Items) != 0 || read.Total != 55 || read.HasMore {
		t.Fatalf("past-end read: %+v, %v", read, err)
	}

	scroll, err := repo.ScrollSessionMessages(ctx, "chat", "", 61, 100)
	if err != nil || len(scroll.Items) != 21 || scroll.Total != 55 || !scroll.HasMore {
		t.Fatalf("scroll count=%d total=%d more=%v err=%v", len(scroll.Items), scroll.Total, scroll.HasMore, err)
	}
	for i, message := range scroll.Items {
		wantLimit := 1500
		if i == 10 {
			wantLimit = 4000
		}
		if message.Seq != int64(41+2*i) || message.Anchor != (i == 10) || !message.Truncated ||
			utf8.RuneCountInString(message.Content) != wantLimit || strings.Contains(message.Content, "STEERING") {
			t.Fatalf("unexpected scroll message at %d: seq=%d anchor=%v length=%d", i, message.Seq, message.Anchor, utf8.RuneCountInString(message.Content))
		}
	}
	scroll, err = repo.ScrollSessionMessages(ctx, "chat", messages[0].ID, 61, 0)
	if err != nil || len(scroll.Items) != 4 || !scroll.Items[0].Anchor || scroll.Items[3].Seq != 7 {
		t.Fatalf("edge scroll count=%d err=%v", len(scroll.Items), err)
	}
}

func TestSessionSearchDirectAccessHidesDeletedAndSubagentSessions(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "session_search_visibility"))
	ctx := t.Context()
	now := time.Now()
	for _, session := range []domain.Session{
		{ID: "hidden", Kind: domain.SessionKindSubagent, Name: "hidden"},
		{ID: "deleted", Name: "deleted", DeletedAt: &now},
		{ID: "visible", Name: "visible"},
	} {
		createSearchFixtureSession(t, repo, session)
		createSearchFixtureMessages(t, repo, session.ID, []domain.Message{{Role: "user", Content: "test"}})
	}
	for _, id := range []string{"hidden", "deleted", "missing"} {
		if _, err := repo.SearchSessionMessages(ctx, id, "test", 1); !errors.Is(err, apperrors.ErrNotFound) {
			t.Fatalf("search %s: %v", id, err)
		}
		if _, err := repo.ReadSessionMessages(ctx, id, 0, 1, false); !errors.Is(err, apperrors.ErrNotFound) {
			t.Fatalf("read %s: %v", id, err)
		}
		if _, err := repo.ScrollSessionMessages(ctx, id, "", 1, 1); !errors.Is(err, apperrors.ErrNotFound) {
			t.Fatalf("scroll %s: %v", id, err)
		}
	}
	if _, err := repo.ScrollSessionMessages(ctx, "visible", "hidden-1", 0, 1); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("scroll must scope anchor IDs to the requested session: %v", err)
	}
}

func createSearchFixtureSession(t *testing.T, repo *Repository, session domain.Session) {
	t.Helper()
	if err := repo.db.WithContext(t.Context()).Create(&session).Error; err != nil {
		t.Fatal(err)
	}
}

func createSearchFixtureMessages(t *testing.T, repo *Repository, sessionID string, messages []domain.Message) {
	t.Helper()
	for i := range messages {
		msg := &messages[i]
		msg.SessionID = sessionID
		if msg.Seq == 0 {
			msg.Seq = int64(i + 1)
		}
		msg.ID = fmt.Sprintf("%s-%d", sessionID, msg.Seq)
	}
	if err := repo.db.WithContext(t.Context()).Create(&messages).Error; err != nil {
		t.Fatal(err)
	}
}

func TestFindSessionContentCountsLiteralUnicodeMatchesInOrder(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "find_session_content"))
	createSearchFixtureSession(t, repo, domain.Session{ID: "search", Name: "Search"})
	createSearchFixtureSession(t, repo, domain.Session{ID: "elsewhere", Name: "Other"})
	createSearchFixtureMessages(t, repo, "search", []domain.Message{
		{Role: "user", Content: "Ä中.+ ä中.+"},
		{Role: "assistant", Content: "<!-- TOOL_CALL:Ä中.+ --> no match"},
		{Role: "assistant", Content: "Ä中.+", IsStopPlaceholder: true},
		{Role: "assistant", Content: strings.Repeat("前", 500) + "Ä中.+ 后"},
	})
	createSearchFixtureMessages(t, repo, "elsewhere", []domain.Message{{Role: "user", Content: "Ä中.+"}})
	result, err := repo.FindSessionContent(t.Context(), "search", " ä中.+ ")
	if err != nil || result.Total != 3 || len(result.Matches) != 2 {
		t.Fatalf("find content = %+v, %v", result, err)
	}
	first, last := result.Matches[0], result.Matches[1]
	if first.Seq >= last.Seq || first.MatchCount != 2 || last.MatchCount != 1 ||
		first.MessageID == "" || last.CreatedAt.IsZero() || !strings.Contains(last.Snippet, "Ä中.+") {
		t.Fatalf("unexpected message order or metadata: %+v", result.Matches)
	}
	if _, err := repo.FindSessionContent(t.Context(), "missing", "a"); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("missing session: %v", err)
	}
}
