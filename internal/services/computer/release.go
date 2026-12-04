package computer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"slimebot/internal/updater"
)

const (
	releaseAPI    = "https://api.github.com/repos/trycua/cua/releases"
	releasePage   = "https://github.com/trycua/cua/releases"
	driverTag     = "cua-driver-rs-v"
	pinnedVersion = "0.73.0"
)

var driverVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

type asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type release struct {
	Tag    string  `json:"tag_name"`
	URL    string  `json:"html_url"`
	Assets []asset `json:"assets"`
	Draft  bool    `json:"draft"`
}

func (r release) version() string { return strings.TrimPrefix(r.Tag, driverTag) }

func (r release) asset(name string) (asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return asset{}, false
}

type releaseCache struct {
	ETag             string    `json:"etag,omitempty"`
	Releases         []release `json:"releases,omitempty"`
	RateLimitedUntil time.Time `json:"rateLimitedUntil,omitempty"`
}

type releaseClient struct {
	api       string
	client    *http.Client
	cacheFile string
	mu        sync.Mutex
}

func compareVersions(a, b string) int {
	parts := func(v string) []int {
		out := make([]int, 0, 3)
		for part := range strings.SplitSeq(v, ".") {
			n, _ := strconv.Atoi(part)
			out = append(out, n)
		}
		return out
	}
	return slices.Compare(parts(a), parts(b))
}

func (c *releaseClient) discover(ctx context.Context, version string, refresh bool) (release, error) {
	if version != "" && !driverVersion.MatchString(version) {
		return release{}, fmt.Errorf("invalid cua-driver version %q (expected X.Y.Z)", version)
	}
	if refresh {
		c.mu.Lock()
		defer c.mu.Unlock()
	}

	var cached releaseCache
	_ = readJSON(c.cacheFile, &cached)
	pick := func(releases []release) release {
		var best release
		for _, r := range releases {
			if r.Draft || !strings.HasPrefix(r.Tag, driverTag) || !driverVersion.MatchString(r.version()) {
				continue
			}
			if version == r.version() || (version == "" && (best.Tag == "" || compareVersions(r.version(), best.version()) > 0)) {
				best = r
			}
		}
		return best
	}
	best := pick(cached.Releases)
	if !refresh || cached.RateLimitedUntil.After(time.Now()) {
		if best.Tag != "" {
			return best, nil
		}
		if !refresh {
			return release{}, nil
		}
		return pinnedRelease(version, fmt.Errorf("GitHub release API rate limited until %s", cached.RateLimitedUntil.UTC().Format(time.RFC3339)))
	}
	_, err := c.fetch(ctx, c.api+"?per_page=30", &cached)
	if err == nil {
		best = pick(cached.Releases)
		if best.Tag != "" {
			return best, nil
		}
		if version != "" {
			var requested release
			requested, err = c.fetch(ctx, c.api+"/tags/"+driverTag+version, &cached)
			if err == nil && !requested.Draft && requested.Tag == driverTag+version {
				return requested, nil
			}
		}
	}
	if ctx.Err() != nil {
		return release{}, ctx.Err()
	}
	if best.Tag != "" {
		return best, nil
	}
	return pinnedRelease(version, err)
}

func pinnedRelease(version string, cause error) (release, error) {
	if version != "" && version != pinnedVersion {
		return release{}, errors.Join(fmt.Errorf("cua-driver release %s is unavailable", version), cause)
	}
	tag := driverTag + pinnedVersion
	r := release{Tag: tag, URL: releasePage + "/tag/" + tag}
	for _, name := range []string{
		"cua-driver-rs-" + pinnedVersion + "-darwin-universal.tar.gz",
		"cua-driver-rs-" + pinnedVersion + "-windows-x86_64-binary.zip",
		"cua-driver-rs-" + pinnedVersion + "-windows-arm64-binary.zip",
		"cua-driver-rs-" + pinnedVersion + "-linux-x86_64-binary.tar.gz",
		"cua-driver-rs-" + pinnedVersion + "-linux-arm64-binary.tar.gz",
		"SHA256SUMS",
	} {
		r.Assets = append(r.Assets, asset{Name: name, URL: releasePage + "/download/" + tag + "/" + name})
	}
	return r, nil
}

func (c *releaseClient) fetch(ctx context.Context, endpoint string, cached *releaseCache) (release, error) {
	list := strings.HasSuffix(endpoint, "?per_page=30")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "SlimeBot-CuaDriver")
	if token := updater.ResolveGitHubToken(""); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	if list && cached.ETag != "" {
		req.Header.Set("If-None-Match", cached.ETag)
	}
	client := *c.client
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if next.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(next.URL.Host, via[0].URL.Host) {
			next.Header.Del("Authorization")
		}
		if c.client.CheckRedirect != nil {
			return c.client.CheckRedirect(next, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return release{}, err
	}
	defer resp.Body.Close()
	switch {
	case list && resp.StatusCode == http.StatusNotModified:
		return release{}, nil
	case resp.StatusCode == http.StatusTooManyRequests || updater.IsGitHubRateLimited(resp):
		cached.RateLimitedUntil = updater.GitHubRateLimitDeadline(time.Now(), resp.Header)
		_ = writeJSON(c.cacheFile, cached)
	case resp.StatusCode == http.StatusOK:
		decoder := json.NewDecoder(io.LimitReader(resp.Body, 16<<20))
		if !list {
			var r release
			err := decoder.Decode(&r)
			return r, err
		}
		var releases []release
		if err := decoder.Decode(&releases); err != nil {
			return release{}, err
		}
		*cached = releaseCache{ETag: resp.Header.Get("ETag"), Releases: releases}
		_ = writeJSON(c.cacheFile, cached)
		return release{}, nil
	}
	return release{}, fmt.Errorf("GitHub release API returned %s", resp.Status)
}

func platformAsset(version, goos, goarch string) (name, binary string, err error) {
	prefix := "cua-driver-rs-" + version + "-"
	arch := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[goarch]
	switch {
	case goos == "darwin":
		return prefix + "darwin-universal.tar.gz", "CuaDriver.app/Contents/MacOS/cua-driver", nil
	case goos == "windows" && arch != "":
		return prefix + "windows-" + arch + "-binary.zip", "cua-driver.exe", nil
	case goos == "linux" && arch != "":
		return prefix + "linux-" + arch + "-binary.tar.gz", "cua-driver", nil
	}
	return "", "", fmt.Errorf("cua-driver does not publish a binary for %s/%s", goos, goarch)
}

func (c *releaseClient) getAsset(ctx context.Context, a asset) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download %s: %s", a.Name, resp.Status)
	}
	return resp, nil
}

func (c *releaseClient) download(ctx context.Context, a asset, dst string, progress func(int64, int64)) (string, error) {
	resp, err := c.getAsset(ctx, a)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	total := resp.ContentLength
	if total < 0 {
		total = a.Size
	}
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	reader := &progressReader{Reader: resp.Body, progress: func(n int64) { progress(n, total) }}
	progress(0, total)
	_, copyErr := io.Copy(io.MultiWriter(f, hash), reader)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type progressReader struct {
	io.Reader
	progress func(int64)
	total    int64
}

func (r *progressReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.total += int64(n)
		r.progress(r.total)
	}
	return n, err
}

func (c *releaseClient) verifyChecksum(ctx context.Context, r release, name, actual string) error {
	for _, checksumName := range []string{name + ".sha256", "SHA256SUMS", "checksums.txt"} {
		a, ok := r.asset(checksumName)
		if !ok {
			continue
		}
		resp, err := c.getAsset(ctx, a)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if err != nil {
			return err
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			fields := strings.Fields(line)
			switch {
			case len(fields) == 1 && checksumName == name+".sha256":
			case len(fields) == 2 && filepath.Base(strings.TrimPrefix(fields[1], "*")) == name:
			default:
				continue
			}
			if !strings.EqualFold(fields[0], actual) {
				return fmt.Errorf("SHA256 mismatch for %s", name)
			}
			return nil
		}
		return fmt.Errorf("%s contains no SHA256 for %s", checksumName, name)
	}
	return nil
}
