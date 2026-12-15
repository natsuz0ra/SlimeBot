package domain

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

const (
	replyReferencePrefix  = "<!-- REPLY_REF:"
	replyReferenceSuffix  = " -->"
	replyReferencePattern = replyReferencePrefix + `([^\r\n]*?)` + replyReferenceSuffix
)

var replyReferenceRegex = regexp.MustCompile(`^` + replyReferencePattern + `(?:\r?\n|$)`)

// ReplyReference identifies an earlier assistant message and stores its bounded excerpt.
type ReplyReference struct {
	Kind      string `json:"kind"`
	MessageID string `json:"messageId"`
	Preview   string `json:"preview"`
	Content   string `json:"content"`
}

// ParseReplyReference recognizes a structured marker on the first line only.
func ParseReplyReference(content string) (ref *ReplyReference, cleanBody string) {
	if !strings.HasPrefix(content, replyReferencePrefix) {
		return nil, content
	}
	match := replyReferenceRegex.FindStringSubmatch(content)
	var parsed ReplyReference
	if match == nil || strings.Contains(match[1], "-->") ||
		json.Unmarshal([]byte(match[1]), &parsed) != nil || !parsed.normalize() {
		return nil, content
	}
	return &parsed, content[len(match[0]):]
}

// FormatReplyReferenceMarker returns one comment line without a trailing newline.
func FormatReplyReferenceMarker(ref ReplyReference) (string, error) {
	if !ref.normalize() {
		return "", errors.New("invalid reply reference")
	}
	// Marshal escapes both angle brackets so the payload cannot end the comment.
	payload, err := json.Marshal(ref)
	if err != nil {
		return "", err
	}
	return replyReferencePrefix + string(payload) + replyReferenceSuffix, nil
}

func (ref *ReplyReference) normalize() bool {
	if strings.TrimSpace(ref.MessageID) == "" {
		return false
	}
	switch ref.Kind {
	case "reply":
		ref.Content = limitReplyExcerpt(strings.Join(strings.Fields(ref.Content), " "), 160)
	case "quote":
		ref.Content = strings.TrimSpace(ref.Content)
		runes := []rune(ref.Content)
		if len(runes) > 600 {
			const marker, limit = " … ", 600
			const available = limit - 3 // Rune count of marker.
			const head = (available*65 + 99) / 100
			const tail = available - head
			ref.Content = strings.TrimSpace(string(runes[:head])) + marker + strings.TrimSpace(string(runes[len(runes)-tail:]))
		}
	default:
		return false
	}
	if ref.Content == "" {
		return false
	}
	preview := strings.Join(strings.Fields(ref.Preview), " ")
	if preview == "" {
		preview = strings.Join(strings.Fields(ref.Content), " ")
	}
	ref.Preview = limitReplyExcerpt(preview, 100)
	return true
}

func limitReplyExcerpt(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}
