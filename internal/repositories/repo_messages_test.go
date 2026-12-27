package repositories

import (
	"context"
	"errors"
	"fmt"
	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
	"testing"
	"time"
)

func TestAddMessageWithInput_PersistsFlagsAndAttachments(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_test"))
	session, err := repo.CreateSession(context.Background(), "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	_, err = repo.AddMessageWithInput(context.Background(), domain.AddMessageInput{
		SessionID:         session.ID,
		Role:              "assistant",
		Content:           "",
		IsInterrupted:     true,
		IsStopPlaceholder: true,
		Attachments: []domain.MessageAttachment{
			{
				ID:        "att1",
				Name:      "a.txt",
				Ext:       "TXT",
				SizeBytes: 12,
				MimeType:  "text/plain",
				IconType:  "text",
			},
		},
	})
	if err != nil {
		t.Fatalf("add message failed: %v", err)
	}

	items, _, listErr := repo.ListSessionMessagesPage(context.Background(), session.ID, 100, nil, nil, nil, nil)
	if listErr != nil {
		t.Fatalf("list messages failed: %v", listErr)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 message, got %d", len(items))
	}
	got := items[0]
	if !got.IsInterrupted || !got.IsStopPlaceholder {
		t.Fatalf("expected interrupted stop-placeholder flags true, got interrupted=%v stop=%v", got.IsInterrupted, got.IsStopPlaceholder)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Name != "a.txt" {
		t.Fatalf("unexpected attachments payload: %+v", got.Attachments)
	}
}

func TestAddMessageWithInput_PersistsTokenUsage(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_usage_test"))
	session, err := repo.CreateSession(context.Background(), "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	_, err = repo.AddMessageWithInput(context.Background(), domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "answer",
		TokenUsage: &domain.TokenUsage{
			InputTokens:              100,
			OutputTokens:             20,
			CacheCreationInputTokens: 3,
			CacheReadInputTokens:     4,
		},
	})
	if err != nil {
		t.Fatalf("add message failed: %v", err)
	}

	items, _, listErr := repo.ListSessionMessagesPage(context.Background(), session.ID, 100, nil, nil, nil, nil)
	if listErr != nil {
		t.Fatalf("list messages failed: %v", listErr)
	}
	if len(items) != 1 || items[0].TokenUsage == nil {
		t.Fatalf("expected token usage to round-trip, got %+v", items)
	}
	if got := items[0].TokenUsage; got.InputTokens != 100 || got.OutputTokens != 20 || got.CacheCreationInputTokens != 3 || got.CacheReadInputTokens != 4 {
		t.Fatalf("unexpected token usage: %+v", got)
	}
}

func TestListSessionMessagesPage_HasMoreWithLimitPlusOne(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_pagination_test"))
	session, err := repo.CreateSession(context.Background(), "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	for i := 0; i < 3; i++ {
		if _, err := repo.AddMessageWithInput(context.Background(), domain.AddMessageInput{
			SessionID: session.ID,
			Role:      "user",
			Content:   "m",
		}); err != nil {
			t.Fatalf("add message failed: %v", err)
		}
		time.Sleep(1 * time.Millisecond)
	}

	page, hasMore, err := repo.ListSessionMessagesPage(context.Background(), session.ID, 2, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("list page failed: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(page))
	}
	if !hasMore {
		t.Fatal("expected hasMore=true when there are remaining messages")
	}
}

func TestListSessionMessagesPage_DefaultReturnsNewest(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_newest_test"))
	session, err := repo.CreateSession(context.Background(), "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	// Insert 3 messages with distinct content and small delay to ensure ordering.
	contents := []string{"oldest", "middle", "newest"}
	for _, c := range contents {
		if _, err := repo.AddMessageWithInput(context.Background(), domain.AddMessageInput{
			SessionID: session.ID,
			Role:      "user",
			Content:   c,
		}); err != nil {
			t.Fatalf("add message failed: %v", err)
		}
		time.Sleep(1 * time.Millisecond)
	}

	// Request limit=2 (default case, no cursor) — should return the 2 newest messages.
	page, hasMore, err := repo.ListSessionMessagesPage(context.Background(), session.ID, 2, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("list page failed: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(page))
	}
	if !hasMore {
		t.Fatal("expected hasMore=true")
	}
	// Must return the 2 newest messages in chronological order.
	if page[0].Content != "middle" || page[1].Content != "newest" {
		t.Fatalf("expected [middle, newest], got [%s, %s]", page[0].Content, page[1].Content)
	}
}

func TestListSessionMessagesPage_BeforeCursorReturnsNewestBeforeCursor(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_before_test"))
	session, err := repo.CreateSession(context.Background(), "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	// Insert 5 messages with distinct content.
	for i, c := range []string{"m0", "m1", "m2", "m3", "m4"} {
		if _, err := repo.AddMessageWithInput(context.Background(), domain.AddMessageInput{
			SessionID: session.ID,
			Role:      "user",
			Content:   c,
		}); err != nil {
			t.Fatalf("add message %d failed: %v", i, err)
		}
		time.Sleep(1 * time.Millisecond)
	}

	// Get m3's cursor (4th message, 0-indexed).
	all, _, err := repo.ListSessionMessagesPage(context.Background(), session.ID, 100, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("list all failed: %v", err)
	}
	m3 := all[3]

	// Request 2 messages before m3 — should return [m1, m2] (the 2 newest before the cursor).
	before := m3.CreatedAt
	beforeSeq := m3.Seq
	page, hasMore, err := repo.ListSessionMessagesPage(context.Background(), session.ID, 2, &before, &beforeSeq, nil, nil)
	if err != nil {
		t.Fatalf("list page failed: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(page))
	}
	if !hasMore {
		t.Fatal("expected hasMore=true (m0 exists before m1)")
	}
	if page[0].Content != "m1" || page[1].Content != "m2" {
		t.Fatalf("expected [m1, m2], got [%s, %s]", page[0].Content, page[1].Content)
	}
}

func TestAddMessageWithInput_AssignsIncreasingSeq(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_seq_test"))
	session, err := repo.CreateSession(context.Background(), "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}

	first, err := repo.AddMessageWithInput(context.Background(), domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "user",
		Content:   "a",
	})
	if err != nil {
		t.Fatalf("add first message failed: %v", err)
	}
	second, err := repo.AddMessageWithInput(context.Background(), domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "b",
	})
	if err != nil {
		t.Fatalf("add second message failed: %v", err)
	}
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("unexpected seq values: first=%d second=%d", first.Seq, second.Seq)
	}
}

func TestAddMessageWithInput_UsesProvidedCreatedAt(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_created_at_test"))
	session, err := repo.CreateSession(context.Background(), "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	createdAt := time.Date(2026, 4, 29, 1, 2, 3, 456000000, time.UTC)

	message, err := repo.AddMessageWithInput(context.Background(), domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "user",
		Content:   "hello",
		CreatedAt: createdAt,
	})
	if err != nil {
		t.Fatalf("add message failed: %v", err)
	}

	if !message.CreatedAt.Equal(createdAt) {
		t.Fatalf("expected createdAt %s, got %s", createdAt, message.CreatedAt)
	}
}

func TestUpdateUserMessageAndPruneAfter_UpdatesLatestUserAndDeletesTail(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_edit_prune_test"))
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	user, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "user", Content: "old"})
	if err != nil {
		t.Fatalf("add user failed: %v", err)
	}
	assistant, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "assistant", Content: "answer"})
	if err != nil {
		t.Fatalf("add assistant failed: %v", err)
	}
	if err := repo.UpsertToolCallStart(ctx, domain.ToolCallStartRecordInput{
		SessionID:  session.ID,
		RequestID:  "req-1",
		ToolCallID: "tool-1",
		ToolName:   "exec",
		Command:    "exec",
		Status:     "completed",
		StartedAt:  time.Now(),
	}); err != nil {
		t.Fatalf("upsert tool failed: %v", err)
	}
	if err := repo.BindToolCallsToAssistantMessage(ctx, session.ID, "req-1", assistant.ID); err != nil {
		t.Fatalf("bind tool failed: %v", err)
	}
	if err := repo.UpsertThinkingStart(ctx, domain.ThinkingStartRecordInput{
		SessionID:  session.ID,
		RequestID:  "req-1",
		ThinkingID: "think-1",
		StartedAt:  time.Now(),
	}); err != nil {
		t.Fatalf("start thinking failed: %v", err)
	}
	if err := repo.BindThinkingRecordsToAssistantMessage(ctx, session.ID, "req-1", assistant.ID); err != nil {
		t.Fatalf("bind thinking failed: %v", err)
	}
	if err := repo.UpsertSessionContextSummary(ctx, &domain.SessionContextSummary{
		SessionID:          session.ID,
		ModelConfigID:      "",
		Summary:            "old summary",
		SummarizedUntilSeq: assistant.Seq,
	}); err != nil {
		t.Fatalf("upsert context summary failed: %v", err)
	}

	updated, err := repo.UpdateUserMessageAndPruneAfter(ctx, session.ID, user.ID, "edited")
	if err != nil {
		t.Fatalf("edit prune failed: %v", err)
	}
	if updated.Content != "edited" || updated.ID != user.ID {
		t.Fatalf("unexpected updated message: %+v", updated)
	}
	if !updated.CreatedAt.After(user.CreatedAt) {
		t.Fatalf("expected edited user createdAt to advance from %s, got %s", user.CreatedAt, updated.CreatedAt)
	}
	messages, _, err := repo.ListSessionMessagesPage(ctx, session.ID, 10, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("list messages failed: %v", err)
	}
	if len(messages) != 1 || messages[0].ID != user.ID || messages[0].Content != "edited" {
		t.Fatalf("expected only edited user message, got %+v", messages)
	}
	if !messages[0].CreatedAt.Equal(updated.CreatedAt) {
		t.Fatalf("expected listed message createdAt %s, got %s", updated.CreatedAt, messages[0].CreatedAt)
	}
	toolRecords, err := repo.ListSessionToolCallRecordsByAssistantMessageIDs(ctx, session.ID, []string{assistant.ID})
	if err != nil {
		t.Fatalf("list tool records failed: %v", err)
	}
	if len(toolRecords) != 0 {
		t.Fatalf("expected pruned tool records, got %+v", toolRecords)
	}
	thinkingRecords, err := repo.ListSessionThinkingRecordsByAssistantMessageIDs(ctx, session.ID, []string{assistant.ID})
	if err != nil {
		t.Fatalf("list thinking records failed: %v", err)
	}
	if len(thinkingRecords) != 0 {
		t.Fatalf("expected pruned thinking records, got %+v", thinkingRecords)
	}
	if _, err := repo.GetSessionContextSummary(ctx, session.ID, ""); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("expected context summary deleted, got %v", err)
	}
}

func TestUpdateUserMessageAndPruneAfter_RejectsNonLatestUser(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_edit_non_latest_test"))
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	first, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "user", Content: "first"})
	if err != nil {
		t.Fatalf("add first failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "user", Content: "second"}); err != nil {
		t.Fatalf("add second failed: %v", err)
	}

	if _, err := repo.UpdateUserMessageAndPruneAfter(ctx, session.ID, first.ID, "edited"); err == nil {
		t.Fatal("expected editing non-latest user message to fail")
	}
	messages, _, err := repo.ListSessionMessagesPage(ctx, session.ID, 10, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("list messages failed: %v", err)
	}
	if len(messages) != 2 || messages[0].Content != "first" || messages[1].Content != "second" {
		t.Fatalf("messages changed after rejected edit: %+v", messages)
	}
}

func TestUpdateUserMessageAndPruneAfter_RejectsAssistantMessage(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_edit_assistant_test"))
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "s")
	if err != nil {
		t.Fatalf("create session failed: %v", err)
	}
	assistant, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "assistant", Content: "answer"})
	if err != nil {
		t.Fatalf("add assistant failed: %v", err)
	}

	if _, err := repo.UpdateUserMessageAndPruneAfter(ctx, session.ID, assistant.ID, "edited"); err == nil {
		t.Fatal("expected editing assistant message to fail")
	}
}

func addRollbackTestTurn(t *testing.T, repo *Repository, sessionID, label string) (user, assistant *domain.Message) {
	t.Helper()
	ctx := context.Background()
	user, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: sessionID, Role: "user", Content: "prompt " + label})
	if err != nil {
		t.Fatal(err)
	}
	assistant, err = repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: sessionID, Role: "assistant", Content: "answer " + label})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []any{
		&domain.ToolCallRecord{ID: "tool-" + label, SessionID: sessionID, RequestID: label, AssistantMessageID: &assistant.ID},
		&domain.ThinkingRecord{ID: "think-" + label, SessionID: sessionID, RequestID: label, AssistantMessageID: &assistant.ID},
		&domain.TeamRun{ID: "team-" + label, SessionID: sessionID, RequestID: label, AssistantMessageID: &assistant.ID},
		&domain.TeamMemberRun{ID: "member-" + label, TeamRunID: "team-" + label},
	} {
		if err := repo.db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	return user, assistant
}

func assertRollbackTestArtifacts(t *testing.T, repo *Repository, label string, want int64) {
	t.Helper()
	for _, record := range []struct {
		model any
		id    string
	}{
		{&domain.ToolCallRecord{}, "tool-" + label},
		{&domain.ThinkingRecord{}, "think-" + label},
		{&domain.TeamRun{}, "team-" + label},
		{&domain.TeamMemberRun{}, "member-" + label},
	} {
		var count int64
		if err := repo.db.Model(record.model).Where("id = ?", record.id).Count(&count).Error; err != nil || count != want {
			t.Fatalf("%s: count = %d, want %d, error = %v", record.id, count, want, err)
		}
	}
}

func TestRollbackFromUserMessage_DeletesTargetAndTail(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_rollback"))
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "rollback")
	if err != nil {
		t.Fatal(err)
	}
	first, earlierReply := addRollbackTestTurn(t, repo, session.ID, "earlier")
	target, tail := addRollbackTestTurn(t, repo, session.ID, "tail")
	var checkpointSourceID int64
	for _, msg := range []*domain.Message{first, earlierReply, target, tail} {
		record := domain.ContextEntry{ScopeID: session.ID, MessageSeq: msg.Seq, SourceMessageID: msg.ID, Payload: "{}"}
		if err := repo.db.Create(&record).Error; err != nil {
			t.Fatal(err)
		}
		if msg == earlierReply {
			checkpointSourceID = record.ID
		}
	}
	checkpoint := domain.ContextCheckpoint{ID: "early", ScopeID: session.ID, Status: "committed", Active: true, SourceIDs: fmt.Sprintf("[%d]", checkpointSourceID)}
	if err := repo.db.Create(&checkpoint).Error; err != nil {
		t.Fatal(err)
	}
	failed := domain.ContextCheckpoint{ID: "checkpoint", ScopeID: session.ID, Status: "failed", SourceIDs: "[]", UpdatedAt: checkpoint.UpdatedAt.Add(time.Second)}
	if err := repo.db.Create(&failed).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertSessionContextSummary(ctx, &domain.SessionContextSummary{SessionID: session.ID, Summary: "summary", SummarizedUntilSeq: tail.Seq}); err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Model(&domain.ContextHead{}).Where("scope_id = ?", session.ID).Updates(map[string]any{
		"frozen_prefix_json": "prefix", "prefix_meta_json": "meta", "cache_state_json": "cache",
		"pinned_tools_json": "pinned", "last_tools_json": "tools", "tool_stubs_json": "stubs",
	}).Error; err != nil {
		t.Fatal(err)
	}
	beforeHead, err := repo.GetContextHead(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	oldUpdate := time.Now().Add(-time.Hour)
	if err := repo.db.Model(session).UpdateColumns(map[string]any{
		"updated_at": oldUpdate, "acp_agent_id": "agent", "acp_remote_session_id": "old-remote",
	}).Error; err != nil {
		t.Fatal(err)
	}

	rolledBack, err := repo.RollbackFromUserMessage(ctx, session.ID, target.ID)
	if err != nil || rolledBack.ID != target.ID || rolledBack.Content != target.Content || rolledBack.Seq != target.Seq {
		t.Fatalf("rollback returned %+v, err = %v", rolledBack, err)
	}
	messages, err := repo.ListAllSessionMessages(ctx, session.ID, 0)
	if err != nil || len(messages) != 2 || messages[0].ID != first.ID || messages[1].ID != earlierReply.ID {
		t.Fatalf("remaining history = %+v, err = %v", messages, err)
	}
	assertRollbackTestArtifacts(t, repo, "earlier", 1)
	assertRollbackTestArtifacts(t, repo, "tail", 0)
	if _, err := repo.GetSessionContextSummary(ctx, session.ID, ""); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("summary lookup error = %v", err)
	}
	snapshot, err := repo.GetContextSnapshot(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Entries) != 2 || snapshot.Entries[0].SourceMessageID != first.ID || snapshot.Entries[1].SourceMessageID != earlierReply.ID {
		t.Fatalf("remaining context entries = %+v", snapshot.Entries)
	}
	if len(snapshot.Checkpoints) != 1 || snapshot.Checkpoints[0].ID != checkpoint.ID || snapshot.CompactedUntilSeq != earlierReply.Seq {
		t.Fatalf("checkpoint after rollback = %+v, boundary = %d", snapshot.Checkpoints, snapshot.CompactedUntilSeq)
	}
	if snapshot.LastAttempt == nil || snapshot.LastAttempt.Active || snapshot.LastAttempt.Status != "failed" {
		t.Fatalf("checkpoints after rollback = %+v, last attempt = %+v", snapshot.Checkpoints, snapshot.LastAttempt)
	}
	head := snapshot.Head
	if head.HistoryRevision != beforeHead.HistoryRevision+1 || head.ProjectionRevision != beforeHead.ProjectionRevision+1 ||
		head.FrozenPrefixJSON != "" || head.PrefixMetaJSON != "" || head.CacheStateJSON != "" ||
		head.PinnedToolsJSON != "" || head.LastToolsJSON != "" || head.ToolStubsJSON != "" {
		t.Fatalf("context head after rollback = %+v", head)
	}
	updated, err := repo.GetSessionByID(ctx, session.ID)
	if err != nil || !updated.UpdatedAt.After(oldUpdate) || updated.ACPRemoteSessionID != "" || updated.ACPAgentID == nil || *updated.ACPAgentID != "agent" {
		t.Fatalf("session after rollback = %+v, err = %v", updated, err)
	}
}

func TestRollbackFromUserMessage_EarlierUserMessageDeletesAllFollowingTurns(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_rollback_earlier"))
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "rollback")
	if err != nil {
		t.Fatal(err)
	}
	target, _ := addRollbackTestTurn(t, repo, session.ID, "target")
	addRollbackTestTurn(t, repo, session.ID, "later")
	other, err := repo.CreateSession(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	addRollbackTestTurn(t, repo, other.ID, "other")

	if _, err := repo.RollbackFromUserMessage(ctx, session.ID, target.ID); err != nil {
		t.Fatal(err)
	}
	messages, err := repo.ListAllSessionMessages(ctx, session.ID, 0)
	if err != nil || len(messages) != 0 {
		t.Fatalf("expected empty history, got %+v, err = %v", messages, err)
	}
	assertRollbackTestArtifacts(t, repo, "target", 0)
	assertRollbackTestArtifacts(t, repo, "later", 0)
	assertRollbackTestArtifacts(t, repo, "other", 1)
}

func TestRollbackFromUserMessage_RejectsAssistantAndMissing(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "repo_messages_rollback_reject"))
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "rollback")
	if err != nil {
		t.Fatal(err)
	}
	user, assistant := addRollbackTestTurn(t, repo, session.ID, "kept")
	if _, err := repo.RollbackFromUserMessage(ctx, session.ID, assistant.ID); !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatalf("assistant rollback error = %v", err)
	}
	if _, err := repo.RollbackFromUserMessage(ctx, session.ID, "missing"); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("missing message rollback error = %v", err)
	}
	if _, err := repo.RollbackFromUserMessage(ctx, "other-session", user.ID); !errors.Is(err, apperrors.ErrNotFound) {
		t.Fatalf("cross-session rollback error = %v", err)
	}
	messages, err := repo.ListAllSessionMessages(ctx, session.ID, 0)
	if err != nil || len(messages) != 2 {
		t.Fatalf("rejected rollbacks left messages = %+v, err = %v", messages, err)
	}
	assertRollbackTestArtifacts(t, repo, "kept", 1)
}
