package updater

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVerifyInfoPlist(t *testing.T) {
	const valid = `<?xml version="1.0"?><plist version="1.0"><dict>
		<key>CFBundleIdentifier</key><string>com.natsuzora.slimebot.desktop</string>
		<key>LSApplicationCategoryType</key><string>public.app-category.utilities</string>
		<key>CFBundleShortVersionString</key><string>2.3.5</string>
		<key>Nested</key><dict><key>CFBundleIdentifier</key><string>other</string></dict>
	</dict></plist>`
	if err := verifyInfoPlist([]byte(valid), "v2.3.5"); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		"<plist>", "<plist><dict/></plist>",
		strings.Replace(valid, "2.3.5", "2.3.4", 1),
		strings.Replace(valid, "com.natsuzora.slimebot.desktop", "com.example", 1),
		strings.Replace(valid, "CFBundleShortVersionString", "CFBundleVersion", 1),
		strings.Replace(valid, "<key>Nested</key>", "<key>CFBundleIdentifier</key>", 1),
		"<plist><dict><key>Nested</key>" + valid + "</dict></plist>",
	} {
		if err := verifyInfoPlist([]byte(invalid), "v2.3.5"); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

func TestSwapMacAppSuccessAndRollback(t *testing.T) {
	root := t.TempDir()
	app, incoming, backup := filepath.Join(root, "SlimeBot.app"), filepath.Join(root, "incoming"), filepath.Join(root, "backup")
	if err := os.Mkdir(app, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "old"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := swapMacApp(app, incoming, backup); err == nil {
		t.Fatal("missing staged app accepted")
	}
	if _, err := os.Stat(filepath.Join(app, "old")); err != nil {
		t.Fatalf("original app not restored: %v", err)
	}
	if err := os.Mkdir(incoming, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(incoming, "new"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := swapMacApp(app, incoming, backup); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{filepath.Join(app, "new"), filepath.Join(backup, "old")} {
		if _, err := os.Stat(file); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStopMacAppAlreadyClosed(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS AppKit")
	}
	app := filepath.Join(t.TempDir(), "SlimeBot Fixture.app")
	contents := filepath.Join(app, "Contents")
	bin := filepath.Join(contents, "MacOS")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	const plist = `<?xml version="1.0"?><plist version="1.0"><dict>
		<key>CFBundleIdentifier</key><string>com.natsuzora.slimebot.desktop</string>
		<key>CFBundleExecutable</key><string>SlimeBot</string>
		<key>CFBundlePackageType</key><string>APPL</string>
	</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "SlimeBot"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if reopen, err := stopMacApp(t.Context(), app); err != nil || reopen {
		t.Fatalf("stop closed fixture: reopen=%t, err=%v", reopen, err)
	}
}

func TestCopyHelperExecutable(t *testing.T) {
	source := filepath.Join(t.TempDir(), "slimebot.exe")
	if err := os.WriteFile(source, []byte("test image"), 0600); err != nil {
		t.Fatal(err)
	}
	copyPath, err := copyHelperExecutable(source)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(copyPath)
	if filepath.Dir(copyPath) != filepath.Clean(os.TempDir()) || !strings.HasPrefix(filepath.Base(copyPath), "slimebot-update-helper-") || filepath.Ext(copyPath) != ".exe" {
		t.Fatalf("unexpected helper path %s", copyPath)
	}
	data, err := os.ReadFile(copyPath)
	if err != nil || string(data) != "test image" {
		t.Fatalf("invalid copy: %q %v", data, err)
	}
}

func TestHelperCommandPropagatesOriginalExecutable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "resources", "bin", "slimebot.exe")
	if err := os.WriteFile(filepath.Join(dir, "SlimeBot.exe"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	statusFile := filepath.Join(dir, "status.json")
	// A missing target version stops the helper before it contacts GitHub.
	err := RunCommand(t.Context(), []string{"--helper", "--status-file", statusFile, "--executable", exe}, nil, nil)
	if err == nil {
		t.Fatal("missing version accepted")
	}
	status, err := NewStatusStore(statusFile).Read(t.Context())
	want := DetectInstallTarget(exe, runtime.GOOS)
	if err != nil || status.Phase != PhaseFailed || status.InstallKind != want.Kind || status.InstallPath != want.AppPath {
		t.Fatalf("helper status: %+v %v", status, err)
	}
}
