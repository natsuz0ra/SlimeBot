package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultCheckTTL     = 30 * time.Minute
	maxStaleRelease     = 24 * time.Hour
	releaseCheckTimeout = 45 * time.Second
)

type apiRelease struct {
	Release Release `json:"release"`
	ETag    string  `json:"etag,omitempty"`
}

type releaseCacheState struct {
	Key              string     `json:"key"`
	API              apiRelease `json:"api"`
	Web              *Release   `json:"web,omitempty"`
	CheckedAt        time.Time  `json:"checkedAt"`
	RateLimitedUntil time.Time  `json:"rateLimitedUntil"`
}

func (s releaseCacheState) latest() Release {
	if s.Web != nil {
		return *s.Web
	}
	return s.API.Release
}

type releaseCheck struct {
	done    chan struct{}
	release Release
	err     error
}

type releaseCache struct {
	path string
	ttl  time.Duration

	apiMu sync.Mutex // Serializes API requests and rate-limit updates.
	mu    sync.Mutex // Protects state and the shared latest-release check.
	state releaseCacheState
	check *releaseCheck
}

func releaseCacheKey(repo, apiURL, webURL, goos, goarch, token string, kind InstallKind) string {
	// A token change invalidates cached responses and backoff for the old credentials.
	digest := sha256.Sum256([]byte(strings.Join([]string{repo, apiURL, webURL, goos, goarch, token, string(kind)}, "\x00")))
	return hex.EncodeToString(digest[:])
}

func newReleaseCache(statusPath, key string, ttl time.Duration) *releaseCache {
	if ttl <= 0 {
		ttl = defaultCheckTTL
	}
	path := filepath.Join(filepath.Dir(statusPath), "update-check-cache.json")
	if strings.EqualFold(filepath.Base(statusPath), filepath.Base(path)) {
		path += ".cache"
	}
	cache := &releaseCache{path: path, ttl: ttl, state: releaseCacheState{Key: key}}
	cache.state = cache.read()
	return cache
}

func (c *releaseCache) read() releaseCacheState {
	data, err := os.ReadFile(c.path)
	var state releaseCacheState
	if err != nil || json.Unmarshal(data, &state) != nil || state.Key != c.state.Key {
		return releaseCacheState{Key: c.state.Key}
	}
	return state
}

func (c *releaseCache) save() {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return
	}
	file, err := os.CreateTemp(filepath.Dir(c.path), ".update-check-cache-*")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	encodeErr := json.NewEncoder(file).Encode(c.state)
	closeErr := file.Close()
	if encodeErr == nil && closeErr == nil {
		_ = os.Rename(file.Name(), c.path)
	}
}

func (c *releaseCache) recordRateLimit(until time.Time) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A helper recording backoff must preserve a release saved by the server.
	disk := c.read()
	if disk.CheckedAt.After(c.state.CheckedAt) {
		c.state.API, c.state.Web, c.state.CheckedAt = disk.API, disk.Web, disk.CheckedAt
	}
	if disk.RateLimitedUntil.After(until) {
		until = disk.RateLimitedUntil
	}
	if until.After(c.state.RateLimitedUntil) {
		c.state.RateLimitedUntil = until
	}
	c.save()
	return c.state.RateLimitedUntil
}

func (s *Service) checkLatestRelease(ctx context.Context, force bool) (Release, error) {
	if err := ctx.Err(); err != nil {
		return Release{}, err
	}
	c := s.releaseCache
	c.mu.Lock()
	cached := c.state.latest()
	if !force && cached.TagName != "" && time.Since(c.state.CheckedAt) < c.ttl {
		c.mu.Unlock()
		return cached, nil
	}
	check := c.check
	if check == nil {
		check = &releaseCheck{done: make(chan struct{})}
		c.check = check
		// Each caller can stop waiting without cancelling the shared refresh.
		go s.refreshLatestRelease(context.WithoutCancel(ctx), check, c.state)
	}
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return Release{}, ctx.Err()
	case <-check.done:
		return check.release, check.err
	}
}

func (s *Service) refreshLatestRelease(ctx context.Context, check *releaseCheck, previous releaseCacheState) {
	ctx, cancel := context.WithTimeout(ctx, releaseCheckTimeout)
	defer cancel()

	api, err := s.fetchAPIRelease(ctx, "latest", previous.API)
	var web *Release
	var limited *githubRateLimitError
	if errors.As(err, &limited) && s.webBaseURL != "" {
		fallback, webErr := s.fetchWebLatestRelease(ctx)
		if webErr == nil {
			if fallback.TagName == previous.API.Release.TagName {
				fallback.Name = previous.API.Release.Name
				fallback.Body = previous.API.Release.Body
				fallback.PublishedAt = previous.API.Release.PublishedAt
			}
			web, err = &fallback, nil
		} else {
			err = errors.Join(err, webErr)
		}
	}

	c := s.releaseCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		if web == nil {
			c.state.API = api
		}
		c.state.Web = web
		c.state.CheckedAt = time.Now().UTC()
		c.save()
		check.release = c.state.latest()
	} else if cached := c.state.latest(); cached.TagName != "" && time.Since(c.state.CheckedAt) <= maxStaleRelease {
		check.release = cached
	} else {
		check.err = err
	}
	c.check = nil
	close(check.done)
}
