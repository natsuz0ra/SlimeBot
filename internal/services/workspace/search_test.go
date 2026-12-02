package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSearchFilesMatchesWorkspaceRelativePaths(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"README.md", "docs/readme draft.md", "docs/guide.txt", "node_modules/readme.md", ".git/readme.md"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		query string
		paths []string
	}{
		{"", []string{"README.md", "docs/guide.txt", "docs/readme draft.md"}},
		{"READme", []string{"README.md", "docs/readme draft.md"}},
		{`docs\readme`, []string{"docs/readme draft.md"}},
		{"..", []string{}},
	} {
		paths, err := SearchFiles(t.Context(), root, tc.query)
		if err != nil || !slices.Equal(paths, tc.paths) {
			t.Fatalf("query %q = %v, %v, want %v", tc.query, paths, err, tc.paths)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := SearchFiles(ctx, root, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search = %v", err)
	}
}
