package workspace

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestGitBranchSwitchPreservesWorkingFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if _, _, err := runGit(t.Context(), root, 4096, append([]string{"-c", "user.name=Workspace", "-c", "user.email=workspace@example.test", "-c", "core.autocrlf=false"}, args...)...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	git("init", "-b", "main")
	writeWorkspaceFile(t, root, "project/tracked.txt", []byte("base\n"))
	writeWorkspaceFile(t, root, ".gitignore", []byte("local.txt\n"))
	git("add", ".")
	git("commit", "-m", "base")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	git("switch", "-c", "feature/test")
	writeWorkspaceFile(t, root, "project/tracked.txt", []byte("feature\n"))
	writeWorkspaceFile(t, root, "local.txt", []byte("tracked-by-feature\n"))
	git("add", "project/tracked.txt")
	git("add", "-f", "local.txt")
	git("commit", "-m", "feature changes these files")
	git("switch", "main")

	project := filepath.Join(root, "project")
	branches, err := ListBranches(t.Context(), project)
	if err != nil || len(branches) != 2 || !slices.Contains(branches, GitBranch{Name: "main", Current: true, Default: true}) || !slices.Contains(branches, GitBranch{Name: "feature/test"}) {
		t.Fatalf("branches = %+v, error = %v", branches, err)
	}
	checkout, err := GitRoot(t.Context(), project)
	wantRoot, rootErr := canonicalRoot(root)
	if err != nil || rootErr != nil || checkout != wantRoot {
		t.Fatalf("checkout = %q, error = %v, want %q, error = %v", checkout, err, wantRoot, rootErr)
	}
	for _, name := range []string{"--discard-changes", "origin/main", "HEAD", "missing"} {
		if err := SwitchBranch(t.Context(), checkout, name); !errors.Is(err, ErrInvalidGitBranch) {
			t.Fatalf("switch %q = %v", name, err)
		}
	}
	writeWorkspaceFile(t, root, "scratch.txt", []byte("keep untracked work\n"))
	for _, localPath := range []string{"project/tracked.txt", "local.txt"} {
		writeWorkspaceFile(t, root, localPath, []byte("keep local work\n"))
		if err := SwitchBranch(t.Context(), checkout, "feature/test"); !errors.Is(err, ErrGitSwitchRejected) {
			t.Fatalf("switch would overwrite %s: %v", localPath, err)
		}
		if data, err := os.ReadFile(filepath.Join(root, localPath)); err != nil || string(data) != "keep local work\n" {
			t.Fatalf("local content = %q, error = %v", data, err)
		}
		if localPath == "local.txt" {
			if err := os.Remove(filepath.Join(root, localPath)); err != nil {
				t.Fatal(err)
			}
		} else {
			writeWorkspaceFile(t, root, localPath, []byte("base\n"))
		}
	}
	if err := SwitchBranch(t.Context(), checkout, "feature/test"); err != nil {
		t.Fatal(err)
	}
	status, err := Status(t.Context(), root)
	if err != nil || status.Branch != "feature/test" || len(status.Changes) != 1 || status.Changes[0].Path != "scratch.txt" {
		t.Fatalf("status after switch = %+v, error = %v", status, err)
	}
}
