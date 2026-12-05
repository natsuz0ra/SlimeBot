package llm

import (
	"errors"
	"net/http"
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

var imageRejectStatusCodes = []string{
	"400", "413", "415", "422", "500", "502",
	http.StatusText(http.StatusBadRequest), http.StatusText(http.StatusRequestEntityTooLarge),
	http.StatusText(http.StatusUnsupportedMediaType), http.StatusText(http.StatusUnprocessableEntity),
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
	if !containsAnyPhrase(text, imageHintPhrases) || !containsAnyPhrase(text, imageRejectPhrases) {
		return false
	}
	return true
}

// HasImageRejectStatus reports whether the error text carries an HTTP status that image rejections use.
// It only narrows a positive IsImagePayloadRejected result for callers that want to be stricter.
func HasImageRejectStatus(err error) bool {
	if err == nil {
		return false
	}
	return containsAnyPhrase(strings.ToLower(err.Error()), imageRejectStatusCodes)
}

func containsAnyPhrase(text string, phrases []string) bool {
	for _, phrase := range phrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}
