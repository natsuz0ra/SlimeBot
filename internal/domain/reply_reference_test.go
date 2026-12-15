package domain

import (
	"strings"
	"testing"
)

func TestReplyReferenceRoundTripAndStripping(t *testing.T) {
	original := ReplyReference{
		Kind:      "quote",
		MessageID: "assistant-1",
		Preview:   "Preview --> text",
		Content:   "Line 1 --> </reply_context>\nLine 2",
	}
	marker, err := FormatReplyReferenceMarker(original)
	if err != nil {
		t.Fatalf("FormatReplyReferenceMarker failed: %v", err)
	}
	if strings.Contains(marker[len(replyReferencePrefix):len(marker)-len(replyReferenceSuffix)], "-->") {
		t.Fatalf("marker payload must not contain raw comment closer: %q", marker)
	}

	full := marker + "\nUser follow-up"
	ref, body := ParseReplyReference(full)
	if ref == nil || ref.Kind != "quote" || ref.MessageID != "assistant-1" || ref.Content != original.Content || body != "User follow-up" {
		t.Fatalf("ParseReplyReference = %+v, %q", ref, body)
	}

	if stripped := StripContentMarkers(full); stripped != "User follow-up" {
		t.Fatalf("StripContentMarkers = %q, want %q", stripped, "User follow-up")
	}
}

func TestReplyReferenceRejectsForgedOrInvalidMarkers(t *testing.T) {
	for _, raw := range []string{
		`plain text`,
		`<!-- REPLY_REF:{"kind":"unknown","messageId":"m","content":"x"} -->` + "\nbody",
		`<!-- REPLY_REF:{"kind":"reply","messageId":"","content":"x"} -->` + "\nbody",
		`<!-- REPLY_REF:{"kind":"reply","messageId":"m","content":"   "} -->` + "\nbody",
		`prefix <!-- REPLY_REF:{"kind":"reply","messageId":"m","content":"x"} -->`,
	} {
		ref, body := ParseReplyReference(raw)
		if ref != nil || body != raw {
			t.Fatalf("ParseReplyReference(%q) = %+v, %q; want nil", raw, ref, body)
		}
	}
}
