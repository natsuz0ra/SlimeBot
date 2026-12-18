package app

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestProductionImportBoundaries(t *testing.T) {
	for root, banned := range map[string][]string{
		"domain": {"repositories", "services", "server", "app"},
		"tools":  {"services"},
	} {
		t.Run(root, func(t *testing.T) {
			source := os.DirFS("..")
			err := fs.WalkDir(source, root, func(name string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() {
					if entry.Name() == "testdata" {
						return fs.SkipDir
					}
					return nil
				}
				if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
					return nil
				}
				data, err := fs.ReadFile(source, name)
				if err != nil {
					return err
				}
				// Parse source files directly to include other operating systems and build tags.
				file, err := parser.ParseFile(token.NewFileSet(), name, data, parser.ImportsOnly)
				if err != nil {
					return err
				}
				for _, declaration := range file.Imports {
					importPath, err := strconv.Unquote(declaration.Path.Value)
					if err != nil {
						return err
					}
					for _, target := range banned {
						prefix := "slimebot/internal/" + target
						if importPath == prefix || strings.HasPrefix(importPath, prefix+"/") {
							t.Errorf("%s imports %s across the %s package boundary", name, importPath, root)
						}
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
