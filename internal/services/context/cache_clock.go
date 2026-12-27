package contextsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/logging"
	llm "slimebot/internal/services/llm"
)

type PromptCacheClock struct {
	promptFingerprint
	RouteHash  string
	LastHitAt  time.Time
	TTLSeconds int
	Tier       string
	CacheRead  int
	CacheWrite int
	Anchor     *promptUsageAnchor `json:",omitempty"`
}

type promptFingerprint struct {
	SystemHash  string
	ToolsHash   string
	HistoryHash string
	HistoryLen  int
}

type promptUsageAnchor struct {
	promptFingerprint
	RouteHash          string
	EntryID            int64
	ProjectionRevision int64
	InputTokens        int
	FixedTokens        int
}

func readCacheClock(raw string) PromptCacheClock {
	var state struct {
		PromptCacheClock
		LastAnchorPromptTokens int
		LastAnchorEntryID      int64
		ProjectionRevision     int64
	}
	if json.Unmarshal([]byte(raw), &state) != nil {
		return PromptCacheClock{}
	}
	clock := state.PromptCacheClock
	if clock.Anchor == nil && state.LastAnchorPromptTokens > 0 && state.LastAnchorEntryID > 0 {
		clock.Anchor = &promptUsageAnchor{
			promptFingerprint: clock.promptFingerprint, RouteHash: clock.RouteHash, EntryID: state.LastAnchorEntryID,
			ProjectionRevision: state.ProjectionRevision, InputTokens: state.LastAnchorPromptTokens,
		}
	}
	return clock
}

func (c PromptCacheClock) warm(route string, now time.Time, fraction float64) bool {
	return c.RouteHash == route && !c.LastHitAt.IsZero() && c.TTLSeconds > 0 &&
		now.Before(c.LastHitAt.Add(time.Duration(float64(time.Duration(c.TTLSeconds)*time.Second)*fraction)))
}

func (s *Service) CacheFresh(ctx context.Context, scope string, config llm.ModelRuntimeConfig, now time.Time) bool {
	head, err := s.store.GetContextHead(ctx, scope)
	return err == nil && readCacheClock(head.CacheStateJSON).warm(RouteHash(config), now, .85)
}

func (c PromptCacheClock) tierFor(route string, now time.Time, longTTL bool) string {
	if !longTTL || c.RouteHash != route || c.LastHitAt.IsZero() {
		return "5m"
	}
	if c.Tier == "1h" || !c.warm(route, now, 1) {
		return "1h"
	}
	return "5m"
}

func (r *Run) PromptCacheScope(config llm.ModelRuntimeConfig, scope llm.PromptCacheScope) llm.PromptCacheScope {
	scope.RouteHash = r.routeHash
	if r.requestCacheTTL == "" {
		_, longTTL := llm.ExplicitPromptCache(config)
		r.requestCacheTTL = r.cacheClock.tierFor(r.routeHash, time.Now(), longTTL && scope.IsInteractive && !scope.IsMachinePaced)
	}
	scope.TTL = r.requestCacheTTL
	return scope
}

func splitPrompt(messages []llm.ChatMessage) (system, history, runtime []llm.ChatMessage) {
	for _, m := range messages {
		switch {
		case m.ContextLayer == "runtime_state":
			runtime = append(runtime, m)
		case m.Role == "system" || m.Role == "developer":
			system = append(system, m)
		default:
			history = append(history, m)
		}
	}
	return
}

func messageHash(messages []llm.ChatMessage) string {
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	for _, m := range messages {
		m.SourceInboxID, m.SourceMessageID, m.SourceKind = "", "", ""
		_ = enc.Encode(domain.CanonicalMessage(m))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func toolHash(tools []llm.ToolDef) string {
	data, _ := json.Marshal(tools)
	return digest(string(data))
}

func (c promptFingerprint) historyMatches(history []llm.ChatMessage) bool {
	return c.HistoryLen >= 0 && c.HistoryLen <= len(history) && c.HistoryHash == messageHash(history[:c.HistoryLen])
}

func (r *Run) measurePressure(messages []llm.ChatMessage, tools []llm.ToolDef, hardInput int) int {
	anchor := r.cacheClock.Anchor
	if anchor != nil && anchor.InputTokens > 0 && anchor.EntryID > 0 &&
		anchor.RouteHash == r.routeHash && anchor.ProjectionRevision == r.snapshot.Head.ProjectionRevision {
		system, history, runtime := splitPrompt(messages)
		if anchor.historyMatches(history) {
			fixed := r.fixedPromptTokens(system, runtime, tools)
			baseline := anchor.FixedTokens
			if baseline == 0 {
				// Legacy anchors lack fixed costs. Charge changed components
				// in full until the next measured request supplies a baseline.
				var unchangedSystem []llm.ChatMessage
				var unchangedTools []llm.ToolDef
				if anchor.SystemHash == messageHash(system) {
					unchangedSystem = system
				}
				if anchor.ToolsHash == toolHash(tools) {
					unchangedTools = tools
				}
				baseline = r.fixedPromptTokens(unchangedSystem, nil, unchangedTools)
			}
			text, media := estimateMessages(history[anchor.HistoryLen:], r.provider)
			base := max(promptOverhead, anchor.InputTokens+fixed-baseline) + media
			return r.measureWithHistory(base, text, hardInput)
		}
	}
	return r.measure(messages, tools, hardInput)
}

type PromptCacheTelemetry struct {
	SystemHash, ToolsHash, HistoryPrefixHash string
	Reason                                   string
	CacheRead, CacheWrite, InputTokens       int
}

func (r *Run) RecordPromptUsage(ctx context.Context, result *llm.StreamResult, config llm.ModelRuntimeConfig, messages []llm.ChatMessage, tools []llm.ToolDef) PromptCacheTelemetry {
	system, history, runtime := splitPrompt(messages)
	previous := r.cacheClock
	telemetry := PromptCacheTelemetry{SystemHash: messageHash(system), ToolsHash: toolHash(tools), HistoryPrefixHash: messageHash(history)}
	now := time.Now()
	switch {
	case previous.RouteHash == "":
	case previous.RouteHash != r.routeHash:
		telemetry.Reason = "route_changed"
	case previous.SystemHash != telemetry.SystemHash:
		telemetry.Reason = "system_changed"
	case previous.ToolsHash != telemetry.ToolsHash:
		telemetry.Reason = "tools_changed"
	case !previous.historyMatches(history):
		telemetry.Reason = "history_mutated"
	case !previous.LastHitAt.IsZero() && !previous.warm(r.routeHash, now, 1):
		telemetry.Reason = "cold_ttl"
	}
	if result == nil {
		return telemetry
	}
	provider := llm.NormalizeProviderName(config.Provider)
	if result.TokenUsage != nil {
		usage := result.TokenUsage
		telemetry.InputTokens = usage.InputContextTokens(provider)
		telemetry.CacheRead, telemetry.CacheWrite = usage.CacheReadInputTokens, usage.CacheCreationInputTokens
	}
	if r.routeHash != RouteHash(config) {
		return telemetry
	}
	clock := PromptCacheClock{
		RouteHash: r.routeHash, Anchor: previous.Anchor,
		promptFingerprint: promptFingerprint{
			SystemHash: telemetry.SystemHash, ToolsHash: telemetry.ToolsHash,
			HistoryHash: telemetry.HistoryPrefixHash, HistoryLen: len(history),
		},
	}
	if telemetry.Reason == "" || telemetry.Reason == "cold_ttl" {
		clock.LastHitAt, clock.TTLSeconds, clock.Tier = previous.LastHitAt, previous.TTLSeconds, previous.Tier
	}
	if result.TokenUsage != nil {
		clock.CacheRead, clock.CacheWrite = telemetry.CacheRead, telemetry.CacheWrite
		if clock.CacheRead > 0 || clock.CacheWrite > 0 {
			clock.LastHitAt = now
			clock.Tier, clock.TTLSeconds = "5m", 300
			if result.PromptCacheTTL == "1h" {
				clock.Tier, clock.TTLSeconds = "1h", 3600
			}
		}
		if telemetry.InputTokens > 0 && !r.emergencyPruned && len(r.snapshot.Entries) > 0 {
			fixed := r.fixedPromptTokens(system, runtime, tools)
			clock.Anchor = &promptUsageAnchor{
				promptFingerprint: clock.promptFingerprint, RouteHash: r.routeHash,
				EntryID: r.snapshot.Entries[len(r.snapshot.Entries)-1].ID, ProjectionRevision: r.snapshot.Head.ProjectionRevision,
				InputTokens: telemetry.InputTokens, FixedTokens: fixed,
			}
			text, media := estimateMessages(history, provider)
			if media == 0 {
				r.recordCalibration(ctx, telemetry.InputTokens, fixed, text)
			}
		}
	}
	if result.PromptCacheTTL != "" {
		r.requestCacheTTL = result.PromptCacheTTL
	}
	r.cacheClock = clock
	if r.service.store != nil {
		data, _ := json.Marshal(clock)
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := r.service.store.SaveContextCacheState(writeCtx, r.scope, r.snapshot.Head.HistoryRevision, r.snapshot.Head.ProjectionRevision, string(data)); err != nil {
			logging.Warn("context_cache_clock_save_failed", "scope", r.scope, "err", err)
		}
	}
	return telemetry
}

const coldReclaimThreshold = 16384

func (r *Run) stubColdToolResults(ctx context.Context, original []item) (bool, error) {
	clock := r.cacheClock
	if r.service.store == nil || clock.RouteHash == "" || (clock.RouteHash == r.routeHash &&
		(clock.LastHitAt.IsZero() || clock.warm(r.routeHash, time.Now(), 1))) {
		return false, nil
	}
	// Leave two user turns and the latest eight projected messages intact.
	cutoff, turns := 0, 0
	for i := len(original) - 1; i >= 0; i-- {
		if isAnchor(original[i].kind) {
			turns++
			if turns == 2 {
				cutoff = min(i, len(original)-8)
				break
			}
		}
	}
	if cutoff <= 0 {
		return false, nil
	}
	stubs := readToolStubs(r.snapshot.Head.ToolStubsJSON)
	reclaimed := 0
	for _, item := range original[:cutoff] {
		m := item.message
		if m.Role != "tool" || item.kind != "tool" || len(m.ContentParts) > 0 || stubs[item.ids[0]] != "" {
			continue
		}
		size := EstimateText(m.Content)
		if size < 1024 {
			continue
		}
		stub := PruneText(m.Content, 384, strconv.FormatInt(item.ids[0], 10))
		reclaimed += size - EstimateText(stub)
		stubs[item.ids[0]] = stub
	}
	if reclaimed < coldReclaimThreshold {
		return false, nil
	}
	data, err := json.Marshal(stubs)
	if err != nil {
		return false, err
	}
	h := &r.snapshot.Head
	if err := r.service.store.SaveContextToolStubs(ctx, r.scope, h.HistoryRevision, h.ProjectionRevision, string(data)); err != nil {
		return false, err
	}
	h.ToolStubsJSON = string(data)
	h.ProjectionRevision++
	return true, nil
}

func readToolStubs(raw string) map[int64]string {
	stubs := make(map[int64]string)
	_ = json.Unmarshal([]byte(raw), &stubs)
	if stubs == nil {
		stubs = make(map[int64]string)
	}
	return stubs
}
