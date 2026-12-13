package platforms

import (
	"container/list"
	"sync"
	"time"
)

const (
	DefaultDedupLimit = 2000
	DefaultDedupTTL   = 5 * time.Minute
)

type dedupEntry struct {
	id      string
	expires time.Time
}

// Deduplicator remembers a bounded number of IDs in order of insertion.
type Deduplicator struct {
	mu      sync.Mutex
	limit   int
	ttl     time.Duration
	entries map[string]struct{}
	order   list.List
	now     func() time.Time
}

func NewDeduplicator(limit int, ttl time.Duration) *Deduplicator {
	if limit <= 0 {
		limit = DefaultDedupLimit
	}
	if ttl <= 0 {
		ttl = DefaultDedupTTL
	}
	return &Deduplicator{limit: limit, ttl: ttl, entries: make(map[string]struct{}), now: time.Now}
}

// Seen records an ID and reports whether it was already present and unexpired.
// Empty IDs cannot identify duplicates.
func (d *Deduplicator) Seen(id string) bool {
	if id == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now()
	d.prune(now)
	if _, exists := d.entries[id]; exists {
		return true
	}
	if len(d.entries) == d.limit {
		d.removeOldest()
	}
	d.entries[id] = struct{}{}
	d.order.PushBack(dedupEntry{id: id, expires: now.Add(d.ttl)})
	return false
}

func (d *Deduplicator) contains(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prune(d.now())
	_, exists := d.entries[id]
	return exists
}

func (d *Deduplicator) prune(now time.Time) {
	for first := d.order.Front(); first != nil && !now.Before(first.Value.(dedupEntry).expires); first = d.order.Front() {
		d.removeOldest()
	}
}

func (d *Deduplicator) removeOldest() {
	delete(d.entries, d.order.Remove(d.order.Front()).(dedupEntry).id)
}
