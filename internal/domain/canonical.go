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

func CanonicalMessage(m ChatMessage) ChatMessage {
	m.ToolCalls = slices.Clone(m.ToolCalls)
	for i := range m.ToolCalls {
		m.ToolCalls[i].Arguments = CanonicalToolArguments(m.ToolCalls[i].Arguments)
	}
	return m
}
