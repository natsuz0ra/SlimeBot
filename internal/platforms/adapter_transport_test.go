package platforms

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPlatformJSONPreservesStatusAndBoundsSanitizedRejection(t *testing.T) {
	const token, secret, queryKey = "mock-access-token", "mock-client-secret", "mock-query-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 40054005,
			"message": "URL rejected: https://example.test/" + queryKey + " Q " + token + " " + secret + " " + queryKey + "\n" + strings.Repeat("测", 220)})
	}))
	defer server.Close()
	err := PlatformJSON(t.Context(), server.Client(), http.MethodPost, server.URL+"?key="+queryKey, Bearer(token),
		map[string]string{"clientSecret": secret}, nil)
	var status PlatformHTTPError
	var rejection *PlatformResponseError
	if !errors.As(err, &status) || int(status) != http.StatusBadRequest || !errors.As(err, &rejection) {
		t.Fatalf("error = %v, status = %d", err, status)
	}
	if err.Error() != status.Error() || rejection.Code != 40054005 || !strings.HasPrefix(rejection.BodySnippet, "URL rejected") ||
		len(rejection.BodySnippet) > 512 || !utf8.ValidString(rejection.BodySnippet) {
		t.Fatalf("rejection = %#v", rejection)
	}
	for _, sensitive := range []string{token, secret, queryKey, "example.test", "\n"} {
		if strings.Contains(rejection.BodySnippet, sensitive) {
			t.Fatalf("message contains %q: %s", sensitive, rejection.BodySnippet)
		}
	}
}

func TestRetryWithFreshToken(t *testing.T) {
	for _, tc := range []struct {
		name              string
		rejectReplacement bool
		wantCachedToken   string
	}{
		{name: "invalidates replacement", rejectReplacement: true, wantCachedToken: "3"},
		{name: "keeps replacement", wantCachedToken: "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			var token ExpiringToken
			fetches := 0
			access := func(ctx context.Context) (string, error) {
				return token.Get(ctx, func(context.Context) (string, time.Duration, error) {
					fetches++
					return strconv.Itoa(fetches), time.Hour, nil
				})
			}
			sendErr := errors.New("provider rejected token")
			attempts := 0
			err := token.RetryWithFreshToken(ctx, access, func(value string, retrying bool) (bool, error) {
				attempts++
				if retrying != (attempts == 2) || value != strconv.Itoa(attempts) {
					t.Fatalf("attempt %d used token %q with retrying=%t", attempts, value, retrying)
				}
				return !retrying || tc.rejectReplacement, sendErr
			})
			if err != sendErr || attempts != 2 {
				t.Fatalf("got error %v after %d attempts, want %v after 2 attempts", err, attempts, sendErr)
			}
			if got, err := access(ctx); err != nil || got != tc.wantCachedToken {
				t.Fatalf("got token %q, error %v, want token %q", got, err, tc.wantCachedToken)
			}
		})
	}
}
