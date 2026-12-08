package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/repositories"
)

func TestSessionSearchModes(t *testing.T) {
	ctx, anchor := newSessionSearchFixture(t)
	tool, ok := Get(constants.SessionSearchTool)
	if !ok {
		t.Fatal("session_search not registered")
	}
	t.Run("browse defaults exclude current and task runs", func(t *testing.T) {
		body := executeSessionSearch(t, ctx, tool, nil)
		if body.Mode != "browse" || !body.CurrentSessionExcluded || body.Total != 1 || body.HasMore ||
			body.Sessions == nil || len(*body.Sessions) != 1 || (*body.Sessions)[0].SessionID != "past" ||
			(*body.Sessions)[0].Preview != "last reply" || body.Messages != nil {
			t.Fatalf("unexpected browse result: %+v", body)
		}
		body = executeSessionSearch(t, ctx, tool, map[string]any{"include_task_runs": true})
		if body.Total != 2 || (*body.Sessions)[1].SessionID != "task" {
			t.Fatalf("browse with task runs: %+v", *body.Sessions)
		}
	})
	t.Run("discover ranks sessions and centers mixed-language matches", func(t *testing.T) {
		body := executeSessionSearch(t, ctx, tool, map[string]any{"query": "  RECOVERY  中文 ", "limit": 1.0})
		if body.Mode != "discover" || !body.CurrentSessionExcluded || body.Total != 2 || !body.HasMore ||
			body.Sessions == nil || len(*body.Sessions) != 1 || (*body.Sessions)[0].SessionID != "past" {
			t.Fatalf("unexpected discovery result: %+v", body)
		}
		hit := (*body.Sessions)[0]
		if hit.Match == nil || hit.Match.MessageID != anchor.ID || !hit.Match.Truncated ||
			!strings.Contains(hit.Match.Content, "Recovery 中文") || strings.Contains(hit.Match.Content, "private-marker") ||
			utf8.RuneCountInString(hit.Match.Content) != 600 ||
			hit.Context == nil || utf8.RuneCountInString(hit.Context.Content) != 400 {
			t.Fatalf("unexpected discovery match: %+v", hit)
		}
		body = executeSessionSearch(t, ctx, tool, map[string]any{
			"query": "Recovery 中文", "exclude_session_ids": []any{" past "},
			"include_task_runs": false, "working_directory": "repo", "since": "7d",
		})
		if body.Total != 0 || body.Sessions == nil || len(*body.Sessions) != 0 {
			t.Fatalf("unexpected filtered discovery result: %+v", body)
		}
	})
	t.Run("search within session", func(t *testing.T) {
		body := executeSessionSearch(t, ctx, tool, map[string]any{"session_id": "past", "query": "中文 recovery"})
		if body.Mode != "search_in_session" || body.CurrentSessionExcluded || body.SessionID != "past" ||
			body.Messages == nil || body.Total != 1 || len(*body.Messages) != 1 ||
			(*body.Messages)[0].MessageID != anchor.ID || (*body.Messages)[0].Seq != anchor.Seq ||
			(*body.Messages)[0].Role != "assistant" || (*body.Messages)[0].CreatedAt.IsZero() {
			t.Fatalf("unexpected scoped search result: %+v", body)
		}
	})
	t.Run("read page and tail", func(t *testing.T) {
		body := executeSessionSearch(t, ctx, tool, map[string]any{"session_id": "past", "offset": 1.0, "limit": 1.0})
		if body.Mode != "read" || body.Total != 3 || !body.HasMore || body.Offset == nil || *body.Offset != 1 ||
			body.Messages == nil || len(*body.Messages) != 1 || body.Hint == "" {
			t.Fatalf("unexpected read result: %+v", body)
		}
		message := (*body.Messages)[0]
		if !message.Truncated || message.MessageID != anchor.ID || utf8.RuneCountInString(message.Content) != 2000 ||
			strings.Contains(message.Content, "private-marker") {
			t.Fatalf("incorrect read clipping: %s, truncated=%v, length=%d", message.MessageID, message.Truncated, utf8.RuneCountInString(message.Content))
		}
		body = executeSessionSearch(t, ctx, tool, map[string]any{"session_id": "past", "tail": true, "limit": 1})
		if !body.Tail || len(*body.Messages) != 1 || (*body.Messages)[0].Content != "last reply" {
			t.Fatalf("unexpected tail result: %+v", body)
		}
		body = executeSessionSearch(t, ctx, tool, map[string]any{"session_id": "current"})
		if body.CurrentSessionExcluded || body.Total != 1 {
			t.Fatalf("explicitly requested current session: %+v", body)
		}
	})
	t.Run("scroll takes priority over query", func(t *testing.T) {
		for _, args := range []map[string]any{
			{"session_id": "past", "around_message_id": anchor.ID, "query": "no match"},
			{"session_id": "past", "around_seq": float64(anchor.Seq), "window": 1.0},
		} {
			body := executeSessionSearch(t, ctx, tool, args)
			if body.Mode != "scroll" || body.Total != 3 || body.HasMore || body.Messages == nil || len(*body.Messages) != 3 {
				t.Fatalf("unexpected scroll result: %+v", body)
			}
			messages := *body.Messages
			if messages[0].Anchor || !messages[1].Anchor || messages[2].Anchor || messages[1].MessageID != anchor.ID ||
				utf8.RuneCountInString(messages[0].Content) != 1500 || utf8.RuneCountInString(messages[1].Content) != 4000 ||
				!messages[0].Truncated || !messages[1].Truncated {
				t.Fatal("scroll did not mark the anchor or apply the correct character caps")
			}
		}
	})
}

func TestSessionSearchMetadataAndValidation(t *testing.T) {
	ctx, _ := newSessionSearchFixture(t)
	tool := &sessionSearchTool{}
	meta, ok := MetadataForTool(constants.SessionSearchTool)
	if !ok || !meta.StableName || !meta.HistoricalStableName || meta.DefaultCommand != "search" ||
		meta.ApprovalSensitive || !IsPlanModeAllowedFunction(constants.SessionSearchTool) {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	count := 0
	for _, definition := range BuildRegistryToolDefs() {
		if definition.Name == constants.SessionSearchTool {
			count++
		}
		if definition.Name == "session_search__search" {
			t.Fatal("session search must expose just its stable function name")
		}
	}
	if count != 1 || len(tool.Commands()) != 1 {
		t.Fatalf("unexpected session search definitions: %d", count)
	}
	for _, test := range []struct {
		ctx  context.Context
		args map[string]any
		want string
	}{
		{t.Context(), nil, "store is not initialized"},
		{ctx, map[string]any{"around_seq": 1}, "session_id is required"},
		{ctx, map[string]any{"session_id": "past", "around_seq": 1.5}, "around_seq must be an integer"},
		{ctx, map[string]any{"session_id": "past", "offset": -1}, "offset must be non-negative"},
		{ctx, map[string]any{"exclude_session_ids": []any{42}}, "array of strings"},
		{ctx, map[string]any{"since": "yesterday"}, "since must be"},
		{ctx, map[string]any{"session_id": "hidden"}, "session not found"},
		{ctx, map[string]any{"session_id": "hidden", "query": "Recovery"}, "session not found"},
		{ctx, map[string]any{"session_id": "hidden", "around_seq": 1}, "session or anchor message not found"},
	} {
		result, err := tool.Execute(test.ctx, "search", test.args)
		if err != nil || result == nil || !strings.Contains(result.Error, test.want) || result.Output != "" {
			t.Errorf("args=%v wanted %q: result=%+v err=%v", test.args, test.want, result, err)
		}
	}
}

func TestParseSessionSearchSince(t *testing.T) {
	now := time.Date(2026, 12, 9, 18, 0, 0, 0, time.UTC)
	for input, expected := range map[string]time.Time{
		"24h":                       now.Add(-24 * time.Hour),
		"1h30m":                     now.Add(-90 * time.Minute),
		"7d":                        now.Add(-7 * 24 * time.Hour),
		"2w":                        now.Add(-14 * 24 * time.Hour),
		"2026-12-01":                time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		"2026-12-09T18:00:00+08:00": now.Add(-8 * time.Hour),
	} {
		got, err := parseSessionSearchSince(input, now)
		if err != nil || !got.Equal(expected) || got.Location() != time.UTC {
			t.Errorf("parse %q = %v, %v; want %v in UTC", input, got, err, expected)
		}
	}
	for _, input := range []string{"-24h", "-2w", "2026-02-30", "2026-12", "9999999999999999w"} {
		if _, err := parseSessionSearchSince(input, now); err == nil {
			t.Errorf("accepted invalid since %q", input)
		}
	}
}

func newSessionSearchFixture(t *testing.T) (context.Context, *domain.Message) {
	t.Helper()
	db := repositories.NewSQLiteDBTest(t, "session_search_tool")
	repo := repositories.New(db)
	for _, session := range []domain.Session{
		{ID: "past", Name: "past discussion", WorkingDirectory: "G:/workspace/repo"},
		{ID: "current", Name: "Recovery 中文"},
		{ID: "task", Name: "Recovery 中文", Kind: domain.SessionKindTaskRun},
		{ID: "hidden", Name: "Recovery 中文", Kind: domain.SessionKindSubagent},
	} {
		if err := db.WithContext(t.Context()).Create(&session).Error; err != nil {
			t.Fatal(err)
		}
	}
	add := func(id, role, content string) *domain.Message {
		t.Helper()
		message, err := repo.AddMessageWithInput(t.Context(), domain.AddMessageInput{SessionID: id, Role: role, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return message
	}
	add("current", "user", "Recovery 中文")
	add("hidden", "user", "Recovery 中文")
	add("past", "user", strings.Repeat("问", 1600))
	anchor := add("past", "assistant", strings.Repeat("前", 500)+"Recovery <!-- TOOL_CALL:private-marker -->中文"+strings.Repeat("后", 4200))
	add("past", "assistant", "last reply")
	return WithTurnToolRuntime(t.Context(), TurnToolRuntime{SessionID: "current", SessionSearch: repo}), anchor
}

func executeSessionSearch(t *testing.T, ctx context.Context, tool Tool, params map[string]any) sessionSearchOutput {
	t.Helper()
	result, err := tool.Execute(ctx, "search", params)
	if err != nil || result == nil || result.Error != "" {
		t.Fatalf("session_search %v: result=%+v err=%v", params, result, err)
	}
	var body sessionSearchOutput
	if err := json.Unmarshal([]byte(result.Output), &body); err != nil {
		t.Fatalf("decode session_search: %v", err)
	}
	return body
}
