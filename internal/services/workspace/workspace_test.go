package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitPermissionDenied(t *testing.T) {
	for _, diagnostic := range []string{
		"warning: could not open directory 'Documents/': Operation not permitted\n",
		"fatal: cannot change to 'Desktop': Permission denied\n",
	} {
		if !gitPermissionDenied(diagnostic) {
			t.Errorf("missed %q", diagnostic)
		}
	}
	if gitPermissionDenied("fatal: not a git repository") {
		t.Fatal("ordinary Git errors must remain retryable")
	}
}

func writeWorkspaceFile(t *testing.T, root, path string, content []byte) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, content, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceFileAndTree(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFile(t, root, "src/main.go", []byte("package workspace\n"))
	writeWorkspaceFile(t, root, "data.bin", []byte{0, 1, 2})
	writeWorkspaceFile(t, root, "large.txt", []byte(strings.Repeat("x", MaxPreviewBytes+2)))
	writeWorkspaceFile(t, root, ".gitignore", []byte("node_modules"))
	writeWorkspaceFile(t, root, "node_modules/example", []byte("example"))
	tree, err := OpenTree(root, "", false)
	if err != nil || len(tree) != 3 || tree[0].Name != "src" || !tree[0].IsDirectory {
		t.Fatalf("tree = %+v, %v", tree, err)
	}
	tree, err = OpenTree(root, ".", true)
	if err != nil || len(tree) != 5 {
		t.Fatalf("hidden tree = %+v, %v", tree, err)
	}
	for _, tt := range []struct {
		path              string
		language          string
		binary, truncated bool
	}{
		{"src/main.go", "go", false, false},
		{"data.bin", "", true, false},
		{"large.txt", "", false, true},
	} {
		preview, err := ReadFile(root, tt.path)
		if err != nil || preview.Language != tt.language || preview.Binary != tt.binary || preview.Truncated != tt.truncated ||
			(tt.binary && preview.Content != "") || (tt.truncated && len(preview.Content) != MaxPreviewBytes) {
			t.Fatalf("file %s: language=%q binary=%t truncated=%t len=%d: %v", tt.path, preview.Language, preview.Binary, preview.Truncated, len(preview.Content), err)
		}
	}
	for _, path := range []string{"../outside", "src/../../outside", "..\\outside"} {
		if _, err := ReadFile(root, path); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("accepted %q: %v", path, err)
		}
	}
	for _, path := range []string{"../outside", "src/../../outside", "..\\outside", "/outside", "C:/outside", filepath.ToSlash(root)} {
		if _, err := Diff(context.Background(), root, path, false); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("diff accepted %q: %v", path, err)
		}
	}
}

func TestWorkspaceFileAllowsAbsolutePathOutside(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeWorkspaceFile(t, outside, "viewer/README.txt", []byte("external preview\n"))
	absolute := filepath.Join(outside, "viewer", "README.txt")
	preview, err := ReadFile(root, absolute)
	if err != nil || preview.Content != "external preview\n" || !filepath.IsAbs(preview.Path) {
		t.Fatalf("absolute preview = %+v, %v", preview, err)
	}
	if _, err := ReadFile(root, filepath.ToSlash(root)); !errors.Is(err, ErrNotFile) {
		t.Fatalf("absolute directory preview: %v", err)
	}
}

func TestWorkspaceRejectsEscapingSymlinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeWorkspaceFile(t, outside, "secret.txt", []byte("outside"))
	writeWorkspaceFile(t, root, "inside.txt", []byte("inside"))
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if err := os.Symlink("inside.txt", filepath.Join(root, "inside-link")); err != nil {
		t.Fatal(err)
	}
	if file, err := ReadFile(root, "inside-link"); err != nil || file.Content != "inside" {
		t.Fatalf("safe link: %+v %v", file, err)
	}
	if _, err := ReadFile(root, "escape/secret.txt"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("escaping preview: %v", err)
	}
	if _, err := OpenTree(root, "escape", true); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("escaping tree: %v", err)
	}
	if _, err := Diff(context.Background(), root, "escape/missing.txt", false); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("escaping deleted path: %v", err)
	}
}

func TestGitWorkspaceStatusAndDiffInSubdirectory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	ctx := context.Background()
	plain, err := Status(ctx, t.TempDir())
	if err != nil || plain.IsRepo {
		t.Fatalf("plain directory: %+v %v", plain, err)
	}
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		git := exec.Command("git", append([]string{"-c", "user.name=Workspace", "-c", "user.email=workspace@example.test", "-c", "core.autocrlf=false"}, args...)...)
		git.Dir = root
		if output, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, output, err)
		}
	}
	git("init", "-b", "main")
	writeWorkspaceFile(t, root, "project/a file.txt", []byte("before\n"))
	writeWorkspaceFile(t, root, "project/delete.txt", []byte("old\n"))
	writeWorkspaceFile(t, root, "other/outside.txt", []byte("other\n"))
	writeWorkspaceFile(t, root, "project/original.txt", []byte("same content\n"))
	git("add", ".")
	git("commit", "-m", "base")
	writeWorkspaceFile(t, root, "project/a file.txt", []byte("staged\n"))
	git("add", "project/a file.txt")
	writeWorkspaceFile(t, root, "project/a file.txt", []byte("unstaged\n"))
	if err := os.Remove(filepath.Join(root, "project", "delete.txt")); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, root, "project/new.txt", []byte("new without newline"))
	writeWorkspaceFile(t, root, "project/binary.bin", []byte{0, 1, 2})
	writeWorkspaceFile(t, root, "other/outside.txt", []byte("changed outside\n"))
	sub := filepath.Join(root, "project")
	status, err := Status(ctx, sub)
	if err != nil || status.Branch != "main" || len(status.Changes) != 4 || status.Changes[0].Path != "a file.txt" || status.Changes[0].Staged != "M" || status.Changes[0].Unstaged != "M" {
		t.Fatalf("status = %+v, %v", status, err)
	}
	wantStats := map[string]GitLineStats{
		"a file.txt": {Added: 1, Deleted: 1},
		"delete.txt": {Deleted: 1},
		"new.txt":    {Added: 1},
		"binary.bin": {Binary: true},
	}
	for _, change := range status.Changes {
		if got := change.UnstagedStats; got == nil || *got != wantStats[change.Path] {
			t.Errorf("unstaged %q = %+v, want %+v", change.Path, got, wantStats[change.Path])
		}
	}
	if got := status.Changes[0].StagedStats; got == nil || *got != wantStats["a file.txt"] {
		t.Errorf("staged stats = %+v", got)
	}
	for _, tt := range []struct {
		path   string
		staged bool
		text   string
	}{
		{"a file.txt", true, "+staged"},
		{"a file.txt", false, "+unstaged"},
		{"delete.txt", false, "-old"},
		{"new.txt", false, "\\ No newline at end of file"},
	} {
		diff, err := Diff(ctx, sub, tt.path, tt.staged)
		if err != nil || !strings.Contains(diff.Diff, tt.text) {
			t.Errorf("diff %q staged=%t: %+v, %v", tt.path, tt.staged, diff, err)
		}
	}
	diff, err := Diff(ctx, sub, "binary.bin", false)
	if err != nil || !diff.Binary || diff.Diff != "" {
		t.Fatalf("binary diff = %+v, %v", diff, err)
	}
	git("mv", "project/original.txt", "project/renamed.txt")
	rename, err := Diff(ctx, sub, "renamed.txt", true, "original.txt")
	if err != nil || !strings.Contains(rename.Diff, "rename from original.txt") || !strings.Contains(rename.Diff, "rename to renamed.txt") {
		t.Errorf("rename diff = %+v, %v", rename, err)
	}

}

func TestStatusLimitsChangesAndParsesRenames(t *testing.T) {
	var test strings.Builder
	test.WriteString("# branch.ab +3 -2\x002 R. N... 100644 100644 100644 old new R100 nested/new name\x00nested/old name\x00")
	for n := range maxGitChanges {
		fmt.Fprintf(&test, "? nested/file-%d\x00", n)
	}
	status := parseStatus(test.String(), "nested/")
	if len(status.Changes) != maxGitChanges || !status.Truncated || status.Ahead != 3 || status.Behind != 2 ||
		status.Changes[0].OldPath != "old name" || status.Changes[0].Path != "new name" {
		t.Fatalf("invalid parsed status %+v", status.Changes[:min(2, len(status.Changes))])
	}
}

func TestReadImageFileSupportsRelativeAndAbsoluteAndRejectsUnsafeFiles(t *testing.T) {
	root := t.TempDir()
	// Minimal valid 1x1 PNG header/bytes recognized by http.DetectContentType.
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	}
	writeWorkspaceFile(t, root, "assets/plot.png", pngBytes)
	writeWorkspaceFile(t, root, "assets/fake.png", []byte("not really a png"))
	writeWorkspaceFile(t, root, "assets/icon.svg", []byte("<svg></svg>"))
	writeWorkspaceFile(t, root, "secret.txt", []byte("secret"))

	relImg, err := ReadImageFile(root, "./assets/plot.png")
	if err != nil || relImg.ContentType != "image/png" || len(relImg.Data) != len(pngBytes) {
		t.Fatalf("relative png = %+v, %v", relImg, err)
	}

	absPath := filepath.Join(root, "assets", "plot.png")
	absImg, err := ReadImageFile("", absPath)
	if err != nil || absImg.ContentType != "image/png" {
		t.Fatalf("absolute png = %+v, %v", absImg, err)
	}

	if _, err := ReadImageFile(root, "../outside.png"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for traversal, got %v", err)
	}
	if _, err := ReadImageFile(root, "assets/fake.png"); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("expected ErrUnsupportedImage for spoofed png, got %v", err)
	}
	if _, err := ReadImageFile(root, "assets/icon.svg"); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("expected ErrUnsupportedImage for svg, got %v", err)
	}
	if _, err := ReadImageFile(root, "secret.txt"); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("expected ErrUnsupportedImage for txt, got %v", err)
	}
}
