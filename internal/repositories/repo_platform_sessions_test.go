package repositories

import (
	"errors"
	"testing"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
)

func TestFindActivePlatformSessionByRoute(t *testing.T) {
	db := NewSQLiteDBTest(t, "active_platform_route")
	repo := New(db)
	t.Cleanup(func() { _ = repo.Close() })
	ctx := t.Context()
	now := time.Now().UTC()
	const platform, chatID = "teams", "19:room@thread.tacv2"
	for index, route := range []struct {
		id, platform, configID, chatID, threadID string
		inactive, deleted                        bool
	}{
		{"root", platform, "bot", chatID, "", false, false},
		{"exact", platform, "bot", chatID, "topic", false, false},
		{"newer-bot", platform, "other-bot", chatID, "topic", false, false},
		{"inactive", platform, "bot", chatID, "topic", true, false},
		{"deleted", platform, "bot", chatID, "topic", false, true},
		{"other-chat", platform, "bot", "other-room", "topic", false, false},
		{"other-platform", "discord", "bot", chatID, "topic", false, false},
	} {
		session := domain.Session{ID: route.id, Name: route.id}
		if route.deleted {
			session.DeletedAt = &now
		}
		checkErr(t, db.Create(&session).Error)
		lastActive := now.Add(time.Duration(index) * time.Second)
		checkErr(t, db.Create(&domain.PlatformSession{
			SessionID: route.id, Conversation: route.id, Active: !route.inactive,
			Platform: route.platform, ConfigID: route.configID, ChatID: route.chatID, ThreadID: route.threadID, LastActiveAt: &lastActive,
		}).Error)
	}
	for _, route := range []struct{ configID, threadID, want string }{
		{"bot", "topic", "exact"},
		{"bot", "", "exact"},
		{"", "topic", "newer-bot"},
		{"", "", "newer-bot"},
		{"bot", "unknown-topic", ""},
		{"unknown-bot", "topic", ""},
	} {
		entry, err := repo.FindActivePlatformSessionByRoute(ctx, platform, route.configID, chatID, route.threadID)
		if route.want == "" {
			if !errors.Is(err, apperrors.ErrNotFound) {
				t.Fatalf("route %+v: got %+v, %v", route, entry, err)
			}
			continue
		}
		checkErr(t, err)
		checkEqual(t, route.want, entry.SessionID)
	}
	recent, err := repo.ListRecentPlatformChatsForConfig(ctx, platform, "bot", 10)
	checkErr(t, err)
	checkEqual(t, 2, len(recent))
	checkEqual(t, "other-room", recent[0].ChatID)
	checkEqual(t, chatID, recent[1].ChatID)
}
