package cliapp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindBundledElectronBinary(t *testing.T) {
	t.Run("windows layout", func(t *testing.T) {
		root := t.TempDir()
		electronExe := filepath.Join(root, "SlimeBot.exe")
		cliExe := filepath.Join(root, "resources", "bin", "slimebot.exe")
		if err := os.MkdirAll(filepath.Dir(cliExe), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(electronExe, []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := findBundledElectronBinary(cliExe, "windows"); got != electronExe {
			t.Fatalf("got %q, want %q", got, electronExe)
		}
	})

	t.Run("darwin bundle layout", func(t *testing.T) {
		root := t.TempDir()
		electronBin := filepath.Join(root, "Contents", "MacOS", "SlimeBot")
		cliBin := filepath.Join(root, "Contents", "Resources", "bin", "slimebot")
		if err := os.MkdirAll(filepath.Dir(electronBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(cliBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(electronBin, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := findBundledElectronBinary(cliBin, "darwin"); got != electronBin {
			t.Fatalf("got %q, want %q", got, electronBin)
		}
	})
}
