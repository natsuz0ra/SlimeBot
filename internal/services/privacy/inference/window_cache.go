package inference

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"sync"
)

// A window depends only on its token IDs and the loaded weights. Cache the
// winning classes and probabilities, never input text, tokens or offsets.
// Detect still resolves overlaps, source positions and thresholds on every call.
type windowScores struct {
	labels     []byte
	confidence []float64
}

// Bounded FIFO, scoped to one loaded model. At most 18 MiB of score data.
// Dropping the model on idle, disable or removal also drops this cache.
const maxCachedWindows = 4096

type windowCache struct {
	mu      sync.Mutex
	entries map[[32]byte]windowScores
	order   [][32]byte
	next    int
}

func (c *windowCache) predict(ctx context.Context, ids []int, run func(context.Context, []int) ([]float32, error)) (windowScores, error) {
	if err := ctx.Err(); err != nil {
		return windowScores{}, err
	}
	var buf [512 * 4]byte
	for i, id := range ids {
		binary.LittleEndian.PutUint32(buf[i*4:], uint32(id))
	}
	key := sha256.Sum256(buf[:len(ids)*4])
	c.mu.Lock()
	cached, ok := c.entries[key]
	c.mu.Unlock()
	if ok {
		return cached, nil
	}

	logits, err := run(ctx, ids)
	if err != nil {
		return windowScores{}, err
	}
	scores := windowScores{make([]byte, len(ids)), make([]float64, len(ids))}
	for i := range ids {
		row := logits[i*labels : (i+1)*labels]
		label := 0
		for j, v := range row {
			if v > row[label] {
				label = j
			}
		}
		var denominator float64
		for _, v := range row {
			denominator += math.Exp(float64(v - row[label]))
		}
		scores.labels[i] = byte(label)
		scores.confidence[i] = 1 / denominator
	}
	if err := ctx.Err(); err != nil {
		return windowScores{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[[32]byte]windowScores)
	}
	if _, ok := c.entries[key]; !ok {
		if len(c.order) < maxCachedWindows {
			c.order = append(c.order, key)
		} else {
			delete(c.entries, c.order[c.next])
			c.order[c.next] = key
			c.next = (c.next + 1) % maxCachedWindows
		}
		c.entries[key] = scores
	}
	return scores, nil
}
