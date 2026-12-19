package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
)

func checkDesktopFolders(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "darwin" {
		http.NotFound(w, r)
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		http.Error(w, "Home directory unavailable", http.StatusInternalServerError)
		return
	}
	blocked := blockedDesktopFolders(r.Context(), home, probeDesktopFolder)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(blocked)
}

func blockedDesktopFolders(ctx context.Context, home string, probe func(string) error) []string {
	blocked := []string{}
	for _, name := range []string{"Desktop", "Documents", "Downloads"} {
		if ctx.Err() != nil {
			break
		}
		if err := probe(filepath.Join(home, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			blocked = append(blocked, name)
		}
	}
	return blocked
}

// A stat alone does not exercise macOS directory enumeration permissions.
func probeDesktopFolder(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	_, err = dir.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
