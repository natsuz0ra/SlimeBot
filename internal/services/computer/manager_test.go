package computer

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReleaseDiscoveryUsesPrereleasesSemverETagAndRateLimit(t *testing.T) {
	t.Setenv("SLIMEBOT_GITHUB_TOKEN", "test-token")
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/releases?per_page=30" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected GitHub request: %s", r.URL.RequestURI())
		}
		call := requests.Add(1)
		if call > 1 && r.Header.Get("If-None-Match") != `"fake-etag"` {
			t.Error("cached ETag was not sent")
		}
		switch call {
		case 1:
			w.Header().Set("ETag", `"fake-etag"`)
			_, _ = io.WriteString(w, `[
				{"tag_name":"sandbox-v100.0.0"},
				{"tag_name":"cua-driver-rs-v9.0.0-rc1","prerelease":true},
				{"tag_name":"cua-driver-rs-v0.9.99","prerelease":true},
				{"tag_name":"cua-driver-rs-v0.10.0","prerelease":true},
				{"tag_name":"cua-driver-rs-v99.1.1","draft":true}
			]`)
		case 2:
			w.WriteHeader(http.StatusNotModified)
		case 3:
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			t.Error("requested GitHub during rate-limit cooldown")
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	m := newManager(dir, srv.URL+"/releases", srv.Client())
	for range 3 {
		r, err := m.releases.discover(t.Context(), "", true)
		if err != nil || r.version() != "0.10.0" {
			t.Fatalf("discovery: %+v, %v", r, err)
		}
	}
	reopened := newManager(dir, srv.URL+"/releases", srv.Client())
	r, err := reopened.releases.discover(t.Context(), "", true)
	if err != nil || r.version() != "0.10.0" || requests.Load() != 3 {
		t.Fatalf("persisted rate limiting: %+v, %v, %d requests", r, err, requests.Load())
	}
}

func TestReleaseDiscoveryFallsBackToPinnedAssets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	m := newManager(t.TempDir(), srv.URL, srv.Client())
	r, err := m.releases.discover(t.Context(), "", true)
	if err != nil || r.version() != pinnedVersion {
		t.Fatalf("pinned fallback: %+v, %v", r, err)
	}
	name, _, _ := platformAsset(pinnedVersion, "windows", "amd64")
	if _, ok := r.asset(name); !ok {
		t.Fatalf("pinned release missing %s", name)
	}
	if _, ok := r.asset("SHA256SUMS"); !ok {
		t.Fatal("pinned release must verify upstream checksums")
	}
}

func TestManagedInstallUpdateCancelRollbackAndUninstall(t *testing.T) {
	t.Setenv(overrideEnv, "")
	var newest atomic.Int32
	newest.Store(1)
	cancelDownload := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		version := func(n int32) string { return fmt.Sprintf("0.%d.0", 20+n) }
		releaseAsset := func(v string) string {
			name, _, _ := platformAsset(v, "windows", "amd64")
			return name
		}
		makeRelease := func(v string) release {
			name := releaseAsset(v)
			return release{Tag: driverTag + v, URL: base + "/tag/" + v, Assets: []asset{
				{Name: name, URL: base + "/download/" + v + "/archive"},
				{Name: "SHA256SUMS", URL: base + "/download/" + v + "/checksums"},
			}}
		}
		if r.URL.Path == "/releases" {
			var versions []release
			for n := int32(1); n <= newest.Load(); n++ {
				versions = append(versions, makeRelease(version(n)))
			}
			_ = json.NewEncoder(w).Encode(versions)
			return
		}
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) != 4 {
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		v, operation := parts[2], parts[3]
		binary := v
		if v == "0.25.0" {
			binary = "0.19.0"
		}
		archive := zipBytes(t, map[string]string{"package/cua-driver.exe": binary, "package/sdk/unused": "ignored"})
		if operation == "checksums" {
			sum := sha256.Sum256(archive)
			if v == "0.24.0" {
				sum = [32]byte{}
			}
			fmt.Fprintf(w, "%x *%s\n", sum, releaseAsset(v))
			return
		}
		if v == "0.26.0" {
			w.Header().Set("Content-Length", "1024")
			_, _ = w.Write([]byte("partial archive"))
			w.(http.Flusher).Flush()
			close(cancelDownload)
			<-r.Context().Done()
			return
		}
		_, _ = w.Write(archive)
	}))
	defer srv.Close()
	dir := t.TempDir()
	m := newManager(dir, srv.URL+"/releases", srv.Client())
	m.goos, m.goarch = "windows", "amd64"
	m.probe = func(_ context.Context, binary string) (manifest, error) {
		data, err := os.ReadFile(binary)
		return manifest{Version: string(data)}, err
	}
	var activations []string
	m.activate = func(_ context.Context, transition func() error) error {
		activations = append(activations, m.managed().Version)
		return transition()
	}
	t.Cleanup(m.close)

	wait := func(job *installJob) InstallState {
		t.Helper()
		select {
		case <-job.done:
			return job.state
		case <-time.After(10 * time.Second):
			t.Fatal("installation did not finish")
			return InstallState{}
		}
	}
	start := func(operation, v string) *installJob {
		t.Helper()
		job, _, err := m.start(operation, v)
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	first := wait(start("install", "0.21.0"))
	if first.Stage != "complete" || first.DownloadedBytes <= 0 || first.TotalBytes != first.DownloadedBytes || m.managed().Version != "0.21.0" {
		t.Fatalf("unexpected first install: %+v, binary %+v", first, m.managed())
	}
	if _, err := os.Stat(filepath.Join(dir, "releases", "0.21.0", "sdk")); !os.IsNotExist(err) {
		t.Fatalf("staged SDK was kept: %v", err)
	}
	for n := int32(2); n <= 3; n++ {
		newest.Store(n)
		if state := wait(start("update", "")); state.Stage != "complete" {
			t.Fatalf("update failed: %+v", state)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "releases"))
	var installed []string
	for _, entry := range entries {
		installed = append(installed, entry.Name())
	}
	if !reflect.DeepEqual(installed, []string{"0.22.0", "0.23.0"}) || m.managed().Version != "0.23.0" {
		t.Fatalf("retained releases: %v", installed)
	}
	pointer := filepath.Join(dir, "current.json")
	before, _ := os.ReadFile(pointer)
	for _, tc := range []struct {
		release   int32
		errorText string
	}{{4, "SHA256 mismatch"}, {5, "contains cua-driver 0.19.0"}} {
		newest.Store(tc.release)
		state := wait(start("update", ""))
		after, _ := os.ReadFile(pointer)
		if state.Stage != "failed" || !strings.Contains(state.Error, tc.errorText) || !bytes.Equal(before, after) {
			t.Fatalf("bad update changed current.json: state=%+v, pointer=%s", state, after)
		}
	}
	newest.Store(6)
	job := start("update", "")
	select {
	case <-cancelDownload:
	case <-time.After(10 * time.Second):
		t.Fatal("cancellable download did not start")
	}
	if again := start("update", ""); again != job {
		t.Fatal("concurrent update should share the job")
	}
	if _, _, err := m.start("install", "0.20.0"); err != ErrBusy {
		t.Fatalf("conflicting install request: %v", err)
	}
	if err := m.Uninstall(t.Context()); err != ErrBusy {
		t.Fatalf("uninstall while downloading: %v", err)
	}
	m.Cancel()
	state := wait(job)
	after, _ := os.ReadFile(pointer)
	if state.Stage != "canceled" || !bytes.Equal(before, after) {
		t.Fatalf("canceled update: %+v, active: %s", state, after)
	}

	override := filepath.Join(t.TempDir(), "override.exe")
	if err := os.WriteFile(override, []byte("external driver"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(overrideEnv, override)
	if binary := m.resolve(); binary.Source != "env_override" || binary.Path != override {
		t.Fatalf("environment override must win: %+v", binary)
	}
	if err := m.Uninstall(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(override); err != nil || m.managed().Path != "" {
		t.Fatalf("managed uninstall affected external driver or left current release: %v", err)
	}
	if !reflect.DeepEqual(activations, []string{"", "0.21.0", "0.22.0", "0.23.0"}) {
		t.Fatalf("unexpected driver activation order: %v", activations)
	}
	staged, _ := filepath.Glob(filepath.Join(dir, ".install-*"))
	if len(staged) != 0 {
		t.Fatalf("staging directories were left behind: %v", staged)
	}
}

func TestFreshMacInstallStartsPermissionSetupAfterActivation(t *testing.T) {
	t.Setenv(overrideEnv, "")
	version := "0.73.0"
	archiveName, binary, err := platformAsset(version, "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: binary, Mode: 0755}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	checksum := sha256.Sum256(archive.Bytes())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode([]release{{Tag: driverTag + version, Assets: []asset{
				{Name: archiveName, URL: base + "/archive"},
				{Name: "SHA256SUMS", URL: base + "/checksums"},
			}}})
		case "/archive":
			_, _ = w.Write(archive.Bytes())
		case "/checksums":
			fmt.Fprintf(w, "%x *%s\n", checksum, archiveName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	m := newManager(t.TempDir(), srv.URL+"/releases", srv.Client())
	t.Cleanup(m.close)
	m.goos, m.goarch = "darwin", "arm64"
	m.probe = func(context.Context, string) (manifest, error) { return manifest{Version: version}, nil }
	m.activate = func(_ context.Context, change func() error) error { return change() }
	var calls int
	m.prepareMacDriver = func(_ context.Context, b binaryInfo) error {
		calls++
		if b != m.managed() || b.Version != version || !strings.HasSuffix(b.Path, filepath.FromSlash(binary)) {
			t.Errorf("permission setup did not receive the committed driver: %+v", b)
		}
		return fmt.Errorf("no interactive desktop")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service := &Service{manager: m}
	state, report, err := service.InstallAndDoctor(ctx, "install", "")
	if err != nil || state.Stage != "complete" || state.PermissionSetupError != "no interactive desktop" {
		t.Fatalf("permission setup failure changed installation result: %+v, %v", state, err)
	}
	if report.OK || len(report.Checks) != 1 || report.Checks[0].Name != "permission_setup" || report.Checks[0].Hint == "" {
		t.Fatalf("missing permission guidance: %+v", report)
	}
	for _, operation := range []string{"install", "update"} {
		job, _, err := m.start(operation, "")
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-job.done:
		case <-time.After(10 * time.Second):
			t.Fatal("installer did not finish")
		}
		if job.state.Stage != "complete" || calls != 1 {
			t.Fatalf("installation %s: state %+v, permission requests %d", operation, job.state, calls)
		}
		if job.state.PermissionSetupError != "" {
			t.Fatalf("existing installation retained old permission result: %+v", job.state)
		}
	}
}

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var names []string
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Error(err)
			return nil
		}
		_, _ = io.WriteString(w, files[name])
	}
	if err := zw.Close(); err != nil {
		t.Error(err)
		return nil
	}
	return buf.Bytes()
}

func TestExtractPreservesMacBundleAndRejectsArchiveTraversal(t *testing.T) {
	dir := t.TempDir()
	_, binary, _ := platformAsset("0.73.0", "darwin", "arm64")
	makeTar := func(name string, entries ...string) string {
		t.Helper()
		dst := filepath.Join(dir, name+".tar.gz")
		f, err := os.Create(dst)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		for _, entry := range entries {
			if err := tw.WriteHeader(&tar.Header{Name: entry, Mode: 0755, Size: 1}); err != nil {
				t.Fatal(err)
			}
			_, _ = io.WriteString(tw, "x")
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		_ = gz.Close()
		_ = f.Close()
		return dst
	}
	good := makeTar("good", "release/"+binary, "release/CuaDriver.app/Contents/Info.plist", "release/sdk/readme")
	payload, err := extractRelease(t.Context(), good, filepath.Join(dir, "safe"), binary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(payload, "CuaDriver.app", "Contents", "Info.plist")); err != nil {
		t.Fatalf("lost macOS bundle metadata: %v", err)
	}
	if _, err := os.Stat(filepath.Join(payload, "sdk")); !os.IsNotExist(err) {
		t.Fatalf("SDK not stripped: %v", err)
	}
	source := filepath.Join(dir, "bad.zip")
	if err := os.WriteFile(source, zipBytes(t, map[string]string{"../escape": "x"}), 0600); err != nil {
		t.Fatal(err)
	}
	for i, archive := range []string{source, makeTar("bad", "../escape")} {
		if _, err := extractRelease(t.Context(), archive, filepath.Join(dir, fmt.Sprint(i)), binary); err == nil {
			t.Fatalf("allowed unsafe archive %s", archive)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "escape")); !os.IsNotExist(err) {
		t.Fatalf("file escaped staging root: %v", err)
	}
}
