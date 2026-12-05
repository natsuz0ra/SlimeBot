package chat

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	"slimebot/internal/domain"
	"slimebot/internal/logging"
	llmsvc "slimebot/internal/services/llm"
)

// replayRecentImageCount is how many of the newest images stay visible to the model on later turns.
// History rows only carry attachment metadata, so without replay a vision model loses the photo
// the user asked about one message earlier.
const replayRecentImageCount = 3

// sessionUserMessageLister is the optional store capability used to map message ids to attachments.
type sessionUserMessageLister interface {
	ListSessionUserMessages(ctx context.Context, sessionID string) ([]domain.Message, error)
}

// retainedImageReader returns retained bytes that still match their hash, or an error when they are gone or changed.
type retainedImageReader func(sessionID, contentHash, name string) ([]byte, error)

// isImageAttachmentMeta recognizes image attachments from persisted metadata, including rows saved without a category.
func isImageAttachmentMeta(attachment domain.MessageAttachment) bool {
	return attachment.Category == attachmentCategoryImage || strings.HasPrefix(normalizeImageMime(attachment.MimeType), "image/")
}

// loadReplayAttachments maps user message ids to their retained image attachments.
func (s *ChatService) loadReplayAttachments(ctx context.Context, sessionID string) map[string][]domain.MessageAttachment {
	if s.uploads == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	lister, ok := s.store.(sessionUserMessageLister)
	if !ok {
		return nil
	}
	messages, err := lister.ListSessionUserMessages(ctx, sessionID)
	if err != nil {
		logging.Warn("image_replay_load_failed", "session", sessionID, "err", err)
		return nil
	}
	byMessage := make(map[string][]domain.MessageAttachment, len(messages))
	for _, message := range messages {
		images := make([]domain.MessageAttachment, 0, len(message.Attachments))
		for _, attachment := range message.Attachments {
			if isImageAttachmentMeta(attachment) && strings.TrimSpace(attachment.ContentHash) != "" {
				images = append(images, attachment)
			}
		}
		if len(images) > 0 && strings.TrimSpace(message.ID) != "" {
			byMessage[message.ID] = images
		}
	}
	if len(byMessage) == 0 {
		return nil
	}
	return byMessage
}

// replayRetainedImages returns a wire copy of messages where the newest keep images of earlier
// user turns are re-attached as image parts. Images already inline in the request hold a slot too,
// so the current turn's photos are never pushed out by history. The input slice is not modified.
func replayRetainedImages(messages []llmsvc.ChatMessage, byMessage map[string][]domain.MessageAttachment, sessionID string, read retainedImageReader, keep int) []llmsvc.ChatMessage {
	if keep <= 0 || len(byMessage) == 0 || read == nil {
		return messages
	}
	type slot struct {
		messageIndex int
		attachment   domain.MessageAttachment
		live         bool
	}
	slots := make([]slot, 0, keep*2)
	for index, message := range messages {
		if message.Role != "user" {
			continue
		}
		if len(message.ContentParts) > 0 {
			for _, part := range message.ContentParts {
				if part.Type == llmsvc.ChatMessageContentPartTypeImage {
					slots = append(slots, slot{messageIndex: index, live: true})
				}
			}
			continue
		}
		if message.SourceMessageID == "" {
			continue
		}
		for _, attachment := range byMessage[message.SourceMessageID] {
			slots = append(slots, slot{messageIndex: index, attachment: attachment})
		}
	}
	if len(slots) <= keep {
		return messages
	}
	cutoff := len(slots) - keep
	rebuilt := make(map[int][]llmsvc.ChatMessageContentPart)
	for index, item := range slots {
		if index < cutoff || item.live {
			continue
		}
		data, err := read(sessionID, item.attachment.ContentHash, item.attachment.Name)
		if err != nil {
			// Missing or changed bytes keep the metadata text; the model still sees the file name.
			continue
		}
		mimeType := normalizeImageMime(http.DetectContentType(data))
		if !isInlineImageMime(mimeType) || len(data) > maxInlineImageBytes {
			continue
		}
		rebuilt[item.messageIndex] = append(rebuilt[item.messageIndex], llmsvc.ChatMessageContentPart{
			Type:     llmsvc.ChatMessageContentPartTypeImage,
			ImageURL: fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(data)),
		})
	}
	if len(rebuilt) == 0 {
		return messages
	}
	result := append([]llmsvc.ChatMessage{}, messages...)
	for index, images := range rebuilt {
		message := messages[index]
		parts := make([]llmsvc.ChatMessageContentPart, 0, len(images)+1)
		if strings.TrimSpace(message.Content) != "" {
			parts = append(parts, llmsvc.ChatMessageContentPart{Type: llmsvc.ChatMessageContentPartTypeText, Text: message.Content})
		}
		message.ContentParts = append(parts, images...)
		result[index] = message
	}
	return result
}
