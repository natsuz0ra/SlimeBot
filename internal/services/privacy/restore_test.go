package privacy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"strings"
	"testing"
	"time"

	"slimebot/internal/services/llm"
)

func TestRestoreRewrittenAndStreamed(t *testing.T) {
	s, _, ctx := setup(t)
	c, _ := s.GetConfig(ctx)
	tx, _ := s.begin(ctx, c, true)
	const value = "a/b & <quoted>\""
	p, err := tx.placeholder("API_KEY", value)
	if err != nil || len(p) != len("{{SB_API_KEY_}}")+20 {
		t.Fatal(p, err)
	}
	body := p[2 : len(p)-2]
	for input, want := range map[string]string{
		p: value, body: value, "{" + body + "}": value, "{{ " + strings.ToLower(body) + " }": value, "{" + strings.ToUpper(body) + "}}": value,
		"{{" + body: value, body + "}}": value,
		"%7B%7B%20" + body + "%20%7d%7d":       url.PathEscape(value),
		"&#123;&#123;" + body + "&#125;&#125;": html.EscapeString(value),
		"&lbrace;" + body + "&rbrace;":         html.EscapeString(value),
	} {
		got, err := tx.restore(input)
		if err != nil || got != want {
			t.Errorf("input %q: %q %v", input, got, err)
		}
		var buf strings.Builder
		stream := restoreStream{tx: tx, emit: func(s string) error { buf.WriteString(s); return nil }}
		for _, b := range []byte("[" + input + "]") {
			if err := stream.Write(string([]byte{b})); err != nil {
				t.Fatal(err)
			}
		}
		if err := stream.Finish(); err != nil || buf.String() != "["+want+"]" {
			t.Errorf("stream %q: %q %v", input, buf.String(), err)
		}
	}
	for _, bad := range []string{"x" + body, body + "a", body[:len(body)-1], "{{SB_API_KEY_bad}}", "{{" + body + "ab}}"} {
		if got, err := tx.restore(bad); err == nil || got != bad {
			t.Errorf("accepted %q as %q", bad, got)
		}
	}
}

func TestRestoreMixedBatch(t *testing.T) {
	s, _, ctx := setup(t)
	input := []llm.ChatMessage{{Role: "system", Content: "original"}, {Role: "user", Content: "password: Secret123abc"}}
	next := fakeProvider{run: func(_ context.Context, _ llm.ModelRuntimeConfig, m []llm.ChatMessage, _ []llm.ToolDef, _ llm.StreamCallbacks) (*llm.StreamResult, error) {
		if len(m) != 2 || !strings.Contains(m[0].Content, placeholderNote) {
			t.Fatal("missing system instructions")
		}
		p := placeholderRE.FindString(m[1].Content)
		if p == "" {
			t.Fatal("missing placeholder")
		}
		calls := []llm.ToolCallInfo{
			{ID: "a", Name: "exec", Arguments: `{"command":"` + p + `","nested":["{{SB_PASSWORD_deadbeef}}"]}`},
			{ID: "b", Name: "exec", Arguments: `{"command":"` + p[1:len(p)-1] + `"}`},
			{ID: "c", Name: "exec", Arguments: `{"` + p + `":1}`},
		}
		return &llm.StreamResult{Type: llm.StreamResultToolCalls, ToolCalls: calls, AssistantMessage: llm.ChatMessage{ToolCalls: calls}}, nil
	}}
	res, err := s.Wrap(next).StreamChatWithTools(ctx, llm.ModelRuntimeConfig{}, input, nil, llm.StreamCallbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if input[0].Content != "original" {
		t.Fatal("changed history")
	}
	for _, calls := range [][]llm.ToolCallInfo{res.ToolCalls, res.AssistantMessage.ToolCalls} {
		if len(calls) != 3 || !calls[0].PrivacyRejected || calls[0].Arguments != "{}" || !calls[2].PrivacyRejected || calls[1].PrivacyRejected || calls[1].Arguments != `{"command":"Secret123abc"}` {
			t.Fatal("batch was not isolated")
		}
		data, _ := json.Marshal(calls[0])
		if strings.Contains(string(data), "PrivacyRejected") {
			t.Fatal("local flag serialized")
		}
	}
}

func TestLegacyMappingAndActiveTurnRetention(t *testing.T) {
	s, _, ctx := setup(t)
	c, _ := s.GetConfig(ctx)
	tx, _ := s.begin(ctx, c, true)
	h := hmac.New(sha256.New, tx.key)
	fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s", tx.scope.SessionID, "API_KEY", 0, "legacy value")
	legacy := "{{SB_API_KEY_" + hex.EncodeToString(h.Sum(nil)[:16]) + "}}"
	rebuilt, _ := tx.placeholder("API_KEY", "legacy value")
	if got, err := tx.restore(legacy); err != nil || got != "legacy value" || rebuilt == legacy {
		t.Fatal("old ID not recovered from original input")
	}
	delete(tx.values, rebuilt)
	short, _ := tx.placeholder("PERSON", "new value")
	tx.values[legacy] = entry{"legacy value", "API_KEY"}
	var err error
	tx.values, err = decodeMapping(encodeMapping(tx.values))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tx.placeholder("API_KEY", "legacy value"); err != nil || got != legacy {
		t.Fatal("legacy mapping changed")
	}
	if got, err := tx.restore(legacy + " " + short); err != nil || got != "legacy value new value" {
		t.Fatal(got, err)
	}
	done := s.BeginTurn("busy")
	if !s.activeMappingNamesLocked()[mappingName("busy")] {
		t.Fatal("active mapping missing from encrypted eviction policy")
	}
	now := time.Now()
	s.cacheScopeLocked("busy", scopeState{values: tx.values, used: now})
	for i := 1; i <= maxMappingScopes; i++ {
		s.cacheScopeLocked(fmt.Sprint(i), scopeState{used: now.Add(time.Duration(i) * time.Second)})
	}
	if s.scopes["busy"].values == nil {
		t.Fatal("evicted active turn")
	}
	done()
	s.cacheScopeLocked("next", scopeState{used: now.Add(time.Hour)})
	if _, ok := s.scopes["busy"]; ok {
		t.Fatal("completed turn still pinned")
	}
}
