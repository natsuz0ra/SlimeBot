package contextsvc

import (
	"encoding/json"
	"strings"

	llm "slimebot/internal/services/llm"
)

type summarySizeError struct{ reason string }

func (e *summarySizeError) Error() string { return e.reason }

func checkpointTokens(text string) int {
	return Estimate([]llm.ChatMessage{checkpointMessage(text)}, nil)
}

func encodeSummaryWithin(summary Summary, budget int) (string, bool) {
	encoded, _ := json.Marshal(summary)
	text := string(encoded)
	return text, checkpointTokens(text) <= budget
}

// fitSummary runs only on a validated summary. Measure the serialized JSON on
// every pass so escaping, multibyte text and checkpoint framing count together.
func fitSummary(summary Summary, budget int) (string, bool) {
	if text, ok := encodeSummaryWithin(summary, budget); ok {
		return text, true
	}
	if len(summary.SourceRefs) > 16 {
		summary.SourceRefs = summary.SourceRefs[:16]
		if text, ok := encodeSummaryWithin(summary, budget); ok {
			return text, true
		}
	}
	contentBudget := budget - checkpointTokens("")
	for _, limits := range []struct{ divisor, entries, refs int }{{4, 4, 8}, {8, 2, 4}, {16, 1, 1}} {
		limit := max(4, contentBudget/limits.divisor)
		short := Summary{
			SchemaVersion:    summary.SchemaVersion,
			Brief:            shortenSummaryText(summary.Brief, limit),
			Goal:             shortenSummaryText(summary.Goal, limit),
			Constraints:      boundedSummaryEntries(summary.Constraints, limits.entries, limit),
			Decisions:        boundedSummaryEntries(summary.Decisions, limits.entries, limit),
			Artifacts:        boundedSummaryEntries(summary.Artifacts, limits.entries, limit),
			UnresolvedIssues: boundedSummaryEntries(summary.UnresolvedIssues, limits.entries, limit),
			NextSteps:        boundedSummaryEntries(summary.NextSteps, limits.entries, limit),
			SourceRefs:       summary.SourceRefs[:min(limits.refs, len(summary.SourceRefs))],
		}
		if text, ok := encodeSummaryWithin(short, budget); ok {
			return text, true
		}
	}
	// Final exact-budget fallback: drop optional lists and fit brief + one anchor ref
	// so a valid structured summary never fails just because fixed divisors were coarse.
	minimal := Summary{
		SchemaVersion: summary.SchemaVersion,
		SourceRefs:    summary.SourceRefs[:min(1, len(summary.SourceRefs))],
	}
	shellTokens := checkpointTokens(func() string {
		encoded, _ := json.Marshal(minimal)
		return string(encoded)
	}())
	briefBudget := budget - shellTokens
	for briefBudget >= 4 {
		minimal.Brief = shortenSummaryText(summary.Brief, briefBudget)
		if minimal.Brief == "" {
			break
		}
		if text, ok := encodeSummaryWithin(minimal, budget); ok {
			return text, true
		}
		briefBudget = min(briefBudget-4, briefBudget*3/4)
	}
	return "", false
}

func shortenSummaryText(text string, limit int) string {
	text = strings.TrimSpace(text)
	if EstimateText(text) <= limit {
		return text
	}
	return strings.TrimSpace(clip(text, limit-EstimateText("…"), false)) + "…"
}

func boundedSummaryEntries(entries []string, count, limit int) []string {
	var out []string
	for _, entry := range entries {
		if strings.TrimSpace(entry) == "" || EstimateText(entry) > limit {
			continue
		}
		out = append(out, entry)
		if len(out) == count {
			break
		}
	}
	return out
}

func historyExcerpt(items []item, ids []int64, budget int) (string, bool) {
	summary := Summary{
		SchemaVersion: 1,
		Brief:         "Older history was omitted to fit the context budget. Use context_read to recover original entries by source reference.",
		SourceRefs:    ids,
	}
	if len(ids) > 16 {
		summary.SourceRefs = append(append([]int64(nil), ids[:15]...), ids[len(ids)-1])
	}
	// Include recent dialogue from the original history only. Tool output,
	// private reasoning and failed model output must never become excerpts.
	if _, ok := encodeSummaryWithin(summary, budget); !ok && len(ids) > 1 {
		summary.SourceRefs = []int64{ids[0], ids[len(ids)-1]}
	}
	base := summary.Brief
	var excerpts []string
	for i := len(items) - 1; i >= 0 && len(excerpts) < 4; i-- {
		it := items[i]
		m := it.message
		if it.checkpoint != "" || (m.Role != "user" && m.Role != "assistant") || strings.TrimSpace(m.Content) == "" {
			continue
		}
		line := m.Role + " (excerpt): " + shortenSummaryText(m.Content, min(96, budget/6))
		candidate := append([]string{line}, excerpts...)
		summary.Brief = base + "\n" + strings.Join(candidate, "\n")
		if _, ok := encodeSummaryWithin(summary, budget); !ok {
			break
		}
		excerpts = candidate
	}
	summary.Brief = strings.TrimSpace(base + "\n" + strings.Join(excerpts, "\n"))
	return encodeSummaryWithin(summary, budget)
}
