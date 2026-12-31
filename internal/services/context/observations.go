package contextsvc

import (
	"fmt"
	"strings"

	"slimebot/internal/services/llm"
)

// Only shorten the provider view. Do not change the durable trace, approval
// records or the material available to checkpoint generation and context_read.
func compactObservations(messages []llm.ChatMessage) {
	type key struct{ name, args string }
	type observation struct {
		index, repeats int
		full           string
	}
	calls := map[string]key{}
	seen := map[key]observation{}
	for i := range messages {
		m := &messages[i]
		switch m.Role {
		case "user":
			clear(seen)
			clear(calls)
		case "assistant":
			clear(calls)
			for _, call := range m.ToolCalls {
				switch call.Name {
				case "process__status", "process__list", "process__inspect", "file_read__read", "glob__find", "grep__search":
					calls[call.ID] = key{call.Name, call.Arguments}
				}
			}
		case "tool":
			k, ok := calls[m.ToolCallID]
			if !ok || len(m.ContentParts) != 0 || !strings.HasPrefix(m.Content, "Execution result:\n") {
				continue
			}
			old, found := seen[k]
			if found && old.full == m.Content {
				old.repeats++
				seen[k] = old
				if len(m.Content) > 96 || old.repeats >= 2 {
					m.Content = fmt.Sprintf("Same result as tool call %s. Avoid repeated checks; wait for completion or change approach.", messages[old.index].ToolCallID)
				}
				continue
			}
			seen[k] = observation{index: i, full: m.Content}
			if found && k.name == "file_read__read" {
				m.Content = appendedLines(old.full, m.Content)
			}
		}
	}
}

// Only a complete single-range read can be a base for a growing log.
// Compare the actual numbered lines, so rewrites and rotations stay visible.
func appendedLines(before, after string) string {
	const suffix = "\n\nSummary: succeeded=1 failed=0 total=1"
	split := func(text string) (string, string) {
		if !strings.HasSuffix(text, suffix) || strings.Contains(text, "[truncated;") {
			return "", ""
		}
		parts := strings.SplitN(strings.TrimSuffix(text, suffix), "\n", 5)
		if len(parts) != 5 || !strings.HasPrefix(parts[1], "File: ") || !strings.HasPrefix(parts[3], "Range 1 lines 1-") {
			return "", ""
		}
		return strings.Join(parts[:4], "\n") + "\n", parts[4]
	}
	_, base := split(before)
	header, lines := split(after)
	if len(base) < 256 || !strings.HasPrefix(lines, base+"\n") {
		return after
	}
	return header + "[Previously read lines unchanged; appended lines only]\n" + strings.TrimPrefix(lines[len(base):], "\n") + suffix
}
