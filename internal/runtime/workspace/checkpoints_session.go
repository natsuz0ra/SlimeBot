package workspace

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

type SessionFileChange struct {
	Path               string `json:"path"`
	Kind               string `json:"kind"`
	EditCount          int    `json:"editCount"`
	LatestCheckpointID string `json:"latestCheckpointId"`
}

type SessionCheckpointSummary struct {
	Files           []SessionFileChange `json:"files"`
	CheckpointCount int                 `json:"checkpointCount"`
}

type composedSessionFile struct {
	change             changedFile
	editCount          int
	latestCheckpointID string
	identity           string
}

func (m *CheckpointManager) composeSessionChanges(sessionID, rootPath string) (map[string]composedSessionFile, int, error) {
	headers, err := m.headers(sessionID)
	if err != nil {
		return nil, 0, err
	}
	// headers are sorted newest-first; walk oldest-first to compose net session deltas.
	byPath := make(map[string]composedSessionFile)
	usable := 0
	for i := len(headers) - 1; i >= 0; i-- {
		h := headers[i]
		if h.Unavailable || (rootPath != "" && h.Root != rootPath) {
			continue
		}
		record, err := m.record(sessionID, h.ID)
		if err != nil {
			return nil, 0, err
		}
		usable++
		for _, f := range record.changes {
			existing, ok := byPath[f.Path]
			if !ok {
				byPath[f.Path] = composedSessionFile{
					change:             changedFile{Path: f.Path, Before: f.Before, After: f.After},
					editCount:          1,
					latestCheckpointID: h.ID,
					identity:           h.Identity,
				}
				continue
			}
			existing.change.After = f.After
			existing.editCount++
			existing.latestCheckpointID = h.ID
			existing.identity = h.Identity
			byPath[f.Path] = existing
		}
	}
	for path, item := range byPath {
		if fileEqual(item.change.Before, item.change.After) {
			delete(byPath, path)
		}
	}
	return byPath, usable, nil
}

// SessionSummary aggregates net file modifications across all usable checkpoints in a session.
func (m *CheckpointManager) SessionSummary(sessionID, rootPath string) (SessionCheckpointSummary, error) {
	byPath, usable, err := m.composeSessionChanges(sessionID, rootPath)
	if err != nil {
		return SessionCheckpointSummary{}, err
	}
	files := make([]SessionFileChange, 0, len(byPath))
	for _, item := range byPath {
		kind := "modified"
		switch {
		case item.change.Before == nil:
			kind = "added"
		case item.change.After == nil:
			kind = "deleted"
		}
		files = append(files, SessionFileChange{
			Path:               item.change.Path,
			Kind:               kind,
			EditCount:          item.editCount,
			LatestCheckpointID: item.latestCheckpointID,
		})
	}
	slices.SortFunc(files, func(a, b SessionFileChange) int { return strings.Compare(a.Path, b.Path) })
	return SessionCheckpointSummary{Files: files, CheckpointCount: usable}, nil
}

// SessionFileDiff computes the net unified diff for a single file across the session.
func (m *CheckpointManager) SessionFileDiff(sessionID, rootPath, path string) (CheckpointDiff, error) {
	byPath, _, err := m.composeSessionChanges(sessionID, rootPath)
	if err != nil {
		return CheckpointDiff{}, err
	}
	item, ok := byPath[strings.TrimSpace(path)]
	if !ok {
		return CheckpointDiff{}, ErrCheckpointMissing
	}
	return renderCheckpointDiff(item.change)
}

// RollbackSessionFile reverts a single file back to its pre-session baseline snapshot.
func (m *CheckpointManager) RollbackSessionFile(ctx context.Context, sessionID, rootPath, path string, checkWrite func(string) error) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return ErrCheckpointInvalid
	}
	if err := m.Recover(sessionID, rootPath); err != nil {
		return err
	}
	byPath, _, err := m.composeSessionChanges(sessionID, rootPath)
	if err != nil {
		return err
	}
	item, ok := byPath[path]
	if !ok {
		return ErrCheckpointMissing
	}
	// Revert moves current (After) back to pre-session baseline (Before).
	revert := []changedFile{{Path: item.change.Path, Before: item.change.After, After: item.change.Before}}
	if err := validateChanges(revert); err != nil {
		return fmt.Errorf("%w: %w", ErrCheckpointConflict, err)
	}
	return m.applyRollbackChanges(ctx, sessionID, rootPath, item.identity, item.latestCheckpointID, "undo", revert, checkWrite)
}
