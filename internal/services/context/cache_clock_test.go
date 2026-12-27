package contextsvc

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"slimebot/internal/domain"
	llm "slimebot/internal/services/llm"
)

func TestPromptCacheClockUpgradesOnlyAfterExpiry(t *testing.T) {
	now := time.Now().UTC()
	clock := PromptCacheClock{RouteHash: "route", TTLSeconds: 300, Tier: "5m", LastHitAt: now}
	for _, tc := range []struct {
		route string
		after time.Duration
		long  bool
		want  string
	}{
		{"route", 299 * time.Second, true, "5m"},
		{"route", 300 * time.Second, true, "1h"},
		{"route", 300 * time.Second, false, "5m"},
		{"other", 300 * time.Second, true, "5m"},
	} {
		if got := clock.tierFor(tc.route, now.Add(tc.after), tc.long); got != tc.want {
			t.Errorf("tier after %s on %s = %s, want %s", tc.after, tc.route, got, tc.want)
		}
	}
	if !clock.warm("route", now.Add(254*time.Second), .85) || clock.warm("route", now.Add(255*time.Second), .85) {
		t.Fatal("near-expiry cache freshness does not respect the 85% threshold")
	}
	clock.TTLSeconds, clock.Tier = 3600, "1h"
	if got := clock.tierFor("route", now.Add(5*time.Minute), true); got != "1h" {
		t.Fatalf("warm 1h tier changed to %s", got)
	}
}

func TestAnchoredPressureAndPinningSurviveReload(t *testing.T) {
	_, repo, service, run := newProtocolRun(t, nil, []llm.ChatMessage{{Role: "user", Content: "first input"}})
	ctx := t.Context()
	cfg := config()
	tools := []llm.ToolDef{{Name: "b"}, {Name: "d"}}
	first, err := run.Prepare(ctx, cfg, tools, false)
	if err != nil {
		t.Fatal(err)
	}
	report := run.RecordPromptUsage(ctx, &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: 420, CacheReadInputTokens: 80}}, cfg, first.Messages, tools)
	if report.InputTokens != 420 || report.CacheRead != 80 {
		t.Fatalf("unexpected telemetry: %+v", report)
	}
	reply := llm.ChatMessage{Role: "assistant", Content: "first reply"}
	if err := run.Append(ctx, reply); err != nil {
		t.Fatal(err)
	}
	run.Close()
	reload, err := service.Begin(ctx, run.scope, "reload", run.prefix, protocolReloadSeeds(t, repo, run.scope))
	if err != nil {
		t.Fatal(err)
	}
	defer reload.Close()
	next, err := reload.Prepare(ctx, cfg, tools, false)
	if want := 420 + reload.measure([]llm.ChatMessage{reply}, nil, 0) - promptOverhead; err != nil || next.InputTokens != want {
		t.Fatalf("reloaded anchor = %d, want %d, err=%v", next.InputTokens, want, err)
	}
	if reload.cacheClock.Anchor == nil || reload.cacheClock.Anchor.EntryID != run.snapshot.Entries[0].ID || !service.CacheFresh(ctx, run.scope, cfg, time.Now()) {
		t.Fatal("provider anchor or warm clock was not persisted")
	}
	available := []llm.ToolDef{{Name: "a"}, {Name: "d"}, {Name: "e"}}
	pinned, blocked := reload.PinTools(available)
	got := make([]string, 0, len(pinned))
	for _, def := range pinned {
		got = append(got, def.Name)
	}
	if !reflect.DeepEqual(got, []string{"b", "d", "a", "e"}) || !blocked["b"] || len(blocked) != 1 {
		t.Fatalf("pinned = %v, unavailable = %v", got, blocked)
	}
	changed, err := reload.Prepare(ctx, cfg, pinned, false)
	if want := next.InputTokens + estimateTools(pinned) - estimateTools(tools); err != nil || changed.InputTokens != want {
		t.Fatalf("changed tool estimate = %d, want %d, err=%v", changed.InputTokens, want, err)
	}
}

func TestWarmPrefixAndDurableColdToolStubbing(t *testing.T) {
	original := "ERROR E123 old log\n" + strings.Repeat("old ", 19300)
	history := []llm.ChatMessage{
		{Role: "user", Content: "first input"},
		{Role: "assistant", ToolCalls: []llm.ToolCallInfo{{ID: "old", Name: "read", Arguments: "{}"}}},
		{Role: "tool", ToolCallID: "old", Content: original},
		{Role: "assistant", Content: "finished first task"},
	}
	for i := range 6 {
		history = append(history, llm.ChatMessage{Role: "user", Content: fmt.Sprint("question ", i)}, llm.ChatMessage{Role: "assistant", Content: "reply"})
	}
	_, repo, service, run := newProtocolRun(t, nil, history)
	ctx := t.Context()
	cfg := config()
	cfg.ContextSize = 32768
	run.routeHash = RouteHash(cfg)
	run.cooldownUntil = time.Now().Add(time.Minute)
	_, initial, err := run.view(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	run.RecordPromptUsage(ctx, &llm.StreamResult{
		TokenUsage: &llm.TokenUsage{InputTokens: Estimate(initial, nil), CacheReadInputTokens: 1000},
	}, cfg, initial, nil)
	warm, err := run.Prepare(ctx, cfg, nil, false)
	if err != nil || !reflect.DeepEqual(warm.Messages, initial) || warm.BeforeTokens < warm.Budget.Pressure ||
		warm.BeforeTokens > warm.Budget.HardInput {
		t.Fatalf("warm prefix was modified or outside the test pressure range: used=%d pressure=%d hard=%d err=%v",
			warm.BeforeTokens, warm.Budget.Pressure, warm.Budget.HardInput, err)
	}
	before := run.snapshot
	oldEntry := before.Entries[2]
	clock := run.cacheClock
	clock.LastHitAt = time.Now().Add(-6 * time.Minute)
	coldClock, _ := json.Marshal(clock)
	if err := repo.SaveContextCacheState(ctx, run.scope, before.Head.HistoryRevision, before.Head.ProjectionRevision, string(coldClock)); err != nil {
		t.Fatal(err)
	}
	run.Close()
	coldRun, err := service.Begin(ctx, run.scope, "cold", run.prefix, protocolReloadSeeds(t, repo, run.scope))
	if err != nil {
		t.Fatal(err)
	}
	cold, err := coldRun.Prepare(ctx, cfg, nil, false)
	if err != nil || cold.BeforeTokens-cold.InputTokens < coldReclaimThreshold ||
		!strings.Contains(cold.Messages[3].Content, fmt.Sprintf("source=%d", oldEntry.ID)) {
		t.Fatalf("cold reclaim failed: before=%d after=%d err=%v", cold.BeforeTokens, cold.InputTokens, err)
	}
	if text, err := coldRun.Read(oldEntry.ID, 0, 256); err != nil || !strings.Contains(text, "ERROR E123 old log") {
		t.Fatalf("original tool output was not readable: %q, %v", text, err)
	}
	coldRun.Close()
	stored, err := repo.GetContextSnapshot(ctx, run.scope)
	if err != nil || stored.Head.ProjectionRevision != before.Head.ProjectionRevision+1 || stored.Entries[2].Payload != oldEntry.Payload {
		t.Fatalf("cold stubs modified originals or failed to persist: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: run.scope, Role: "user", Content: "new turn"}); err != nil {
		t.Fatal(err)
	}
	reload, err := service.Begin(ctx, run.scope, "next", run.prefix, reloadSeeds(t, repo, run.scope))
	if err != nil {
		t.Fatal(err)
	}
	defer reload.Close()
	next, err := reload.Prepare(ctx, cfg, nil, false)
	if err != nil || len(next.Messages) != len(cold.Messages)+1 || !reflect.DeepEqual(next.Messages[:len(cold.Messages)], cold.Messages) ||
		reload.snapshot.Head.ProjectionRevision != stored.Head.ProjectionRevision {
		t.Fatal("cold stubs were repeated or changed on the next turn", err)
	}
}
