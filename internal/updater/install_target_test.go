package updater

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectInstallTarget(t *testing.T) {
	const suffix = "/Contents/Resources/bin/slimebot"
	for _, bundle := range []string{"/Applications/SlimeBot.app", "/Users/test/Applications/My SlimeBot.app"} {
		got := DetectInstallTarget(bundle+suffix, "darwin")
		if got.Kind != InstallKindDesktop || got.AppPath != bundle || got.RelocateRequired {
			t.Errorf("bundle %q: %+v", bundle, got)
		}
	}
	for _, bundle := range []string{"/Volumes/SlimeBot/SlimeBot.app", "/private/var/folders/abc/AppTranslocation/id/d/SlimeBot.app"} {
		got := DetectInstallTarget(bundle+suffix, "darwin")
		if got.Kind != InstallKindDesktop || !got.RelocateRequired || !strings.Contains(got.Reason, "Applications") {
			t.Errorf("unsafe location %q: %+v", bundle, got)
		}
	}
	for _, exe := range []string{"/usr/local/bin/slimebot", "/Applications/SlimeBot.app/bin/slimebot", "/tmp/data" + suffix, "/tmp/A.app" + suffix + "-cli"} {
		if got := DetectInstallTarget(exe, "darwin"); got.Kind != InstallKindCLI || got.AppPath != "" {
			t.Errorf("standalone %q: %+v", exe, got)
		}
	}
	if got := DetectInstallTarget("/tmp/Foo.app"+suffix, "linux"); got.Kind != InstallKindCLI {
		t.Errorf("unexpected linux target: %+v", got)
	}
}

func TestWindowsDesktopRequiresLauncher(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Custom Install")
	exe := filepath.Join(dir, "resources", "bin", "slimebot.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, nil, 0755); err != nil {
		t.Fatal(err)
	}
	if got := DetectInstallTarget(exe, "windows"); got.Kind != InstallKindCLI {
		t.Fatalf("missing SlimeBot.exe: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "SlimeBot.exe"), nil, 0755); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := DetectInstallTarget(exe, "windows"); got.Kind != InstallKindDesktop || got.AppPath != resolved {
		t.Fatalf("desktop: %+v", got)
	}
	if got := DetectInstallTarget(filepath.Join(dir, "bin", "slimebot.exe"), "windows"); got.Kind != InstallKindCLI {
		t.Fatalf("unexpected desktop: %+v", got)
	}
}

func TestDetectInstallTargetResolvesSymlink(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "SlimeBot.app")
	exe := filepath.Join(bundle, "Contents", "Resources", "bin", "slimebot")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, nil, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "slimebot")
	if err := os.Symlink(exe, link); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if got := DetectInstallTarget(link, "darwin"); got.Kind != InstallKindDesktop || got.AppPath != filepath.ToSlash(resolved) {
		t.Fatalf("symlink: %+v", got)
	}
}

func TestAssetNameForTarget(t *testing.T) {
	for _, tc := range []struct {
		os, arch string
		kind     InstallKind
		want     string
	}{
		{"darwin", "arm64", InstallKindDesktop, "SlimeBot-2.3.5-macos-universal.zip"},
		{"darwin", "amd64", InstallKindDesktop, "SlimeBot-2.3.5-macos-universal.zip"},
		{"windows", "amd64", InstallKindDesktop, "SlimeBot-2.3.5-windows-x64.exe"},
		{"windows", "arm64", InstallKindDesktop, "slimebot-v2.3.5-windows-arm64.zip"},
		{"linux", "amd64", InstallKindDesktop, "slimebot-v2.3.5-linux-amd64.tar.gz"},
		{"darwin", "arm64", InstallKindCLI, "slimebot-v2.3.5-darwin-arm64.tar.gz"},
		{"windows", "amd64", InstallKindCLI, "slimebot-v2.3.5-windows-amd64.zip"},
	} {
		if got := AssetNameForTarget(" v2.3.5 ", tc.os, tc.arch, tc.kind); got != tc.want {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}

func TestDesktopCheckApplyAndRelocation(t *testing.T) {
	t.Setenv("SLIMEBOT_FAKE_UPDATE", "")
	const asset = "SlimeBot-2.3.5-macos-universal.zip"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v2.3.5","assets":[{"name":%q}]}`, asset)
	}))
	defer server.Close()
	var helper HelperOptions
	opts := testServiceOptions(t, server)
	opts.GOOS, opts.GOARCH = "darwin", "arm64"
	const suffix = "/SlimeBot.app/Contents/Resources/bin/slimebot"
	opts.ExecutablePath = "/Applications" + suffix
	opts.HelperStarter = func(_ context.Context, h HelperOptions) error { helper = h; return nil }
	s := NewService(opts)
	check, err := s.Check(t.Context(), true)
	if err != nil || !check.CanApply || check.InstallKind != InstallKindDesktop || check.InstallPath != "/Applications/SlimeBot.app" || check.AssetName != asset {
		t.Fatalf("check: %+v %v", check, err)
	}
	job, err := s.Apply(t.Context(), ApplyRequest{TargetVersion: check.Latest})
	if err != nil || job.InstallKind != check.InstallKind || job.InstallPath != check.InstallPath || helper.ExecutablePath != opts.ExecutablePath {
		t.Fatalf("apply: %+v %+v %v", job, helper, err)
	}
	stored, err := s.Status(t.Context())
	if err != nil || stored.InstallKind != job.InstallKind || stored.InstallPath != job.InstallPath {
		t.Fatalf("status: %+v %v", stored, err)
	}
	opts.ExecutablePath = "/Volumes/SlimeBot" + suffix
	s = NewService(opts)
	check, err = s.Check(t.Context(), false)
	if err != nil || check.CanApply || !strings.Contains(check.Reason, "Applications") {
		t.Fatalf("relocation check: %+v %v", check, err)
	}
	if _, err := s.Apply(t.Context(), ApplyRequest{TargetVersion: check.Latest}); err == nil || err.Error() != check.Reason {
		t.Fatalf("explicit version bypassed relocation: %v", err)
	}
}

func TestDesktopWebFallbackProbesDesktopAsset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || !strings.HasSuffix(r.URL.Path, "/download/v2.3.5/SlimeBot-2.3.5-macos-universal.zip") {
			t.Errorf("unexpected probe: %s %s", r.Method, r.URL)
		}
	}))
	defer server.Close()
	opts := testServiceOptions(t, server)
	opts.WebBaseURL, opts.GOOS = server.URL, "darwin"
	opts.ExecutablePath = "/Applications/SlimeBot.app/Contents/Resources/bin/slimebot"
	s := NewService(opts)
	release, err := s.probeWebRelease(t.Context(), "v2.3.5", server.URL)
	if err != nil || len(release.Assets) != 1 || release.Assets[0].Name != s.assetName("v2.3.5") {
		t.Fatalf("web release: %+v %v", release, err)
	}
}

func TestPrintCheckResultTarget(t *testing.T) {
	for kind, want := range map[InstallKind]string{InstallKindDesktop: "Desktop App (/Applications/SlimeBot.app)", InstallKindCLI: "CLI"} {
		var out bytes.Buffer
		printCheckResult(&out, CheckResult{InstallKind: kind, InstallPath: "/Applications/SlimeBot.app"})
		if !strings.Contains(out.String(), "Target: "+want+"\n") {
			t.Errorf("got %s", out.String())
		}
	}
}
