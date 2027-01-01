package inference

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestWindowCacheOnlyReusesCompleteMatchingPredictions(t *testing.T) {
	var cache windowCache
	calls := 0
	run := func(ctx context.Context, ids []int) ([]float32, error) {
		calls++
		if calls == 1 {
			return nil, context.DeadlineExceeded
		}
		values := make([]float32, len(ids)*labels)
		values[labels+1] = 10
		return values, nil
	}
	ids := []int{0, 7, 2}
	if _, err := cache.predict(t.Context(), ids, run); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	first, err := cache.predict(t.Context(), ids, run)
	if err != nil || first.labels[1] != 1 || first.confidence[1] < .99 {
		t.Fatal(first, err)
	}
	again, err := cache.predict(t.Context(), ids, run)
	if err != nil || !reflect.DeepEqual(first, again) || calls != 2 {
		t.Fatal("same token window was not reused")
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if _, err := cache.predict(canceled, ids, run); !errors.Is(err, context.Canceled) {
		t.Fatal("cache hit ignored cancellation")
	}
	ids[1]++
	if _, err := cache.predict(t.Context(), ids, run); err != nil || calls != 3 {
		t.Fatal("changed window reused old scores")
	}
	var other windowCache
	if _, err := other.predict(t.Context(), ids, run); err != nil || calls != 4 {
		t.Fatal("cache escaped model lifetime")
	}
}

func TestWindowCacheBound(t *testing.T) {
	var cache windowCache
	calls := 0
	run := func(context.Context, []int) ([]float32, error) { calls++; return make([]float32, 3*labels), nil }
	for i := 0; i <= maxCachedWindows; i++ {
		if _, err := cache.predict(t.Context(), []int{0, i, 2}, run); err != nil {
			t.Fatal(err)
		}
	}
	if len(cache.entries) != maxCachedWindows {
		t.Fatal(len(cache.entries))
	}
	if _, err := cache.predict(t.Context(), []int{0, 0, 2}, run); err != nil || calls != maxCachedWindows+2 {
		t.Fatal("oldest entry not evicted")
	}
}
