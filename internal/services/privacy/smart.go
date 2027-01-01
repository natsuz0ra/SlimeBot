package privacy

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	smartWait       = 2 * time.Second
	smartPieceBytes = 1536
	smartOverlap    = 160
	maxPendingScans = 4096
)

func (s *Service) detectText(ctx context.Context, text string, threshold float64) ([]span, error) {
	if s.detect != nil {
		return s.detect(ctx, text, threshold)
	}
	return s.model.Detect(ctx, text, threshold)
}

func (t *transaction) primeText(ctx context.Context, text string) error {
	return t.prime(ctx, func() error { _, err := t.maskText(ctx, text, ""); return err })
}

// Freeze one snapshot of the available model results before either masking
// pass. A late completion may improve the next request, never rewrite this one.
func (t *transaction) prime(ctx context.Context, collect func() error) error {
	if t.config.ModelMode != ModeSmart {
		return nil
	}
	s := t.service
	if s.detect == nil && !s.model.installed() {
		t.record.Partial = true
		return ctx.Err()
	}
	t.collecting = true
	t.modelCache = map[string][]span{}
	err := collect()
	t.collecting = false
	t.processed = 0
	if err != nil {
		return err
	}
	defer func() { t.scanTexts = nil }()
	if len(t.scanTexts) == 0 {
		return ctx.Err()
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errPrivacyClosed
	}
	if t.smartEpoch != s.smartEpoch {
		s.mu.Unlock()
		t.record.Partial = true
		return ctx.Err()
	}
	if s.smart == nil {
		s.smart = newSmartScanner(filepath.Join(s.model.dir, smartCacheFile), t.key, s.detectText)
	}
	scanner := s.smart
	s.mu.Unlock()
	t.record.Partial = scanner.scan(ctx, t.scanTexts, t.config.ModelThreshold, t.modelCache, smartWait)
	return ctx.Err()
}

func (s *Service) stopSmart() {
	s.mu.Lock()
	scanner := s.smart
	s.smart = nil
	s.smartEpoch++
	s.mu.Unlock()
	if scanner != nil {
		scanner.cancel()
		<-scanner.stopped
	}
}

type scanJob struct {
	key       [32]byte
	text      string
	threshold float64
	done      chan struct{}
}
type smartScanner struct {
	mu      sync.Mutex
	cache   scanCache
	queue   []*scanJob
	pending map[[32]byte]*scanJob
	wake    chan struct{}
	stopped chan struct{}
	cancel  context.CancelFunc
	detect  func(context.Context, string, float64) ([]span, error)
}

func newSmartScanner(path string, key []byte, detect func(context.Context, string, float64) ([]span, error)) *smartScanner {
	ctx, cancel := context.WithCancel(context.Background())
	s := &smartScanner{pending: make(map[[32]byte]*scanJob), wake: make(chan struct{}, 1), stopped: make(chan struct{}), cancel: cancel, detect: detect}
	s.cache.init(path, key)
	go s.run(ctx)
	return s
}

func scanKey(text string, threshold float64) [32]byte {
	var buf [smartPieceBytes + 8]byte
	binary.LittleEndian.PutUint64(buf[:], math.Float64bits(threshold))
	copy(buf[8:], text)
	return sha256.Sum256(buf[:len(text)+8])
}

// Start from the newest messages. Boundaries are stable when logs grow.
// Overlap lets entities near a cut be recognized with neighboring context.
func pieces(text string, visit func(int, string)) {
	for start := 0; start < len(text); {
		end := min(start+smartPieceBytes, len(text))
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end--
		}
		visit(start, text[start:end])
		if end == len(text) {
			return
		}
		start = end - smartOverlap
		for !utf8.RuneStart(text[start]) {
			start++
		}
	}
}

func (s *smartScanner) scan(ctx context.Context, texts []string, threshold float64, results map[string][]span, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	var fresh []*scanJob
	s.mu.Lock()
	for i := 0; i < len(texts) && len(fresh) < maxPendingScans && ctx.Err() == nil; i++ {
		pieces(texts[i], func(_ int, part string) {
			k := scanKey(part, threshold)
			if s.pending[k] != nil {
				return
			}
			if _, ok := s.cache.get(k); ok {
				return
			}
			// Make room for new input before older queued history.
			if len(s.pending) >= maxPendingScans {
				if len(s.queue) == 0 {
					return
				}
				last := len(s.queue) - 1
				old := s.queue[last]
				delete(s.pending, old.key)
				old.text = ""
				close(old.done)
				s.queue[last] = nil
				s.queue = s.queue[:last]
			}
			j := &scanJob{k, strings.Clone(part), threshold, make(chan struct{})}
			s.pending[k] = j
			fresh = append(fresh, j)
		})
	}
	// Only wait for newly submitted work, never for an existing backlog.
	if len(fresh) > 0 {
		s.queue = append(append([]*scanJob(nil), fresh...), s.queue...)
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
waiting:
	for _, j := range fresh {
		select {
		case <-j.done:
		case <-s.stopped:
			break waiting
		case <-timer.C:
			break waiting
		case <-ctx.Done():
			return true
		}
	}
	partial := false
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, text := range texts {
		if ctx.Err() != nil {
			return true
		}
		var matches []span
		pieces(text, func(offset int, part string) {
			found, ok := s.cache.get(scanKey(part, threshold))
			if !ok {
				partial = true
				return
			}
			for _, v := range found {
				if v.Start >= 0 && v.Start < v.End && v.End <= len(part) {
					matches = append(matches, span{offset + v.Start, offset + v.End, v.Kind, "model"})
				}
			}
		})
		results[text] = matches
	}
	return partial
}

func (s *smartScanner) run(ctx context.Context) {
	defer close(s.stopped)
	defer s.flush()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		select {
		case <-tick.C:
			s.flush()
		default:
		}
		s.mu.Lock()
		if len(s.queue) == 0 {
			s.mu.Unlock()
			select {
			case <-s.wake:
			case <-ctx.Done():
				return
			case <-tick.C:
				s.flush()
			}
			continue
		}
		j := s.queue[0]
		s.queue[0] = nil
		s.queue = s.queue[1:]
		s.mu.Unlock()
		found, err := s.classify(ctx, j)
		s.mu.Lock()
		j.text = ""
		delete(s.pending, j.key)
		if err == nil && ctx.Err() == nil {
			s.cache.put(j.key, found)
		}
		close(j.done)
		if err != nil {
			// A broken model must not be loaded once per remaining field.
			for _, other := range s.queue {
				close(other.done)
			}
			clear(s.pending)
			s.queue = nil
		}
		s.mu.Unlock()
	}
}

func (s *smartScanner) classify(ctx context.Context, j *scanJob) (out []scanHit, err error) {
	defer func() {
		if recover() != nil {
			out = nil
			err = errors.New("local model failed")
		}
	}()
	found, err := s.detect(ctx, j.text, j.threshold)
	if err != nil {
		return nil, err
	}
	for _, v := range found {
		out = append(out, scanHit{v.start, v.end, v.kind})
	}
	return out, nil
}
