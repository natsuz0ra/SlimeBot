package privacy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"slimebot/internal/services/llm"
)

func TestPrivacyModeMigration(t *testing.T) {
	s, store, ctx := setup(t)
	for raw, want := range map[string]string{"": ModeSmart, "{}": ModeSmart, `{"modelEnabled":false}`: ModeRules, `{"modelEnabled":true}`: ModeStrict, `{"modelMode":"smart","modelEnabled":false}`: ModeSmart} {
		store.SetSetting(ctx, settingKey, raw)
		c, err := s.GetConfig(ctx)
		if err != nil || c.ModelMode != want || c.ModelEnabled != (want != ModeRules) || c.Enabled {
			t.Fatalf("%s: %+v %v", raw, c, err)
		}
	}
}

func TestSmartFallbackStillAppliesRules(t *testing.T) {
	s, _, ctx := setup(t)
	c := DefaultConfig()
	c.Words = []string{"PrivateWord"}
	check := func(partial bool) {
		t.Helper()
		v, err := s.PreviewWithConfig(ctx, "PrivateWord", &c)
		if err != nil || v.Partial != partial || strings.Contains(v.Text, "PrivateWord") {
			t.Fatalf("%+v %v", v, err)
		}
	}
	check(true)
	var calls atomic.Int32
	s.detect = func(context.Context, string, float64) ([]span, error) {
		calls.Add(1)
		return nil, errors.New("model failed")
	}
	check(true)
	c.ModelMode = ModeStrict
	if _, err := s.PreviewWithConfig(ctx, "PrivateWord", &c); err == nil {
		t.Fatal("strict allowed incomplete scan")
	}
	c.ModelMode = ModeRules
	check(false)
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestSmartBackgroundAndEncryptedRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), smartCacheFile)
	key := make([]byte, 32)
	release := make(chan struct{})
	started := make(chan string, 4)
	detect := func(ctx context.Context, text string, _ float64) ([]span, error) {
		started <- text
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
		}
		return []span{{0, len(text), "PERSON", "model"}}, nil
	}
	s := newSmartScanner(path, key, detect)
	defer s.cancel()
	texts := []string{"latest input", "history"}
	first := map[string][]span{}
	if !s.scan(t.Context(), texts, .8, first, time.Millisecond) {
		t.Fatal("expected partial scan")
	}
	select {
	case got := <-started:
		if got != texts[0] {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	s.mu.Lock()
	done := s.pending[scanKey(texts[1], .8)].done
	s.mu.Unlock()
	if !s.scan(t.Context(), texts, .8, map[string][]span{}, time.Second) {
		t.Fatal("in-flight work should still be partial")
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("background scan stalled")
	}
	if len(first[texts[1]]) != 0 || len(started) != 1 {
		t.Fatal("snapshot changed or duplicate scan")
	}
	s.cancel()
	<-s.stopped
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(texts[1])) || bytes.Contains(data, []byte("PERSON")) {
		t.Fatalf("invalid cache: %v", err)
	}
	s = newSmartScanner(path, key, detect)
	defer func() { s.cancel(); <-s.stopped }()
	next := map[string][]span{}
	if s.scan(t.Context(), texts, .8, next, time.Second) || len(next[texts[1]]) != 1 || len(started) != 1 {
		t.Fatal("restart missed cached results")
	}
	if s.scan(t.Context(), []string{texts[1]}, .9, next, time.Second) || len(started) != 2 {
		t.Fatal("threshold must invalidate results")
	}
	var invalid scanCache
	invalid.init(path, []byte("other key"))
	if len(invalid.entries) != 0 {
		t.Fatal("accepted foreign cache")
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	invalid.init(path, key)
	if len(invalid.entries) != 0 {
		t.Fatal("accepted corrupted cache")
	}
}

func TestSmartPrioritizesLatestAndBlocks(t *testing.T) {
	s, _, ctx := setup(t)
	c, _ := s.GetConfig(ctx)
	c.Actions["PERSON"] = Block
	if err := s.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 4)
	s.detect = func(_ context.Context, text string, _ float64) ([]span, error) {
		order <- text
		if text == "Alice" {
			return []span{{0, 5, "PERSON", "model"}}, nil
		}
		return nil, nil
	}
	next := fakeProvider{run: func(context.Context, llm.ModelRuntimeConfig, []llm.ChatMessage, []llm.ToolDef, llm.StreamCallbacks) (*llm.StreamResult, error) {
		t.Fatal("blocked request sent")
		return nil, nil
	}}
	_, err := s.Wrap(next).StreamChatWithTools(ctx, llm.ModelRuntimeConfig{}, []llm.ChatMessage{{Content: "Alice"}, {Content: "older"}, {Content: "Alice"}}, []llm.ToolDef{{Description: "tool"}}, llm.StreamCallbacks{})
	if !errors.Is(err, ErrBlocked) || len(order) != 3 || <-order != "Alice" {
		t.Fatalf("priority or blocking failed: %v", err)
	}
}

func TestSmartDisableCancelsPendingScan(t *testing.T) {
	s, _, ctx := setup(t)
	started := make(chan struct{})
	s.detect = func(ctx context.Context, _ string, _ float64) ([]span, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		v, err := s.Preview(ctx, "Alice")
		if err == nil && !v.Partial {
			err = errors.New("expected partial")
		}
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	c, _ := s.GetConfig(ctx)
	c.ModelMode = ModeRules
	if err := s.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestSmartUTF8Overlap(t *testing.T) {
	text := strings.Repeat("界", 510) + "Alice Smith" + strings.Repeat("你", 600)
	s := newSmartScanner(filepath.Join(t.TempDir(), smartCacheFile), make([]byte, 32), func(_ context.Context, part string, _ float64) ([]span, error) {
		if !utf8.ValidString(part) || len(part) > smartPieceBytes {
			return nil, errors.New("invalid piece")
		}
		if i := strings.Index(part, "Alice Smith"); i >= 0 {
			return []span{{i, i + 11, "PERSON", "model"}}, nil
		}
		return nil, nil
	})
	defer func() { s.cancel(); <-s.stopped }()
	results := map[string][]span{}
	if s.scan(t.Context(), []string{text}, .8, results, time.Second) || len(results[text]) != 1 || results[text][0].start != 1530 {
		t.Fatal(results[text])
	}
}
