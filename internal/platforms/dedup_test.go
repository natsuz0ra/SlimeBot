package platforms

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeduplicatorExpiryAndCapacity(t *testing.T) {
	now := time.Now()
	d := NewDeduplicator(2, time.Minute)
	d.now = func() time.Time { return now }
	if d.Seen("") || d.Seen("") || d.Seen("a") || !d.Seen("a") {
		t.Fatal("unexpected initial deduplication")
	}
	now = now.Add(time.Second)
	if d.Seen("b") || d.Seen("c") || !d.Seen("b") || d.Seen("a") {
		t.Fatal("deduplicator did not evict the oldest entry")
	}
	now = now.Add(time.Minute)
	if d.Seen("a") {
		t.Fatal("entry must expire at its TTL")
	}
	defaults := NewDeduplicator(0, 0)
	if defaults.limit != 2000 || defaults.ttl != 5*time.Minute {
		t.Fatalf("unexpected defaults: %d, %v", defaults.limit, defaults.ttl)
	}
}

func TestDeduplicatorConcurrentSeen(t *testing.T) {
	d := NewDeduplicator(0, 0)
	var first atomic.Int32
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if !d.Seen("same") {
				first.Add(1)
			}
		})
	}
	wg.Wait()
	if first.Load() != 1 {
		t.Fatalf("first deliveries = %d", first.Load())
	}
}
