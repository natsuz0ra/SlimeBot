package llm

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsImagePayloadRejected(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "vision not supported", err: errors.New("400 Bad Request: this model does not support image input"), want: true},
		{name: "invalid image url", err: errors.New(`POST "/v1/chat": 400 Bad Request {"error":{"message":"Invalid image_url in content part"}}`), want: true},
		{name: "payload too large", err: errors.New("413 Request Entity Too Large: image exceeds the maximum size"), want: true},
		{name: "context window", err: &ContextWindowError{Err: errors.New("maximum context length is 128000 tokens, image tokens included")}, want: false},
		{name: "auth failure", err: errors.New("401 Unauthorized: invalid api key"), want: false},
		{name: "unrelated bad request", err: errors.New("400 Bad Request: invalid tool schema"), want: false},
		{name: "image mentioned without rejection", err: errors.New("connection reset while uploading image"), want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := IsImagePayloadRejected(test.err); got != test.want {
				t.Fatalf("IsImagePayloadRejected(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
	if IsImagePayloadRejected(fmt.Errorf("wrapped: %w", &ContextWindowError{Err: errors.New("image exceeds the context window")})) {
		t.Fatalf("a wrapped context-window error must not trigger image degradation")
	}
}
