package workspace

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

var ErrInvalidGitBranch = errors.New("select an existing local branch")
var ErrGitSwitchRejected = errors.New("Git refused to switch branches")

type GitBranch struct {
	Name    string `json:"name"`
	Current bool   `json:"current,omitempty"`
	Default bool   `json:"default,omitempty"`
}

// GitRoot resolves the checkout that Git operations live in, including linked worktrees.
func GitRoot(ctx context.Context, directory string) (string, error) {
	dir, err := canonicalRoot(directory)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	root, _, err := runGit(ctx, dir, 8192, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root, err = canonicalRoot(strings.TrimRight(root, "\r\n"))
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(relative) {
		return "", ErrInvalidPath
	}
	return root, nil
}

func ListBranches(ctx context.Context, directory string) ([]GitBranch, error) {
	root, err := GitRoot(ctx, directory)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	const remoteHead = "refs/remotes/origin/HEAD"
	const remotePrefix = "refs/remotes/origin/"
	raw, truncated, err := runGit(ctx, root, 1<<20, "for-each-ref", "--sort=refname", "--sort=-committerdate",
		"--format=%(refname)%00%(HEAD)%00%(symref)", "refs/heads/", remoteHead)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, errors.New("Git branch list exceeds the size limit")
	}
	branches := []GitBranch{}
	defaultBranch := ""
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "\x00")
		if len(fields) != 3 {
			continue
		}
		if name, local := strings.CutPrefix(fields[0], "refs/heads/"); local {
			branches = append(branches, GitBranch{Name: name, Current: fields[1] == "*"})
		} else if fields[0] == remoteHead {
			defaultBranch, _ = strings.CutPrefix(fields[2], remotePrefix)
		}
	}
	for i := range branches {
		branches[i].Default = branches[i].Name == defaultBranch
	}
	return branches, nil
}

// SwitchBranch only checks out an existing local branch. Git keeps compatible
// working changes and rejects any overwrite, including ignored files.
func SwitchBranch(ctx context.Context, root, name string) error {
	if name == "" || len(name) > 1024 || strings.TrimSpace(name) != name || strings.HasPrefix(name, "-") || strings.ContainsRune(name, 0) {
		return ErrInvalidGitBranch
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ref := "refs/heads/" + name
	if _, _, err := runGit(ctx, root, 1024, "show-ref", "--verify", "--quiet", "--", ref); err != nil {
		if errors.Is(err, ErrGitTimeout) || errors.Is(err, ErrNotRepository) || ctx.Err() != nil {
			return err
		}
		return ErrInvalidGitBranch
	}
	_, _, err := runGit(ctx, root, 4096, "-c", "core.hooksPath=/dev/null", "switch", "--no-guess", "--no-overwrite-ignore", "--no-recurse-submodules", "--", name)
	if err != nil && !errors.Is(err, ErrGitTimeout) && ctx.Err() == nil {
		return fmt.Errorf("%w: %v", ErrGitSwitchRejected, err)
	}
	return err
}
