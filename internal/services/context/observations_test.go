package contextsvc

import (
	"errors"
	"strings"
	"testing"

	"slimebot/internal/services/llm"
)

func TestCompactObservationsKeepsPairingAndFreshResults(t *testing.T) {
	var msgs []llm.ChatMessage
	add := func(id, name, content string) {
		msgs = append(msgs, llm.ChatMessage{Role: "assistant", ToolCalls: []llm.ToolCallInfo{{ID: id, Name: name, Arguments: "{}"}}}, llm.ChatMessage{Role: "tool", ToolCallID: id, Content: content})
	}
	first := "Execution result:\nFile: log\nTotal lines: 1\nRange 1 lines 1-1:\n     1\t" + strings.Repeat("abc", 180)
	suffix := "\n\nSummary: succeeded=1 failed=0 total=1"
	next := strings.Replace(strings.Replace(first, "lines: 1", "lines: 2", 1), "1-1:", "1-2:", 1) + "\n     2\tnew line" + suffix
	add("one", "file_read__read", first+suffix)
	add("two", "file_read__read", first+suffix)
	add("three", "file_read__read", next)
	add("four", "file_read__read", first+"modified"+suffix)
	add("five", "exec__run", first+suffix)
	add("six", "exec__run", first+suffix)
	msgs = append(msgs, llm.ChatMessage{Role: "user", Content: "read again"})
	add("seven", "file_read__read", first+suffix)
	compactObservations(msgs)
	if err := validatePairing(msgs); err != nil {
		t.Fatal(err)
	}
	if msgs[1].Content != first+suffix || !strings.Contains(msgs[3].Content, "call one") || !strings.Contains(msgs[5].Content, "new line") || strings.Contains(msgs[5].Content, "abc") || msgs[7].Content != first+"modified"+suffix || msgs[11].Content != first+suffix || msgs[14].Content != first+suffix {
		t.Fatalf("unexpected projection %+v", msgs)
	}
}

func TestQuotaStopsRetriesAndFallsBackToLocalHistory(t *testing.T) {
	provider := &scriptedSummaryProvider{steps: []func(int, llm.ModelRuntimeConfig, []llm.ChatMessage, llm.StreamCallbacks) (*llm.StreamResult, error){
		func(_ int, _ llm.ModelRuntimeConfig, _ []llm.ChatMessage, cb llm.StreamCallbacks) (*llm.StreamResult, error) {
			if !cb.DisableSDKRetries {
				t.Fatal("SDK must not retry quota errors")
			}
			return nil, errors.New("429 Too Many Requests: insufficient_quota")
		},
	}}
	history := longHistory()
	run := Ephemeral(llm.NewFactory(provider), history)
	p, err := run.Prepare(t.Context(), config(), nil, false)
	if err != nil || provider.calls != 1 || !p.Compacted || p.InputTokens > p.Budget.HardInput || p.Messages[len(p.Messages)-1].Content != history[len(history)-1].Content {
		t.Fatalf("err=%v calls=%d compacted=%v tokens=%d", err, provider.calls, p.Compacted, p.InputTokens)
	}
	if _, err := run.Prepare(t.Context(), config(), nil, false); err != nil || provider.calls != 1 {
		t.Fatalf("cooldown failed: %v calls=%d", err, provider.calls)
	}
}
