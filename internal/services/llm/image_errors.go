package llm

import (
	"errors"
	"strings"
)

// imageHintPhrases name the part of the request a provider complained about.
var imageHintPhrases = []string{"image", "vision", "multimodal", "data:image", "inline_data", "media_type", "base64"}

// imageRejectPhrases mark the complaint as a rejection of that content rather than a transport or auth failure.
var imageRejectPhrases = []string{
	"not support", "unsupported", "does not support", "do not support", "invalid", "must be", "not allowed",
	"too large", "exceed", "payload", "request entity too large", "content type", "format", "cannot", "unable",
	"not a valid", "unrecognized", "bad request",
}

// IsImagePayloadRejected reports whether a provider refused the image content of the request.
// It never claims context-window overflow, which has its own recovery path.
// Callers use it to retry with smaller images and finally with text only, so a false positive
// costs one extra request, while a false negative only loses the automatic degradation.
func IsImagePayloadRejected(err error) bool {
	if err == nil || IsContextWindowExceeded(err) {
		return false
	}
	var contextErr *ContextWindowError
	if errors.As(err, &contextErr) {
		return false
	}
	text := strings.ToLower(err.Error())
	return containsAnyPhrase(text, imageHintPhrases) && containsAnyPhrase(text, imageRejectPhrases)
}

func containsAnyPhrase(text string, phrases []string) bool {
	for _, phrase := range phrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}
