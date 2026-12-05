package chat

import (
	"errors"
	"testing"

	"slimebot/internal/domain"
	llmsvc "slimebot/internal/services/llm"
)

func historyRow(messageID, content string) llmsvc.ChatMessage {
	return llmsvc.ChatMessage{Role: "user", Content: content, SourceMessageID: messageID}
}

func imageAttachment(name, hash string) domain.MessageAttachment {
	return domain.MessageAttachment{ID: name, Name: name, Category: attachmentCategoryImage, ContentHash: hash, MimeType: "image/png"}
}

func TestReplayRetainedImagesAttachesTheNewestThree(t *testing.T) {
	byMessage := map[string][]domain.MessageAttachment{
		"m1": {imageAttachment("one.png", "hash1")},
		"m2": {imageAttachment("two.png", "hash2")},
		"m3": {imageAttachment("three.png", "hash3")},
		"m4": {imageAttachment("four.png", "hash4")},
	}
	messages := []llmsvc.ChatMessage{
		{Role: "system", Content: "system"},
		historyRow("m1", "first"),
		{Role: "assistant", Content: "ok"},
		historyRow("m2", "second"),
		historyRow("m3", "third"),
		historyRow("m4", "fourth"),
	}
	raw := tinyPNGBytes(t)
	read := func(_ string, _, _ string) ([]byte, error) { return raw, nil }

	result := replayRetainedImages(messages, byMessage, "session", read, 3)
	if len(result[1].ContentParts) != 0 {
		t.Fatalf("oldest image must stay text, got %#v", result[1].ContentParts)
	}
	for _, index := range []int{3, 4, 5} {
		parts := result[index].ContentParts
		if len(parts) != 2 || parts[0].Type != llmsvc.ChatMessageContentPartTypeText || parts[1].Type != llmsvc.ChatMessageContentPartTypeImage {
			t.Fatalf("row %d parts = %#v, want text + image", index, parts)
		}
		if parts[0].Text != messages[index].Content {
			t.Fatalf("row %d text = %q, want %q", index, parts[0].Text, messages[index].Content)
		}
	}
	if len(messages[5].ContentParts) != 0 {
		t.Fatalf("input messages must not be mutated")
	}
}

func TestReplayRetainedImagesCountsLiveImagesAndSkipsMissingBytes(t *testing.T) {
	byMessage := map[string][]domain.MessageAttachment{
		"m1": {imageAttachment("one.png", "hash1")},
		"m2": {imageAttachment("two.png", "hash2")},
		"m3": {imageAttachment("three.png", "hash3")},
	}
	messages := []llmsvc.ChatMessage{
		historyRow("m1", "first"),
		historyRow("m2", "second"),
		historyRow("m3", "third"),
		{Role: "user", Content: "now", ContentParts: []llmsvc.ChatMessageContentPart{
			{Type: llmsvc.ChatMessageContentPartTypeText, Text: "now"},
			{Type: llmsvc.ChatMessageContentPartTypeImage, ImageURL: "data:image/png;base64,AAAA"},
		}},
	}
	raw := tinyPNGBytes(t)
	read := func(_ string, hash, _ string) ([]byte, error) {
		if hash == "hash2" {
			return nil, errors.New("gone")
		}
		return raw, nil
	}

	result := replayRetainedImages(messages, byMessage, "session", read, 3)
	// The live image and two history images fit the window, so m1 drops out and m2 keeps its text.
	if len(result[0].ContentParts) != 0 {
		t.Fatalf("oldest history image must stay text, got %#v", result[0].ContentParts)
	}
	if len(result[1].ContentParts) != 0 {
		t.Fatalf("image with missing bytes must stay text, got %#v", result[1].ContentParts)
	}
	if len(result[2].ContentParts) != 2 {
		t.Fatalf("newest history image should be replayed, got %#v", result[2].ContentParts)
	}
	if len(result[3].ContentParts) != 2 || result[3].ContentParts[1].ImageURL != "data:image/png;base64,AAAA" {
		t.Fatalf("live image must stay untouched, got %#v", result[3].ContentParts)
	}
}

func TestReplayRetainedImagesIgnoresUnsupportedOrOversizedBytes(t *testing.T) {
	byMessage := map[string][]domain.MessageAttachment{
		"m1": {imageAttachment("one.png", "hash1")},
		"m2": {imageAttachment("two.png", "hash2")},
	}
	messages := []llmsvc.ChatMessage{historyRow("m1", "first"), historyRow("m2", "second")}
	read := func(_ string, hash, _ string) ([]byte, error) {
		if hash == "hash1" {
			return []byte("plain text, not an image"), nil
		}
		return append(tinyPNGBytes(t), make([]byte, maxInlineImageBytes+1)...), nil
	}
	result := replayRetainedImages(messages, byMessage, "session", read, 3)
	for index := range result {
		if len(result[index].ContentParts) != 0 {
			t.Fatalf("row %d must stay text, got %#v", index, result[index].ContentParts)
		}
	}
	if got := replayRetainedImages(messages, byMessage, "session", read, 0); len(got[0].ContentParts) != 0 {
		t.Fatalf("keep=0 must disable replay")
	}
	if got := replayRetainedImages(messages, nil, "session", read, 3); len(got[0].ContentParts) != 0 {
		t.Fatalf("no attachments must disable replay")
	}
}
