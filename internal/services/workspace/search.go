package workspace

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const (
	maxSearchEntries = 30000
	maxSearchResults = 24
)

// SearchFiles lists workspace-relative file paths for the chat composer's @ picker.
func SearchFiles(ctx context.Context, directory, query string) ([]string, error) {
	root, err := canonicalRoot(directory)
	if err != nil {
		return nil, err
	}
	fs, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer fs.Close()

	query = strings.ToLower(strings.ReplaceAll(query, `\`, "/"))
	query = strings.TrimPrefix(query, "./")
	type match struct {
		path string
		rank int
	}
	matches := []match{}
	directories := []string{"."}
	remaining := maxSearchEntries
	for len(directories) > 0 && remaining > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := directories[0]
		directories = directories[1:]
		folder, err := openReadOnly(fs, dir)
		if err != nil {
			if dir == "." {
				return nil, err
			}
			continue
		}
		for remaining > 0 && ctx.Err() == nil {
			entries, readErr := folder.ReadDir(min(128, remaining))
			remaining -= len(entries)
			for _, entry := range entries {
				name := entry.Name()
				path := filepath.ToSlash(filepath.Join(dir, name))
				if hiddenEntry(name) || !validRelativePath(path) || strings.ContainsFunc(name, unicode.IsControl) {
					continue
				}
				if entry.IsDir() {
					directories = append(directories, filepath.FromSlash(path))
					continue
				}
				if !entry.Type().IsRegular() {
					continue
				}
				lowerPath, lowerName := strings.ToLower(path), strings.ToLower(name)
				switch {
				case query == "":
					matches = append(matches, match{path, strings.Count(path, "/")})
				case lowerPath == query || lowerName == query:
					matches = append(matches, match{path, 0})
				case strings.HasPrefix(lowerName, query) || strings.HasPrefix(lowerPath, query):
					matches = append(matches, match{path, 1})
				case strings.Contains(lowerPath, query):
					matches = append(matches, match{path, 2})
				}
			}
			if readErr != nil {
				if dir == "." && !errors.Is(readErr, io.EOF) {
					folder.Close()
					return nil, readErr
				}
				break
			}
		}
		folder.Close()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(matches, func(a, b match) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return strings.Compare(a.path, b.path)
	})
	paths := make([]string, min(len(matches), maxSearchResults))
	for i := range paths {
		paths[i] = matches[i].path
	}
	return paths, nil
}
