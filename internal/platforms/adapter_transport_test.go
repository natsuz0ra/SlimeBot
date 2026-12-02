package platforms

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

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
