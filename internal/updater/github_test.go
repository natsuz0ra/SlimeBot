package updater

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testServiceOptions(t *testing.T, server *httptest.Server) ServiceOptions {
	t.Helper()
	return ServiceOptions{
		CurrentVersion: "v1.0.0",
		Repo:           "example/SlimeBot",
		APIBaseURL:     server.URL,
		HTTPClient:     server.Client(),
		GOOS:           "windows",
		GOARCH:         "amd64",
		StatusPath:     filepath.Join(t.TempDir(), "update-status.json"),
	}
}

func TestCheckCacheAndConditionalRequest(t *testing.T) {
	const etag = `W/"release-v1.1.0"`
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		if calls.Add(1) == 1 {
			if got := r.Header.Get("If-None-Match"); got != "" {
				t.Errorf("first request sent If-None-Match = %q", got)
			}
			fmt.Fprint(w, `{"tag_name":"v1.1.0","name":"Release title","body":"Release notes","assets":[{"name":"slimebot-v1.1.0-windows-amd64.zip","browser_download_url":"https://example.test/archive.zip"}]}`)
			return
		}
		if got := r.Header.Get("If-None-Match"); got != etag {
			t.Errorf("If-None-Match = %q, want %q", got, etag)
		}
		w.WriteHeader(http.StatusNotModified)
	}))
	defer server.Close()
	opts := testServiceOptions(t, server)
	opts.CheckTTL = time.Hour
	service := NewService(opts)
	ctx := t.Context()

	initial, err := service.Check(ctx, false)
	if err != nil || !initial.CanApply || initial.ReleaseNotes != "Release notes" {
		t.Fatalf("initial check = %+v, %v", initial, err)
	}
	for _, next := range []*Service{service, NewService(opts)} {
		if got, err := next.Check(ctx, false); err != nil || got != initial || calls.Load() != 1 {
			t.Fatalf("cached check = %+v, %v, calls = %d", got, err, calls.Load())
		}
	}

	restarted := NewService(opts)
	cache := restarted.releaseCache
	before := time.Now().UTC().Add(-time.Minute)
	cache.mu.Lock()
	cache.state.CheckedAt = before
	cache.save()
	cache.mu.Unlock()
	if got, err := restarted.Check(ctx, true); err != nil || got != initial || calls.Load() != 2 {
		t.Fatalf("forced check = %+v, %v, calls = %d", got, err, calls.Load())
	}
	restarted = NewService(opts)
	if after := restarted.releaseCache.state.CheckedAt; !after.After(before) {
		t.Fatalf("304 did not refresh the persisted timestamp: before %v, after %v", before, after)
	}
	restarted.releaseCache.state.CheckedAt = time.Now().Add(-opts.CheckTTL - time.Minute)
	if got, err := restarted.Check(ctx, false); err != nil || got != initial || calls.Load() != 3 {
		t.Fatalf("expired check = %+v, %v, calls = %d", got, err, calls.Load())
	}
}

type checkWaitContext struct {
	context.Context
	waiting chan struct{}
}

func (c checkWaitContext) Done() <-chan struct{} {
	close(c.waiting)
	return c.Context.Done()
}

func TestConcurrentChecksShareRequestEvenWhenFirstCallerCancels(t *testing.T) {
	var calls atomic.Int32
	started, respond := make(chan struct{}), make(chan struct{})
	releaseResponse := sync.OnceFunc(func() { close(respond) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-respond
		fmt.Fprint(w, `{"tag_name":"v1.1.0"}`)
	}))
	defer server.Close()
	defer releaseResponse()
	service := NewService(testServiceOptions(t, server))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	firstCtx, cancelFirst := context.WithCancel(ctx)
	defer cancelFirst()
	first := make(chan error, 1)
	go func() {
		_, err := service.Check(firstCtx, false)
		first <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("initial request did not reach server")
	}
	const followers = 8
	results := make(chan error, followers)
	for i := 0; i < followers; i++ {
		waiting := make(chan struct{})
		go func() {
			got, err := service.Check(checkWaitContext{Context: ctx, waiting: waiting}, true)
			if err == nil && got.Latest != "v1.1.0" {
				err = fmt.Errorf("latest = %q", got.Latest)
			}
			results <- err
		}()
		select {
		case <-waiting:
		case <-ctx.Done():
			t.Fatal("concurrent caller did not join the check")
		}
	}
	cancelFirst()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first check returned %v", err)
	}
	releaseResponse()
	for i := 0; i < followers; i++ {
		if err := <-results; err != nil {
			t.Errorf("concurrent check: %v", err)
		}
	}
	if count := calls.Load(); count != 1 {
		t.Fatalf("API calls = %d, want 1", count)
	}
}

func TestGitHubTokenPrecedenceAndHeaders(t *testing.T) {
	for _, tt := range []struct {
		name, explicit, slimebot, github, gh, want string
	}{
		{name: "explicit", explicit: " option ", slimebot: "slimebot", github: "github", gh: "gh", want: "option"},
		{name: "slimebot", slimebot: "slimebot", github: "github", gh: "gh", want: "slimebot"},
		{name: "github", slimebot: " ", github: "github", gh: "gh", want: "github"},
		{name: "gh", gh: "gh", want: "gh"},
		{name: "anonymous"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SLIMEBOT_GITHUB_TOKEN", tt.slimebot)
			t.Setenv("GITHUB_TOKEN", tt.github)
			t.Setenv("GH_TOKEN", tt.gh)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				wantAuth, wantVersion := "", ""
				if tt.want != "" {
					wantAuth, wantVersion = "Bearer "+tt.want, "2022-11-28"
				}
				if r.Header.Get("Authorization") != wantAuth || r.Header.Get("X-GitHub-Api-Version") != wantVersion {
					t.Errorf("unexpected GitHub auth or API version header for %s", tt.name)
				}
				fmt.Fprint(w, `{"tag_name":"v1.1.0"}`)
			}))
			defer server.Close()
			opts := testServiceOptions(t, server)
			opts.GitHubToken = tt.explicit
			if _, err := NewService(opts).Check(t.Context(), true); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRateLimitedCheckUsesWebAndPersistsBackoff(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
	}{
		{name: "primary", status: http.StatusForbidden},
		{name: "secondary", status: http.StatusTooManyRequests},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var apiCalls, latestCalls, headCalls, rangeCalls atomic.Int32
			reset := time.Now().Add(time.Hour).Truncate(time.Second)
			asset := "/example/SlimeBot/releases/download/v1.2.0+build/slimebot-v1.2.0+build-windows-amd64.zip"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/example/SlimeBot/releases/latest":
					apiCalls.Add(1)
					if tt.status == http.StatusForbidden {
						w.Header().Set("X-RateLimit-Remaining", "0")
						w.Header().Set("X-RateLimit-Reset", fmt.Sprint(reset.Unix()))
						w.WriteHeader(tt.status)
					} else {
						w.Header().Set("Retry-After", "120")
						w.WriteHeader(tt.status)
						fmt.Fprint(w, `{"message":"You have exceeded a secondary rate limit."}`)
					}
				case "/example/SlimeBot/releases/latest":
					latestCalls.Add(1)
					if r.Header.Get("Authorization") != "" {
						t.Error("REST token was sent to the web endpoint")
					}
					http.Redirect(w, r, "/example/SlimeBot/releases/tag/v1.2.0%2Bbuild", http.StatusFound)
				case asset:
					http.Redirect(w, r, "/objects/archive.zip", http.StatusFound)
				case "/objects/archive.zip":
					if r.Header.Get("Authorization") != "" {
						t.Error("REST token was sent to the asset endpoint")
					}
					switch r.Method {
					case http.MethodHead:
						headCalls.Add(1)
						w.WriteHeader(http.StatusMethodNotAllowed)
					case http.MethodGet:
						rangeCalls.Add(1)
						if got := r.Header.Get("Range"); got != "bytes=0-0" {
							t.Errorf("Range = %q", got)
						}
						w.WriteHeader(http.StatusPartialContent)
					default:
						t.Errorf("unexpected method %s", r.Method)
					}
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			opts := testServiceOptions(t, server)
			opts.WebBaseURL = server.URL
			opts.GitHubToken = "test-token"
			service := NewService(opts)
			start := time.Now()
			for _, force := range []bool{true, false, true} {
				got, err := service.Check(t.Context(), force)
				if err != nil || got.Latest != "v1.2.0+build" || !got.CanApply ||
					got.AssetName != "slimebot-v1.2.0+build-windows-amd64.zip" ||
					got.ReleaseURL != server.URL+"/example/SlimeBot/releases/tag/v1.2.0%2Bbuild" {
					t.Fatalf("Web check = %+v, %v", got, err)
				}
			}
			restarted := NewService(opts)
			until := restarted.releaseCache.state.RateLimitedUntil
			if tt.status == http.StatusForbidden && !until.Equal(reset) {
				t.Fatalf("backoff = %v, want reset %v", until, reset)
			}
			if tt.status == http.StatusTooManyRequests && (until.Before(start.Add(120*time.Second)) || until.After(time.Now().Add(120*time.Second))) {
				t.Fatalf("backoff = %v, want 120 seconds", until)
			}
			if got, err := restarted.Check(t.Context(), true); err != nil || !got.CanApply {
				t.Fatalf("restarted check = %+v, %v", got, err)
			}
			if apiCalls.Load() != 1 || latestCalls.Load() != 3 || headCalls.Load() != 3 || rangeCalls.Load() != 3 {
				t.Fatalf("unexpected requests: API %d, latest %d, HEAD %d, Range %d", apiCalls.Load(), latestCalls.Load(), headCalls.Load(), rangeCalls.Load())
			}
			cache, err := os.ReadFile(restarted.releaseCache.path)
			if err != nil || strings.Contains(string(cache), opts.GitHubToken) {
				t.Fatalf("cache read failed or exposed credentials: %v", err)
			}
		})
	}
}

func TestRateLimitedReleaseByTagUsesWeb(t *testing.T) {
	const tag = "v1.1.0"
	const name = "slimebot-v1.1.0-windows-amd64.zip"
	const download = "/example/SlimeBot/releases/download/" + tag + "/" + name
	var apiCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/example/SlimeBot/releases/tags/" + tag:
			apiCalls.Add(1)
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, "API rate limit exceeded")
		case "/example/SlimeBot/releases/tag/" + tag:
			w.WriteHeader(http.StatusOK)
		case download:
			if r.Method != http.MethodHead {
				t.Errorf("asset probe was %s", r.Method)
			}
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	opts := testServiceOptions(t, server)
	opts.WebBaseURL = server.URL
	for i := 0; i < 2; i++ {
		service := NewService(opts)
		release, err := service.fetchReleaseByTag(t.Context(), tag)
		asset, found := FindAsset(release, name)
		if err != nil || release.TagName != tag || !found || asset.DownloadURL != server.URL+download {
			t.Fatalf("target release = %+v, %v", release, err)
		}
	}
	if count := apiCalls.Load(); count != 1 {
		t.Fatalf("API calls = %d, want 1", count)
	}
}

func TestWebFallbackDoesNotReportMissingAssetAsApplicable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/example/SlimeBot/releases/latest":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
		case "/example/SlimeBot/releases/latest":
			http.Redirect(w, r, "/example/SlimeBot/releases/tag/v1.1.0", http.StatusFound)
		case "/example/SlimeBot/releases/download/v1.1.0/slimebot-v1.1.0-windows-amd64.zip":
			http.Redirect(w, r, "/objects/missing.zip", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	opts := testServiceOptions(t, server)
	opts.WebBaseURL = server.URL
	got, err := NewService(opts).Check(t.Context(), false)
	if err != nil || !got.UpdateAvailable || got.CanApply || !strings.Contains(got.Reason, "was not found") {
		t.Fatalf("check = %+v, %v", got, err)
	}
}

func TestCheckServesRecentCacheOnFailure(t *testing.T) {
	var offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"tag_name":"v1.1.0"}`)
	}))
	defer server.Close()
	service := NewService(testServiceOptions(t, server))
	initial, err := service.Check(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	offline.Store(true)
	if got, err := service.Check(t.Context(), true); err != nil || got != initial {
		t.Fatalf("recent cached check = %+v, %v", got, err)
	}
	service.releaseCache.state.CheckedAt = time.Now().Add(-maxStaleRelease - time.Hour)
	if _, err := service.Check(t.Context(), true); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("expired cached check error = %v", err)
	}
}

func TestWebFallbackKeepsAPIReleasePairedWithETag(t *testing.T) {
	const etag = `"api-v1.1.0"`
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/example/SlimeBot/releases/latest":
			call := calls.Add(1)
			if call > 1 && r.Header.Get("If-None-Match") != etag {
				t.Errorf("request %d used ETag %q", call, r.Header.Get("If-None-Match"))
			}
			switch call {
			case 1:
				w.Header().Set("ETag", etag)
				fmt.Fprint(w, `{"tag_name":"v1.1.0","body":"API notes"}`)
			case 2:
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.WriteHeader(http.StatusForbidden)
			default:
				w.WriteHeader(http.StatusNotModified)
			}
		case "/example/SlimeBot/releases/latest":
			http.Redirect(w, r, "/example/SlimeBot/releases/tag/v1.2.0", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	opts := testServiceOptions(t, server)
	opts.WebBaseURL = server.URL
	service := NewService(opts)
	if got, err := service.Check(t.Context(), true); err != nil || got.Latest != "v1.1.0" {
		t.Fatalf("initial check = %+v, %v", got, err)
	}
	if got, err := service.Check(t.Context(), true); err != nil || got.Latest != "v1.2.0" {
		t.Fatalf("Web check = %+v, %v", got, err)
	}
	cache := service.releaseCache
	cache.mu.Lock()
	cache.state.RateLimitedUntil = time.Now().Add(-time.Second)
	cache.save()
	cache.mu.Unlock()
	service = NewService(opts)
	if got, err := service.Check(t.Context(), true); err != nil || got.Latest != "v1.1.0" || got.ReleaseNotes != "API notes" {
		t.Fatalf("revalidated API check = %+v, %v", got, err)
	}
}

func TestCheckKeepsMemoryCacheWhenDiskUnavailable(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"tag_name":"v1.1.0"}`)
	}))
	defer server.Close()
	opts := testServiceOptions(t, server)
	if err := os.Mkdir(filepath.Join(filepath.Dir(opts.StatusPath), "update-check-cache.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	service := NewService(opts)
	for i := 0; i < 2; i++ {
		if got, err := service.Check(t.Context(), false); err != nil || got.Latest != "v1.1.0" {
			t.Fatalf("check = %+v, %v", got, err)
		}
	}
	if count := calls.Load(); count != 1 {
		t.Fatalf("API calls = %d, want 1", count)
	}
}

func TestPermissionDeniedDoesNotTriggerRateLimitFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/repos/") {
			t.Errorf("unexpected Web request %s", r.URL)
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"Resource not accessible by integration"}`)
	}))
	defer server.Close()
	opts := testServiceOptions(t, server)
	opts.WebBaseURL = server.URL
	service := NewService(opts)
	_, err := service.Check(t.Context(), true)
	var limited *githubRateLimitError
	if err == nil || errors.As(err, &limited) || !service.releaseCache.state.RateLimitedUntil.IsZero() {
		t.Fatalf("unexpected permission error: %v", err)
	}
}

func TestCustomAPIWithoutWebURLDoesNotUseGitHubWeb(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	opts := testServiceOptions(t, server)
	opts.HTTPClient.Transport = onlyTestHost{host: strings.TrimPrefix(server.URL, "http://"), transport: opts.HTTPClient.Transport, t: t}
	service := NewService(opts)
	_, err := service.Check(t.Context(), true)
	var limited *githubRateLimitError
	if !errors.As(err, &limited) || strings.Contains(err.Error(), "release page") {
		t.Fatalf("unexpected error: %v", err)
	}
}

type onlyTestHost struct {
	host      string
	transport http.RoundTripper
	t         *testing.T
}

func (c onlyTestHost) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != c.host {
		c.t.Errorf("unexpected request outside test server: %s", r.URL)
		return nil, errors.New("request outside test server")
	}
	return c.transport.RoundTrip(r)
}
