package updater

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultGitHubAPIURL  = "https://api.github.com"
	defaultRateLimitWait = 15 * time.Minute
	updaterUserAgent     = "SlimeBot-Updater"
	githubTokenEnv       = "SLIMEBOT_GITHUB_TOKEN"
)

type githubRateLimitError struct {
	until time.Time
}

func (e *githubRateLimitError) Error() string {
	return "GitHub release API rate limited until " + e.until.UTC().Format(time.RFC3339)
}

// ResolveGitHubToken resolves the token used by SlimeBot's GitHub release clients.
func ResolveGitHubToken(explicit string) string {
	if token := strings.TrimSpace(explicit); token != "" {
		return token
	}
	for _, name := range []string{githubTokenEnv, "GITHUB_TOKEN", "GH_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(name)); token != "" {
			return token
		}
	}
	return ""
}

// GitHubRateLimitDeadline reads GitHub's rate-limit reset and retry headers.
func GitHubRateLimitDeadline(now time.Time, header http.Header) time.Time {
	var reset time.Time
	if seconds, err := strconv.ParseInt(strings.TrimSpace(header.Get("X-RateLimit-Reset")), 10, 64); err == nil {
		reset = time.Unix(seconds, 0)
	}
	retryAfter := strings.TrimSpace(header.Get("Retry-After"))
	retry, _ := http.ParseTime(retryAfter)
	if seconds, err := strconv.ParseInt(retryAfter, 10, 64); err == nil && seconds > 0 && seconds <= int64((1<<63-1)/time.Second) {
		retry = now.Add(time.Duration(seconds) * time.Second)
	}
	if reset.After(now) && (header.Get("X-RateLimit-Remaining") == "0" || !retry.After(now)) && reset.After(retry) {
		return reset
	}
	if retry.After(now) {
		return retry
	}
	return now.Add(defaultRateLimitWait)
}

// IsGitHubRateLimited identifies a GitHub API rate-limit response.
func IsGitHubRateLimited(resp *http.Response) bool {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return false
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return true
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	return strings.Contains(strings.ToLower(string(body)), "rate limit")
}

func (s *Service) fetchAPIRelease(ctx context.Context, path string, cached apiRelease) (apiRelease, error) {
	c := s.releaseCache
	c.apiMu.Lock()
	defer c.apiMu.Unlock()

	c.mu.Lock()
	// The detached update helper and the server share the persisted cooldown.
	if disk := c.read(); disk.RateLimitedUntil.After(c.state.RateLimitedUntil) {
		c.state.RateLimitedUntil = disk.RateLimitedUntil
	}
	until := c.state.RateLimitedUntil
	c.mu.Unlock()
	if until.After(time.Now()) {
		return apiRelease{}, &githubRateLimitError{until: until}
	}

	endpoint := s.apiBaseURL + "/repos/" + strings.Trim(s.repo, "/") + "/releases/" + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return apiRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", updaterUserAgent)
	if s.githubToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.githubToken)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	if cached.ETag != "" {
		req.Header.Set("If-None-Match", cached.ETag)
	}

	client := *s.httpClient
	if s.githubToken != "" {
		client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if !sameOrigin(next.URL, via[0].URL) {
				next.Header.Del("Authorization")
			}
			if s.httpClient.CheckRedirect != nil {
				return s.httpClient.CheckRedirect(next, via)
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return apiRelease{}, fmt.Errorf("request GitHub release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && cached.ETag != "" && cached.Release.TagName != "" {
		if etag := resp.Header.Get("ETag"); etag != "" {
			cached.ETag = etag
		}
		return cached, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if !IsGitHubRateLimited(resp) {
			return apiRelease{}, fmt.Errorf("GitHub release API returned HTTP %d", resp.StatusCode)
		}
		until := c.recordRateLimit(GitHubRateLimitDeadline(time.Now(), resp.Header))
		return apiRelease{}, &githubRateLimitError{until: until}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return apiRelease{}, fmt.Errorf("read GitHub release: %w", err)
	}
	release, err := ParseLatestRelease(data)
	if err != nil {
		return apiRelease{}, fmt.Errorf("parse GitHub release: %w", err)
	}
	return apiRelease{Release: release, ETag: resp.Header.Get("ETag")}, nil
}

func (s *Service) fetchReleaseByTag(ctx context.Context, tag string) (Release, error) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return Release{}, errors.New("release tag is empty")
	}
	api, err := s.fetchAPIRelease(ctx, "tags/"+url.PathEscape(tag), apiRelease{})
	var limited *githubRateLimitError
	if s.webBaseURL == "" || !errors.As(err, &limited) {
		return api.Release, err
	}
	release, webErr := s.fetchWebReleaseByTag(ctx, tag)
	if webErr != nil {
		return Release{}, errors.Join(err, webErr)
	}
	return release, nil
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host)
}

func (s *Service) webReleaseBase() string {
	return s.webBaseURL + "/" + strings.Trim(s.repo, "/") + "/releases"
}

func (s *Service) fetchWebLatestRelease(ctx context.Context) (Release, error) {
	base := s.webReleaseBase()
	client := *s.httpClient
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := doWebRequest(ctx, &client, http.MethodGet, base+"/latest", false)
	if err != nil {
		return Release{}, fmt.Errorf("request GitHub latest release page: %w", err)
	}
	location := resp.Request.URL
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		location, err = resp.Location()
		if err != nil {
			return Release{}, fmt.Errorf("read GitHub latest release redirect: %w", err)
		}
	} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Release{}, fmt.Errorf("GitHub latest release page returned HTTP %d", resp.StatusCode)
	}

	baseURL, err := url.Parse(base + "/tag/")
	if err != nil {
		return Release{}, err
	}
	prefix, path := baseURL.EscapedPath(), location.EscapedPath()
	if !sameOrigin(location, baseURL) || len(path) <= len(prefix) || !strings.EqualFold(path[:len(prefix)], prefix) {
		return Release{}, errors.New("GitHub latest release did not resolve to a release tag")
	}
	tag, err := url.PathUnescape(path[len(prefix):])
	if err != nil || strings.TrimSpace(tag) == "" {
		return Release{}, errors.New("GitHub latest release returned an invalid tag")
	}
	return s.probeWebRelease(ctx, tag, location.String())
}

func (s *Service) fetchWebReleaseByTag(ctx context.Context, tag string) (Release, error) {
	endpoint := s.webReleaseBase() + "/tag/" + url.PathEscape(tag)
	resp, err := doWebRequest(ctx, s.httpClient, http.MethodGet, endpoint, false)
	if err != nil {
		return Release{}, fmt.Errorf("request GitHub release tag page: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Release{}, fmt.Errorf("GitHub release tag page returned HTTP %d", resp.StatusCode)
	}
	return s.probeWebRelease(ctx, tag, endpoint)
}

func (s *Service) probeWebRelease(ctx context.Context, tag, pageURL string) (Release, error) {
	release := Release{TagName: tag, Name: tag, HTMLURL: pageURL}
	name := AssetNameForPlatform(tag, s.goos, s.goarch)
	if strings.ContainsAny(name, "/\\") {
		return release, nil
	}
	endpoint := s.webReleaseBase() + "/download/" + url.PathEscape(tag) + "/" + url.PathEscape(name)
	resp, err := doWebRequest(ctx, s.httpClient, http.MethodHead, endpoint, false)
	if err == nil {
		switch resp.StatusCode {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusMethodNotAllowed, http.StatusNotImplemented:
			resp, err = doWebRequest(ctx, s.httpClient, http.MethodGet, endpoint, true)
		}
	}
	if err != nil {
		return Release{}, fmt.Errorf("probe GitHub release asset %q: %w", name, err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return release, nil
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
			return Release{}, fmt.Errorf("GitHub release asset %q resolved to a web page", name)
		}
		release.Assets = []Asset{{Name: name, DownloadURL: endpoint}}
		return release, nil
	default:
		return Release{}, fmt.Errorf("GitHub release asset %q returned HTTP %d", name, resp.StatusCode)
	}
}

// Web requests use the status, headers, and final URL only.
func doWebRequest(ctx context.Context, client *http.Client, method, endpoint string, useRange bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", updaterUserAgent)
	if useRange {
		req.Header.Set("Range", "bytes=0-0")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.Request == nil {
		resp.Request = req
	}
	return resp, nil
}
