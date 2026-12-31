package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	DefaultMaxModelRetries = 5
	maxModelBackoff        = 30 * time.Second
	maxRetryAfter          = 60 * time.Second
)

// RetryableStatusError preserves the provider's error and the HTTP retry metadata.
// The retry policy decides whether a given status is eligible for a retry.
type RetryableStatusError struct {
	StatusCode int
	RetryAfter string
	Err        error
}

func (e *RetryableStatusError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

func (e *RetryableStatusError) Unwrap() error { return e.Err }

// WithRetryStatus retains the original error text, including errors from SDKs
// that could not decode an upstream error response.
func WithRetryStatus(err error, response *http.Response) error {
	if err == nil || response == nil || response.StatusCode < 400 {
		return err
	}
	return &RetryableStatusError{StatusCode: response.StatusCode, RetryAfter: response.Header.Get("Retry-After"), Err: err}
}

// ParseRetryAfter accepts both HTTP-date and delta-seconds. Values larger than
// the retry policy permits are capped before they can overflow a duration.
func ParseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil {
		return time.Duration(min(seconds, uint64(maxRetryAfter/time.Second))) * time.Second
	} else if errors.Is(err, strconv.ErrRange) {
		return maxRetryAfter
	}
	if at, err := http.ParseTime(value); err == nil {
		return min(maxRetryAfter, max(0, at.Sub(now)))
	}
	return 0
}

// ModelRetryDelay returns the delay for a one-based retry number.
func ModelRetryDelay(attempt int, retryAfter time.Duration) time.Duration {
	return modelRetryDelay(attempt, retryAfter, rand.Float64())
}

func modelRetryDelay(attempt int, retryAfter time.Duration, random float64) time.Duration {
	base := min(time.Second<<uint(min(max(attempt, 1), 6)-1), maxModelBackoff)
	backoff := min(maxModelBackoff, time.Duration(float64(base)*(0.8+0.4*random)))
	return max(backoff, min(retryAfter, maxRetryAfter))
}

var temporaryProviderCode = regexp.MustCompile(`\b(?:unavailable|internal)\b`)

// IsQuotaExhausted distinguishes explicit billing failures from temporary
// throttling. A bare HTTP 429 remains retryable.
func IsQuotaExhausted(err error) bool {
	return err != nil && containsAnyPhrase(strings.ToLower(err.Error()), []string{
		"insufficient_quota", "billing_hard_limit_reached", "free usage limit reached", "insufficient balance",
	})
}

// ClassifyRetryError only returns fixed labels or standard HTTP status text for
// display. Provider messages can contain credentials or arbitrary markup.
func ClassifyRetryError(ctx context.Context, err error) (retryable bool, reason string, statusCode int, retryAfter time.Duration) {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return false, "", 0, 0
	}
	var upstream *RetryableStatusError
	if errors.As(err, &upstream) {
		statusCode = upstream.StatusCode
		retryAfter = ParseRetryAfter(upstream.RetryAfter, time.Now())
	}
	message := strings.ToLower(err.Error())
	if IsQuotaExhausted(err) || IsContextWindowExceeded(ClassifyContextError(err)) || IsImagePayloadRejected(err) || containsAnyPhrase(message, []string{
		"invalid_api_key", "invalid api key", "incorrect api key", "api key not valid", "authentication_error",
		"model_not_found", "model not found", "model does not exist", "prompt too long", "input too long",
		"refusal", "model refused", "content_filter", "content filter", "blocked the prompt", "safety policy",
	}) {
		return false, "", statusCode, retryAfter
	}
	if statusCode != 0 {
		label := http.StatusText(statusCode)
		switch statusCode {
		case 408, 409, 500, 502, 503, 504:
		case 429:
			label = "Rate Limit"
		case 520, 521, 522, 523, 524:
			label = "Upstream Connection Error"
		case 529:
			label = "Overloaded"
		default:
			return false, "", statusCode, retryAfter
		}
		return true, fmt.Sprintf("HTTP %d %s", statusCode, label), statusCode, retryAfter
	}

	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), containsAnyPhrase(message, []string{
		"unexpected end of json input",
		"stream ended before completion", "stream ended before message completion", "stream ended without a completion", "stream returned no candidate",
	}):
		return true, "Connection closed early", 0, 0
	case errors.Is(err, syscall.ECONNRESET), strings.Contains(message, "connection reset"):
		return true, "Connection reset", 0, 0
	case errors.Is(err, syscall.ECONNREFUSED), strings.Contains(message, "connection refused"):
		return true, "Connection refused", 0, 0
	case errors.Is(err, syscall.EPIPE), strings.Contains(message, "broken pipe"):
		return true, "Connection closed", 0, 0
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.Timeout() || dnsErr.Temporary() {
			return true, "Temporary DNS failure", 0, 0
		}
		return false, "", 0, 0
	}
	// http.Client wraps both transport failures and request validation errors in url.Error.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
		message = strings.ToLower(err.Error())
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		if networkErr.Timeout() {
			return true, "Network timeout", 0, 0
		}
		return true, "Network error", 0, 0
	}
	switch {
	case strings.Contains(message, "tls handshake timeout"):
		return true, "Network timeout", 0, 0
	case strings.Contains(message, "temporary failure in name resolution"):
		return true, "Temporary DNS failure", 0, 0
	case containsAnyPhrase(message, []string{"rate_limit", "rate limit", "resource_exhausted"}):
		return true, "Rate limit", 0, 0
	case containsAnyPhrase(message, []string{"overloaded", "high demand"}):
		return true, "Model overloaded", 0, 0
	case containsAnyPhrase(message, []string{"server_error", "api_error", "try again"}), temporaryProviderCode.MatchString(message):
		return true, "Model service temporarily unavailable", 0, 0
	}
	return false, "", 0, 0
}
