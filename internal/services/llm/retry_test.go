package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"testing"
	"time"
)

func TestClassifyModelRetryStatus(t *testing.T) {
	for _, status := range []int{408, 409, 429, 500, 502, 503, 504, 520, 521, 522, 523, 524, 529, 400, 401, 403, 404, 422, 501} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			body := errors.New("<html>try again with sk-secret</html>")
			upstream := WithRetryStatus(body, &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"3"}}})
			if upstream.Error() != body.Error() || !errors.Is(upstream, body) {
				t.Fatal("HTTP metadata changed the provider error")
			}
			ok, reason, code, delay := ClassifyRetryError(context.Background(), fmt.Errorf("wrapped: %w", upstream))
			want := status == 408 || status == 409 || status == 429 || (status >= 500 && status != 501)
			if ok != want || code != status || delay != 3*time.Second {
				t.Fatalf("classification = (%t, %q, %d, %s)", ok, reason, code, delay)
			}
			labels := map[int]string{429: "Rate Limit", 520: "Upstream Connection Error", 521: "Upstream Connection Error", 522: "Upstream Connection Error", 523: "Upstream Connection Error", 524: "Upstream Connection Error", 529: "Overloaded"}
			label := labels[status]
			if label == "" {
				label = http.StatusText(status)
			}
			if want && reason != fmt.Sprintf("HTTP %d %s", status, label) {
				t.Fatalf("unexpected retry reason %q", reason)
			}
		})
	}
}

func TestClassifyModelRetryTransportAndStreamErrors(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	truncatedFrame := json.Unmarshal([]byte(`{"type":"content_block_delta"`), new(map[string]any))
	for _, tt := range []struct {
		name   string
		err    error
		reason string
	}{
		{"quota exhausted", WithRetryStatus(errors.New("insufficient_quota"), &http.Response{StatusCode: 429}), ""},
		{"eof", io.EOF, "Connection closed early"},
		{"incomplete", io.ErrUnexpectedEOF, "Connection closed early"},
		{"truncated JSON frame", truncatedFrame, "Connection closed early"},
		{"truncated JSON on bad request", WithRetryStatus(truncatedFrame, &http.Response{StatusCode: 400}), ""},
		{"malformed JSON", json.Unmarshal([]byte(`{"type":!}`), new(map[string]any)), ""},
		{"reset", syscall.ECONNRESET, "Connection reset"},
		{"refused", syscall.ECONNREFUSED, "Connection refused"},
		{"pipe", syscall.EPIPE, "Connection closed"},
		{"timeout", context.DeadlineExceeded, "Network timeout"},
		{"tls", errors.New("net/http: TLS handshake timeout"), "Network timeout"},
		{"temporary dns", &net.DNSError{IsTemporary: true}, "Temporary DNS failure"},
		{"permanent dns", &net.DNSError{IsNotFound: true}, ""},
		{"malformed url", &url.Error{Op: "Post", URL: "https://internal.example", Err: errors.New("invalid URL")}, ""},
		{"rate limit", errors.New("rate_limit reached for sk-secret"), "Rate limit"},
		{"Gemini quota", errors.New("RESOURCE_EXHAUSTED"), "Rate limit"},
		{"overload", errors.New("Model is facing high demand"), "Model overloaded"},
		{"Gemini unavailable", errors.New("UNAVAILABLE"), "Model service temporarily unavailable"},
		{"internal", errors.New("INTERNAL"), "Model service temporarily unavailable"},
		{"auth", errors.New("Invalid API key, try again"), ""},
		{"missing model", errors.New("model_not_found, try again"), ""},
		{"refusal", errors.New("content_filter, try again"), ""},
		{"context window", errors.New("prompt is too long, try again"), ""},
		{"image", &RetryableStatusError{StatusCode: 500, Err: errors.New("image payload too large")}, ""},
		{"canceled", context.Canceled, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ok, reason, _, _ := ClassifyRetryError(context.Background(), fmt.Errorf("wrapped: %w", tt.err))
			if ok != (tt.reason != "") || reason != tt.reason {
				t.Fatalf("got (%t, %q), want reason %q", ok, reason, tt.reason)
			}
		})
	}
	if ok, _, _, _ := ClassifyRetryError(canceled, io.EOF); ok {
		t.Fatal("canceled context allowed a retry")
	}
}

func TestModelRetryDelay(t *testing.T) {
	var previousUpper time.Duration
	for attempt := 1; attempt <= DefaultMaxModelRetries; attempt++ {
		base := time.Second << uint(attempt-1)
		lower, upper := modelRetryDelay(attempt, 0, 0), modelRetryDelay(attempt, 0, 1)
		if lower != base*8/10 || upper != base*12/10 || lower <= previousUpper {
			t.Fatalf("retry %d uses [%s, %s]; base %s, previous upper bound %s", attempt, lower, upper, base, previousUpper)
		}
		previousUpper = upper
	}
	for _, tt := range []struct {
		attempt    int
		retryAfter time.Duration
		want       time.Duration
	}{
		{4, time.Second, 8 * time.Second},
		{2, 15 * time.Second, 15 * time.Second},
		{20, 0, 30 * time.Second},
		{2, time.Hour, time.Minute},
	} {
		if got := modelRetryDelay(tt.attempt, tt.retryAfter, 0.5); got != tt.want {
			t.Errorf("retry %d with Retry-After %s = %s, want %s", tt.attempt, tt.retryAfter, got, tt.want)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)
	for _, tt := range []struct {
		value string
		want  time.Duration
	}{
		{" 7 ", 7 * time.Second},
		{"0", 0},
		{"-3", 0},
		{"", 0},
		{"bogus", 0},
		{"99999999999999999999999999", time.Minute},
		{now.Add(12 * time.Second).Format(http.TimeFormat), 12 * time.Second},
		{now.Add(time.Hour).Format(http.TimeFormat), time.Minute},
		{now.Add(-time.Second).Format(http.TimeFormat), 0},
	} {
		if got := ParseRetryAfter(tt.value, now); got != tt.want {
			t.Errorf("ParseRetryAfter(%q) = %s, want %s", tt.value, got, tt.want)
		}
	}
}
