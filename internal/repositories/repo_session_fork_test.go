package repositories

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"gorm.io/gorm"
	"slimebot/internal/apperrors"
	"slimebot/internal/domain"
	contextsvc "slimebot/internal/services/context"
)

func TestForkSessionCopiesHistoryAndContext(t *testing.T) {
	db := NewSQLiteDBTest(t, "session_fork")
	repo := New(db)
	t.Cleanup(func() { _ = repo.Close() })
	ctx := t.Context()
	createdAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	source := domain.Session{ID: "source", Name: "Source", WorkingDirectory: t.TempDir(), ACPAgentID: new("agent"),
		IsPinned: true, PinnedAt: &createdAt, ACPRemoteSessionID: "remote"}
	messages := []domain.Message{
		{ID: "question", SessionID: source.ID, Seq: 1, Role: "user", Content: "Question", CreatedAt: createdAt, AttachmentsJSON: `[{"id":"attachment"}]`},
		{ID: "reply", SessionID: source.ID, Seq: 2, Role: "assistant", RequestID: "request", Content: "Reply", CreatedAt: createdAt,
			IsInterrupted: true, IsStopPlaceholder: true, TokenUsageJSON: `{"inputTokens":12}`},
		{ID: "second-question", SessionID: source.ID, Seq: 3, Role: "user", Content: "Second question", CreatedAt: createdAt},
		{ID: "second-reply", SessionID: source.ID, Seq: 4, Role: "assistant", Content: "Second reply", CreatedAt: createdAt},
		{ID: "newest-question", SessionID: source.ID, Seq: 5, Role: "user", Content: "Newest question", CreatedAt: createdAt},
	}
	tool := domain.ToolCallRecord{ID: "tool", SessionID: source.ID, AssistantMessageID: &messages[1].ID, RequestID: "request", ToolCallID: "call",
		ToolName: "exec", Command: "run", ParentToolCallID: "parent", SubagentRunID: "subagent", Status: "completed",
		RequiresApproval: true, Output: "output", Error: "error", ParamsJSON: `{"limit":1}`, MetadataJSON: `{"step":1}`,
		StartedAt: createdAt, FinishedAt: &createdAt, CreatedAt: createdAt, UpdatedAt: createdAt}
	thinking := domain.ThinkingRecord{ID: "thinking", SessionID: source.ID, AssistantMessageID: &messages[1].ID, RequestID: "request",
		ThinkingID: "block", Status: "completed", Content: "reasoning", StartedAt: createdAt, FinishedAt: &createdAt,
		CreatedAt: createdAt, UpdatedAt: createdAt, DurationMs: 42}
	head := domain.ContextHead{
		ScopeID: source.ID, FrozenPrefixJSON: `[{"role":"system","content":"prompt"}]`, PrefixMetaJSON: `{"Surface":"desktop"}`,
		PinnedToolsJSON: `[{"name":"exec"}]`, ToolStubsJSON: `{"11":"stubbed-reply","13":"stubbed-second"}`,
		LastToolsJSON: `[{"name":"exec"}]`, LastConfigID: "cfg-1", LastModel: "claude-sonnet", LastWindow: 200000, LastOutputReserve: 8192,
		HistoryRevision: 9, ProjectionRevision: 4, CacheStateJSON: `{"usage":23}`,
	}
	entries := []domain.ContextEntry{
		{ID: 10, ScopeID: source.ID, MessageSeq: 1, SourceMessageID: "question", SourceKind: "direct_user", Payload: `{"role":"user","content":"Question"}`, Fidelity: "exact"},
		{ID: 11, ScopeID: source.ID, MessageSeq: 1, SourceMessageID: "reply", SourceKind: "assistant", Payload: `{"role":"assistant","content":"Reply"}`, Fidelity: "exact"},
		{ID: 12, ScopeID: source.ID, MessageSeq: 3, SourceMessageID: "second-question", SourceKind: "direct_user", Payload: `{"role":"user","content":"Second question"}`, Fidelity: "exact"},
		{ID: 13, ScopeID: source.ID, MessageSeq: 3, SourceMessageID: "second-reply", SourceKind: "assistant", Payload: `{"role":"assistant","content":"Second reply"}`, Fidelity: "exact"},
		{ID: 14, ScopeID: source.ID, MessageSeq: 5, SourceMessageID: "newest-question", SourceKind: "direct_user", Payload: `{"role":"user","content":"Newest question"}`, Fidelity: "exact"},
	}
	checkpoints := []domain.ContextCheckpoint{
		{ID: "early", ScopeID: source.ID, Active: true, Status: "committed", SourceIDs: "[10,11]", Summary: "Early context", CreatedAt: createdAt},
		{ID: "late", ScopeID: source.ID, Active: true, Status: "committed", SourceIDs: "[12,13]", Summary: "Later context", CreatedAt: createdAt.Add(time.Second)},
		{ID: "obsolete", ScopeID: source.ID, Status: "superseded", SourceIDs: "[10]", Summary: "Obsolete"},
		{ID: "pending", ScopeID: source.ID, Status: "pending", SourceIDs: "[14]"},
	}
	summary := domain.SessionContextSummary{ID: "summary", SessionID: source.ID, ModelConfigID: "model", Summary: "Legacy"}
	binding := domain.PlatformSession{SessionID: source.ID, Conversation: "platform-conversation", Active: true}
	for _, fixture := range []any{&source, &messages, &tool, &thinking, &head, &entries, &checkpoints, &summary, &binding} {
		if err := db.Create(fixture).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name, cutoff, customName, wantName string
		messages, entries, checkpoints     int
	}{
		{"full", " ", "", "Source (Fork)", 5, 5, 2},
		{"partial", " second-question ", " Custom ", "Custom", 3, 3, 1},
		{"newest input stays verbatim", "reply", "", "Source (Fork)", 2, 2, 0},
		{"cut off future assistant context", "question", "", "Source (Fork)", 1, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fork, err := repo.ForkSession(ctx, source.ID, tc.cutoff, tc.customName)
			if err != nil {
				t.Fatal(err)
			}
			if fork.ID == source.ID || fork.Name != tc.wantName || fork.Kind != domain.SessionKindChat || !fork.IsTitleLocked ||
				fork.IsPinned || fork.PinnedAt != nil || fork.WorkingDirectory != source.WorkingDirectory ||
				fork.ACPAgentID == nil || *fork.ACPAgentID != *source.ACPAgentID || fork.ACPRemoteSessionID != "" {
				t.Fatalf("unexpected fork: %+v", fork)
			}
			var copied []domain.Message
			if err := db.Where("session_id = ?", fork.ID).Order("seq").Find(&copied).Error; err != nil || len(copied) != tc.messages {
				t.Fatalf("messages = %+v, %v", copied, err)
			}
			messageIDs := make(map[string]string)
			for i, message := range copied {
				original := messages[i]
				if message.ID == original.ID {
					t.Fatal("reused message ID")
				}
				messageIDs[original.ID] = message.ID
				message.ID, message.SessionID = original.ID, original.SessionID
				if !reflect.DeepEqual(message, original) {
					t.Fatalf("message = %+v, want %+v", message, original)
				}
			}
			history, err := repo.ReadSessionExport(ctx, fork.ID, true, true)
			if err != nil {
				t.Fatal(err)
			}
			if tc.messages >= 2 {
				if len(history.ToolCalls) != 1 || len(history.Thinking) != 1 {
					t.Fatalf("tool/thinking history = %+v / %+v", history.ToolCalls, history.Thinking)
				}
				gotTool, gotThinking := history.ToolCalls[0], history.Thinking[0]
				if gotTool.ID == tool.ID || gotThinking.ID == thinking.ID ||
					*gotTool.AssistantMessageID != copied[1].ID || *gotThinking.AssistantMessageID != copied[1].ID {
					t.Fatalf("tool/thinking IDs = %+v / %+v", gotTool, gotThinking)
				}
				gotTool.ID, gotTool.SessionID, gotTool.AssistantMessageID = tool.ID, tool.SessionID, tool.AssistantMessageID
				gotThinking.ID, gotThinking.SessionID, gotThinking.AssistantMessageID = thinking.ID, thinking.SessionID, thinking.AssistantMessageID
				if !reflect.DeepEqual(gotTool, tool) || !reflect.DeepEqual(gotThinking, thinking) {
					t.Fatalf("tool/thinking metadata was changed: %+v / %+v", gotTool, gotThinking)
				}
			} else if len(history.ToolCalls) != 0 || len(history.Thinking) != 0 {
				t.Fatalf("copied records beyond cutoff: %+v", history)
			}

			snapshot, err := repo.GetContextSnapshot(ctx, fork.ID)
			if err != nil || len(snapshot.Entries) != tc.entries || len(snapshot.Checkpoints) != tc.checkpoints {
				t.Fatalf("snapshot = %+v, %v", snapshot, err)
			}
			if snapshot.Head.HistoryRevision != 1 || snapshot.Head.ProjectionRevision != 1 || snapshot.Head.CacheStateJSON != "" ||
				snapshot.Head.FrozenPrefixJSON != head.FrozenPrefixJSON || snapshot.Head.PrefixMetaJSON != head.PrefixMetaJSON ||
				snapshot.Head.PinnedToolsJSON != head.PinnedToolsJSON || snapshot.Head.LastToolsJSON != head.LastToolsJSON ||
				snapshot.Head.LastConfigID != head.LastConfigID || snapshot.Head.LastModel != head.LastModel ||
				snapshot.Head.LastWindow != head.LastWindow || snapshot.Head.LastOutputReserve != head.LastOutputReserve {
				t.Fatalf("context head = %+v", snapshot.Head)
			}
			var gotStubs map[int64]string
			if snapshot.Head.ToolStubsJSON != "" {
				if err := json.Unmarshal([]byte(snapshot.Head.ToolStubsJSON), &gotStubs); err != nil {
					t.Fatalf("unmarshal tool stubs: %v", err)
				}
			}
			wantStubs := map[int64]string{}
			if tc.entries >= 2 {
				wantStubs[snapshot.Entries[1].ID] = "stubbed-reply"
			}
			if tc.entries >= 4 {
				wantStubs[snapshot.Entries[3].ID] = "stubbed-second"
			}
			if len(wantStubs) == 0 {
				if snapshot.Head.ToolStubsJSON != "" {
					t.Fatalf("expected empty tool stubs, got %q", snapshot.Head.ToolStubsJSON)
				}
			} else if !reflect.DeepEqual(gotStubs, wantStubs) {
				t.Fatalf("tool stubs = %+v, want %+v", gotStubs, wantStubs)
			}
			projected, compacted, _, err := contextsvc.SnapshotView(snapshot, nil)
			if err != nil || compacted != (tc.checkpoints > 0) || len(projected) != tc.entries-tc.checkpoints ||
				projected[len(projected)-1].Content != messages[tc.messages-1].Content {
				t.Fatalf("fork projection = %+v, compacted = %t, %v", projected, compacted, err)
			}
			for i, entry := range snapshot.Entries {
				if entry.ID == entries[i].ID || entry.SourceMessageID != messageIDs[entries[i].SourceMessageID] ||
					entry.ScopeID != fork.ID || entry.Payload != entries[i].Payload {
					t.Fatalf("context entry = %+v", entry)
				}
			}
			for i, checkpoint := range snapshot.Checkpoints {
				var ids []int64
				err := json.Unmarshal([]byte(checkpoint.SourceIDs), &ids)
				if checkpoint.ID == checkpoints[i].ID || checkpoint.Summary != checkpoints[i].Summary || err != nil ||
					!reflect.DeepEqual(ids, []int64{snapshot.Entries[2*i].ID, snapshot.Entries[2*i+1].ID}) {
					t.Fatalf("checkpoint = %+v, %v", checkpoint, err)
				}
			}
			var summaries []domain.SessionContextSummary
			if err := db.Where("session_id = ?", fork.ID).Find(&summaries).Error; err != nil {
				t.Fatal(err)
			}
			if tc.name == "full" {
				if len(summaries) != 1 || summaries[0].ID == summary.ID || summaries[0].Summary != summary.Summary {
					t.Fatalf("legacy summaries = %+v", summaries)
				}
			} else if len(summaries) != 0 {
				t.Fatalf("partial fork inherited legacy summary: %+v", summaries)
			}
			var count int64
			if err := db.Model(&domain.PlatformSession{}).Where("session_id = ?", fork.ID).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("platform bindings = %d, %v", count, err)
			}
		})
	}
}

func TestForkSessionRejectsUnavailableSourceOrCutoff(t *testing.T) {
	db := NewSQLiteDBTest(t, "invalid_fork")
	repo := New(db)
	t.Cleanup(func() { _ = repo.Close() })
	sessions := []domain.Session{
		{ID: "deleted", Name: "Deleted", DeletedAt: new(time.Now())},
		{ID: "task", Name: "Task", Kind: domain.SessionKindTaskRun},
		{ID: "source", Name: "Source"},
		{ID: "other", Name: "Other"},
	}
	if err := db.Create(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&domain.Message{ID: "other-reply", SessionID: "other", Seq: 1, Role: "assistant"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, cutoff string }{
		{"missing", ""}, {"deleted", ""}, {"task", ""}, {"source", "missing-message"}, {"source", "other-reply"},
	} {
		if fork, err := repo.ForkSession(t.Context(), tc.id, tc.cutoff, ""); fork != nil || !errors.Is(err, apperrors.ErrNotFound) {
			t.Errorf("fork %q at %q = %+v, %v", tc.id, tc.cutoff, fork, err)
		}
	}
	var count int64
	if err := db.Model(&domain.Session{}).Count(&count).Error; err != nil || count != int64(len(sessions)) {
		t.Fatalf("invalid requests wrote sessions: count = %d, %v", count, err)
	}
}

func TestForkSessionRollsBackOnCopyFailure(t *testing.T) {
	db := NewSQLiteDBTest(t, "fork_rollback")
	repo := New(db)
	t.Cleanup(func() { _ = repo.Close() })
	ctx := t.Context()
	source, err := repo.CreateSession(ctx, "Source")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: source.ID, Role: "user", Content: "Question"}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("simulated context head write failure")
	if err := db.Callback().Create().Before("gorm:create").Register("test:fork_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "context_heads" {
			tx.AddError(failure)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if fork, err := repo.ForkSession(ctx, source.ID, "", ""); fork != nil || !errors.Is(err, failure) {
		t.Fatalf("failed fork = %+v, %v", fork, err)
	}
	for _, model := range []any{&domain.Session{}, &domain.Message{}, &domain.ContextHead{}} {
		var count int64
		if err := db.Model(model).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%T rows after rollback = %d, %v", model, count, err)
		}
	}
}
