package router

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestStartupFolderAccess(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "Downloads"), 0700); err != nil {
		t.Fatal(err)
	}
	var visited []string
	blocked := blockedDesktopFolders(t.Context(), home, func(path string) error {
		visited = append(visited, filepath.Base(path))
		if path == filepath.Join(home, "Desktop") {
			return &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
		}
		return probeDesktopFolder(path)
	})
	if !slices.Equal(visited, []string{"Desktop", "Documents", "Downloads"}) || !slices.Equal(blocked, []string{"Desktop"}) {
		t.Fatalf("visited %v, blocked %v", visited, blocked)
	}
}
