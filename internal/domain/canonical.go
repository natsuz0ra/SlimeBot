package domain

import (
	"encoding/json"
	"slices"
	"strings"
)

// CanonicalToolArguments preserves JSON numbers and sorts object keys at every depth.
func CanonicalToolArguments(raw string) string {
	if !json.Valid([]byte(raw)) {
		return raw
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var value any
	if dec.Decode(&value) != nil {
		return raw
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return raw
	}
	return string(canonical)
}

// WireToolArguments returns a canonical JSON object safe to replay in provider
// history. Truncated or malformed historical tool arguments fall back to "{}"
// so strict OpenAI/MaaS/Anthropic/Gemini endpoints do not reject the session.
func WireToolArguments(raw string) string {
	canonical := strings.TrimSpace(CanonicalToolArguments(raw))
	if canonical == "" || canonical[0] != '{' || !json.Valid([]byte(canonical)) {
		return "{}"
	}
	return canonical
}

func CanonicalMessage(m ChatMessage) ChatMessage {
	m.ToolCalls = slices.Clone(m.ToolCalls)
	for i := range m.ToolCalls {
		m.ToolCalls[i].Arguments = CanonicalToolArguments(m.ToolCalls[i].Arguments)
	}
	return m
}
