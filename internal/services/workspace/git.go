package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	sbruntime "slimebot/internal/runtime"
)

const maxGitChanges = 500
const gitTimeout = 3 * time.Second

var ErrGitTimeout = errors.New("workspace Git operation timed out")
var ErrNotRepository = errors.New("workspace is not a Git repository")

type GitLineStats struct {
	Added   int  `json:"added"`
	Deleted int  `json:"deleted"`
	Binary  bool `json:"binary,omitempty"`
}

type GitChange struct {
	Path          string        `json:"path"`
	OldPath       string        `json:"oldPath,omitempty"`
	Staged        string        `json:"staged,omitempty"`
	Unstaged      string        `json:"unstaged,omitempty"`
	Untracked     bool          `json:"untracked,omitempty"`
	StagedStats   *GitLineStats `json:"stagedStats,omitempty"`
	UnstagedStats *GitLineStats `json:"unstagedStats,omitempty"`
}

type GitStatus struct {
	IsRepo    bool        `json:"isRepo"`
	Branch    string      `json:"branch,omitempty"`
	Upstream  string      `json:"upstream,omitempty"`
	Ahead     int         `json:"ahead"`
	Behind    int         `json:"behind"`
	Changes   []GitChange `json:"changes"`
	Truncated bool        `json:"truncated"`
}

type GitDiff struct {
	Path      string `json:"path"`
	Diff      string `json:"diff,omitempty"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
}

type limitedBuffer struct {
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	remaining := max(0, w.limit-w.buffer.Len())
	if len(p) > remaining {
		w.truncated = true
	}
	_, _ = w.buffer.Write(p[:min(remaining, len(p))])
	return len(p), nil
}

func gitPermissionDenied(stderr string) bool {
	// LC_ALL=C below. Git may report unreadable directories as warnings
	// while returning success and an incomplete list of changes.
	return strings.Contains(stderr, ": Operation not permitted") || strings.Contains(stderr, ": Permission denied")
}

func runGit(ctx context.Context, dir string, limit int, args ...string) (string, bool, error) {
	statusQuery := len(args) > 0 && (args[0] == "status" || args[0] == "diff" || args[0] == "rev-parse")
	args = append([]string{"--no-pager", "--no-optional-locks", "--literal-pathspecs", "-c", "core.fsmonitor=false", "-c", "core.quotePath=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	sbruntime.HideConsoleWindow(cmd)
	cmd.Dir = dir
	cmd.WaitDelay = 100 * time.Millisecond
	for _, item := range cmd.Environ() {
		key := strings.ToUpper(strings.SplitN(item, "=", 2)[0])
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_EXTERNAL_DIFF", "GIT_PREFIX", "GIT_OPTIONAL_LOCKS", "LC_ALL":
			continue
		}
		cmd.Env = append(cmd.Env, item)
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
	stdout, stderr := &limitedBuffer{limit: limit}, &limitedBuffer{limit: 4096}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", false, ErrGitTimeout
	}
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if statusQuery && gitPermissionDenied(stderr.buffer.String()) {
		return "", false, fs.ErrPermission
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || strings.Contains(stderr.buffer.String(), "not a git repository") {
			return "", false, ErrNotRepository
		}
		return "", false, fmt.Errorf("workspace Git command failed: %w: %s", err, strings.TrimSpace(stderr.buffer.String()))
	}
	return stdout.buffer.String(), stdout.truncated, nil
}

func Status(ctx context.Context, directory string) (GitStatus, error) {
	root, err := canonicalRoot(directory)
	if err != nil {
		return GitStatus{}, err
	}
	result := GitStatus{Changes: []GitChange{}}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	prefix, _, err := runGit(ctx, root, 8192, "rev-parse", "--show-prefix")
	if errors.Is(err, ErrNotRepository) {
		return result, nil
	}
	if err != nil {
		return GitStatus{}, err
	}
	raw, truncated, err := runGit(ctx, root, 4<<20, "status", "--porcelain=v2", "--branch", "-z", "-uall", "--", ".")
	if err != nil {
		return GitStatus{}, err
	}
	if truncated {
		if end := strings.LastIndexByte(raw, 0); end >= 0 {
			raw = raw[:end+1]
		}
	}
	result = parseStatus(raw, strings.TrimSuffix(prefix, "\n"))
	result.Truncated = result.Truncated || truncated
	if len(result.Changes) > 0 {
		if err := populateLineStats(ctx, root, result.Changes); err != nil {
			return GitStatus{}, err
		}
	}
	return result, nil
}

func populateLineStats(ctx context.Context, root string, changes []GitChange) error {
	for _, staged := range []bool{true, false} {
		args := []string{"diff", "--numstat", "-z", "--relative", "--no-ext-diff", "--no-textconv", "--find-renames"}
		if staged {
			args = append(args, "--cached")
		}
		raw, _, err := runGit(ctx, root, 4<<20, append(args, "--", ".")...)
		if errors.Is(err, fs.ErrPermission) {
			return err
		}
		if err != nil {
			continue
		}
		stats := parseLineStats(raw)
		for i := range changes {
			change := &changes[i]
			if staged && change.Staged != "" {
				change.StagedStats = stats[change.Path]
			} else if !staged && change.Unstaged != "" {
				change.UnstagedStats = stats[change.Path]
			}
		}
	}
	for i := range changes {
		if ctx.Err() != nil {
			return nil
		}
		change := &changes[i]
		if !change.Untracked {
			continue
		}
		file, err := ReadFile(root, change.Path)
		if errors.Is(err, fs.ErrPermission) {
			return err
		}
		if err != nil || file.Truncated {
			continue
		}
		lines := strings.Count(file.Content, "\n")
		if file.Content != "" && !strings.HasSuffix(file.Content, "\n") {
			lines++
		}
		change.UnstagedStats = &GitLineStats{Added: lines, Binary: file.Binary}
	}
	return nil
}

// In NUL-delimited numstat, a rename carries an empty path followed by
// separate old and new paths. A record without a terminator is incomplete.
func parseLineStats(raw string) map[string]*GitLineStats {
	records := strings.Split(raw, "\x00")
	stats := make(map[string]*GitLineStats)
	for i := 0; i < len(records)-1; i++ {
		fields := strings.SplitN(records[i], "\t", 3)
		if len(fields) != 3 {
			continue
		}
		path := fields[2]
		if path == "" {
			if i+2 >= len(records)-1 {
				break
			}
			path = records[i+2]
			i += 2
		}
		if fields[0] == "-" && fields[1] == "-" {
			stats[path] = &GitLineStats{Binary: true}
			continue
		}
		added, addedErr := strconv.Atoi(fields[0])
		deleted, deletedErr := strconv.Atoi(fields[1])
		if addedErr == nil && deletedErr == nil {
			stats[path] = &GitLineStats{Added: added, Deleted: deleted}
		}
	}
	return stats
}

func parseStatus(raw, prefix string) GitStatus {
	result := GitStatus{IsRepo: true, Changes: make([]GitChange, 0)}
	records := strings.Split(raw, "\x00")
	for i := 0; i < len(records); i++ {
		record := records[i]
		if record == "" {
			continue
		}
		if strings.HasPrefix(record, "# ") {
			header, value, _ := strings.Cut(record[2:], " ")
			switch header {
			case "branch.head":
				result.Branch = value
			case "branch.upstream":
				result.Upstream = value
			case "branch.ab":
				ahead, behind, _ := strings.Cut(value, " ")
				result.Ahead, _ = strconv.Atoi(strings.TrimPrefix(ahead, "+"))
				result.Behind, _ = strconv.Atoi(strings.TrimPrefix(behind, "-"))
			}
			continue
		}
		change := GitChange{}
		switch record[0] {
		case '?':
			change.Untracked = true
			change.Path = strings.TrimPrefix(record, "? ")
		case '1', '2', 'u':
			count := 9
			if record[0] == '2' {
				count = 10
			}
			if record[0] == 'u' {
				count = 11
			}
			fields := strings.SplitN(record, " ", count)
			if len(fields) != count || len(fields[1]) != 2 {
				continue
			}
			change.Path = fields[count-1]
			change.Staged = strings.Trim(fields[1][:1], ".")
			change.Unstaged = strings.Trim(fields[1][1:], ".")
			if record[0] == '2' && i+1 < len(records) {
				i++
				if strings.HasPrefix(records[i], prefix) {
					change.OldPath = strings.TrimPrefix(records[i], prefix)
				}
			}
		default:
			continue
		}
		if !strings.HasPrefix(change.Path, prefix) {
			continue
		}
		change.Path = strings.TrimPrefix(change.Path, prefix)
		if change.Path == "" || !validRelativePath(change.Path) {
			continue
		}
		if len(result.Changes) == maxGitChanges {
			result.Truncated = true
			break
		}
		result.Changes = append(result.Changes, change)
	}
	if result.Branch == "(detached)" {
		result.Branch = "HEAD"
	}
	return result
}

func Diff(ctx context.Context, directory, path string, staged bool, previousPath ...string) (GitDiff, error) {
	root, err := canonicalRoot(directory)
	if err != nil {
		return GitDiff{}, err
	}
	if path == "" || path == "." {
		return GitDiff{}, ErrInvalidPath
	}
	if _, err := resolveSafePath(root, path, true); err != nil {
		return GitDiff{}, err
	}
	path = filepath.ToSlash(filepath.Clean(path))
	result := GitDiff{Path: path}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	args := []string{"diff", "--relative", "--no-ext-diff", "--no-textconv", "--no-color"}
	paths := []string{path}
	if len(previousPath) > 0 && previousPath[0] != "" {
		original := previousPath[0]
		if _, err := resolveSafePath(root, original, true); err != nil {
			return GitDiff{}, err
		}
		paths = append(paths, filepath.ToSlash(filepath.Clean(original)))
		args = append(args, "--find-renames")
	} else {
		args = append(args, "--no-renames")
	}
	if staged {
		args = append(args, "--cached")
	}
	args = append(append(args, "--"), paths...)
	raw, truncated, err := runGit(ctx, root, MaxPreviewBytes, args...)
	if errors.Is(err, ErrNotRepository) {
		return result, nil
	}
	if err != nil {
		return GitDiff{}, err
	}
	if !staged && raw == "" {
		untracked, _, err := runGit(ctx, root, 8192, "ls-files", "--others", "--exclude-standard", "-z", "--", path)
		if err != nil {
			return GitDiff{}, err
		}
		if untracked == path+"\x00" {
			return untrackedDiff(root, path)
		}
	}
	result.Binary = strings.ContainsRune(raw, 0) || strings.Contains(raw, "\nBinary files ") || strings.Contains(raw, "\nGIT binary patch\n")
	result.Truncated = truncated
	if !result.Binary {
		result.Diff = raw
	}
	return result, nil
}

func untrackedDiff(root, path string) (GitDiff, error) {
	file, err := ReadFile(root, path)
	if err != nil {
		return GitDiff{}, err
	}
	result := GitDiff{Path: path, Binary: file.Binary, Truncated: file.Truncated}
	if result.Binary || result.Truncated {
		return result, nil
	}
	name := "b/" + path
	old := "a/" + path
	if strings.ContainsAny(path, "\t\r\n\"") {
		name, old = strconv.Quote(name), strconv.Quote(old)
	}
	prefix := "diff --git " + old + " " + name + "\nnew file mode 100644\n"
	if file.Content == "" {
		result.Diff = prefix
		return result, nil
	}
	lines := strings.SplitAfter(file.Content, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var diff strings.Builder
	diff.WriteString(prefix)
	fmt.Fprintf(&diff, "--- /dev/null\n+++ %s\n@@ -0,0 +1,%d @@\n", name, len(lines))
	for _, line := range lines {
		diff.WriteByte('+')
		diff.WriteString(line)
		if !strings.HasSuffix(line, "\n") {
			diff.WriteString("\n\\ No newline at end of file\n")
		}
	}
	raw := diff.String()
	result.Truncated = len(raw) > MaxPreviewBytes
	result.Diff = raw[:min(len(raw), MaxPreviewBytes)]
	return result, nil
}
