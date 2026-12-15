package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"slimebot/internal/domain"
)

// persistedRootDirName holds retained attachment bytes, one directory per session.
// Files live at <root>/sessions/<session>/<sha256>/<name> so the same name with different
// content never collides and a changed file is detected by re-hashing on read.
const persistedRootDirName = "sessions"

// ErrAttachmentUnavailable means the retained bytes are missing or no longer match their hash.
var ErrAttachmentUnavailable = errors.New("attachment bytes are unavailable")

func isHexHash(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// sanitizePathSegment keeps ids safe to use as a single directory name.
func sanitizePathSegment(value string) string {
	var builder strings.Builder
	for _, r := range strings.TrimSpace(value) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			builder.WriteRune(r)
		default:
			builder.WriteRune('_')
		}
	}
	cleaned := strings.Trim(builder.String(), ".")
	if cleaned == "" {
		return ""
	}
	return cleaned
}

func (s *ChatUploadService) persistedSessionDir(sessionID string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("chat upload service is not initialized")
	}
	dir := sanitizePathSegment(sessionID)
	if dir == "" {
		return "", fmt.Errorf("session id is required")
	}
	return filepath.Join(s.root, persistedRootDirName, dir), nil
}

func (s *ChatUploadService) persistedPath(sessionID, hash, name string) (string, error) {
	sessionDir, err := s.persistedSessionDir(sessionID)
	if err != nil {
		return "", err
	}
	if !isHexHash(strings.ToLower(strings.TrimSpace(hash))) {
		return "", fmt.Errorf("invalid attachment hash")
	}
	return filepath.Join(sessionDir, strings.ToLower(strings.TrimSpace(hash)), normalizeAttachmentName(name)), nil
}

// Commit moves staged files into the retained store once their message has been persisted.
// Staging cleanup stays safe afterwards because the staging path no longer exists.
func (s *ChatUploadService) Commit(items []UploadedAttachment) error {
	if s == nil || len(items) == 0 {
		return nil
	}
	var firstErr error
	for _, item := range items {
		if strings.TrimSpace(item.Path) == "" || strings.TrimSpace(item.ContentHash) == "" {
			continue
		}
		target, err := s.persistedPath(item.SessionID, item.ContentHash, item.Name)
		if err != nil {
			firstErr = firstErrOr(firstErr, err)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			firstErr = firstErrOr(firstErr, fmt.Errorf("failed to create attachment store: %w", err))
			continue
		}
		if _, statErr := os.Stat(target); statErr == nil {
			// Identical content is already retained; drop the staged copy.
			_ = os.Remove(item.Path)
			continue
		}
		if err := os.Rename(item.Path, target); err != nil {
			data, readErr := os.ReadFile(item.Path)
			if readErr != nil {
				firstErr = firstErrOr(firstErr, fmt.Errorf("failed to read staged attachment %q: %w", item.Name, readErr))
				continue
			}
			if writeErr := os.WriteFile(target, data, 0o600); writeErr != nil {
				firstErr = firstErrOr(firstErr, fmt.Errorf("failed to retain attachment %q: %w", item.Name, writeErr))
				continue
			}
			_ = os.Remove(item.Path)
		}
	}
	return firstErr
}

func firstErrOr(current, next error) error {
	if current != nil {
		return current
	}
	return next
}

// PersistedPath returns the retained filesystem path for an attachment without checking disk state.
func (s *ChatUploadService) PersistedPath(sessionID, hash, name string) string {
	path, err := s.persistedPath(sessionID, hash, name)
	if err != nil {
		return ""
	}
	return path
}

// ReadPersisted returns the retained bytes after verifying they still match their hash.
func (s *ChatUploadService) ReadPersisted(sessionID, hash, name string) ([]byte, error) {
	path, err := s.persistedPath(sessionID, hash, name)
	if err != nil {
		return nil, ErrAttachmentUnavailable
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, ErrAttachmentUnavailable
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != strings.ToLower(strings.TrimSpace(hash)) {
		return nil, ErrAttachmentUnavailable
	}
	return data, nil
}

// CopyRetainedAttachments copies only the bytes referenced by the fork's history.
func (s *ChatUploadService) CopyRetainedAttachments(ctx context.Context, sourceID, forkID string, attachments []domain.MessageAttachment) error {
	copied := make(map[string]bool, len(attachments))
	for _, attachment := range attachments {
		if err := ctx.Err(); err != nil {
			return err
		}
		target, err := s.persistedPath(forkID, attachment.ContentHash, attachment.Name)
		if err != nil || copied[target] {
			continue
		}
		data, err := s.ReadPersisted(sourceID, attachment.ContentHash, attachment.Name)
		if errors.Is(err, ErrAttachmentUnavailable) {
			// Older messages may already point to unavailable files.
			continue
		}
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o600); err != nil {
			return err
		}
		copied[target] = true
	}
	return nil
}

// RemovePersisted deletes one retained file and prunes its now-empty hash directory.
func (s *ChatUploadService) RemovePersisted(sessionID, hash, name string) error {
	path, err := s.persistedPath(sessionID, hash, name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(filepath.Dir(path))
	return nil
}

// PurgeSession removes every retained attachment of a deleted session.
func (s *ChatUploadService) PurgeSession(sessionID string) error {
	dir, err := s.persistedSessionDir(sessionID)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SweepSession deletes retained files that no message of the session references any more.
func (s *ChatUploadService) SweepSession(sessionID string, referenced []domain.MessageAttachment) error {
	dir, err := s.persistedSessionDir(sessionID)
	if err != nil {
		return err
	}
	keep := make(map[string]map[string]struct{}, len(referenced))
	for _, item := range referenced {
		hash := strings.ToLower(strings.TrimSpace(item.ContentHash))
		if !isHexHash(hash) {
			continue
		}
		if keep[hash] == nil {
			keep[hash] = map[string]struct{}{}
		}
		keep[hash][normalizeAttachmentName(item.Name)] = struct{}{}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		hashDir := filepath.Join(dir, entry.Name())
		names := keep[entry.Name()]
		if len(names) == 0 {
			_ = os.RemoveAll(hashDir)
			continue
		}
		files, readErr := os.ReadDir(hashDir)
		if readErr != nil {
			continue
		}
		for _, file := range files {
			if _, ok := names[file.Name()]; ok {
				continue
			}
			_ = os.Remove(filepath.Join(hashDir, file.Name()))
		}
	}
	return nil
}

// isSessionUUID reports whether a directory name is a plain session uuid, i.e. unchanged by sanitization.
// Only those are safe to match against the session table; other ids (platform sessions) are left alone.
func isSessionUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, r := range value {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
		case r == '-' && (index == 8 || index == 13 || index == 18 || index == 23):
		default:
			return false
		}
	}
	return true
}

// SweepOrphanSessions deletes retained attachments of chat sessions that no longer exist.
// exists is asked only about plain session uuids, so directories of other session kinds are never removed.
func (s *ChatUploadService) SweepOrphanSessions(exists func(sessionID string) bool) error {
	if s == nil || exists == nil {
		return nil
	}
	ids, err := s.StoredSessions()
	if err != nil {
		return err
	}
	var firstErr error
	for _, id := range ids {
		if !isSessionUUID(id) || exists(id) {
			continue
		}
		if err := s.PurgeSession(id); err != nil {
			firstErr = firstErrOr(firstErr, err)
		}
	}
	return firstErr
}

// StoredSessions lists session ids that currently have retained attachments on disk.
func (s *ChatUploadService) StoredSessions() ([]string, error) {
	if s == nil {
		return nil, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.root, persistedRootDirName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			ids = append(ids, entry.Name())
		}
	}
	return ids, nil
}
