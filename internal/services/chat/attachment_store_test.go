package chat

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"slimebot/internal/domain"
)

func stageTestUpload(t *testing.T, service *ChatUploadService, sessionID, name string, data []byte) UploadedAttachment {
	t.Helper()
	items, err := service.RegisterLocalFiles(sessionID, []LocalAttachmentFile{{Name: name, Data: data}})
	if err != nil {
		t.Fatalf("stage upload failed: %v", err)
	}
	if len(items) != 1 || items[0].ContentHash == "" {
		t.Fatalf("expected one staged upload with a content hash, got %#v", items)
	}
	return items[0]
}

func TestCommitRetainsBytesAndReadVerifiesHash(t *testing.T) {
	service := NewChatUploadService(t.TempDir())
	first := stageTestUpload(t, service, "session-a", "shot.png", []byte("first bytes"))
	second := stageTestUpload(t, service, "session-a", "shot.png", []byte("second bytes"))

	if err := service.Commit([]UploadedAttachment{first, second}); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	if _, err := os.Stat(first.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged file should be moved, stat err = %v", err)
	}
	// Same name, different content: the hash keeps them apart.
	if first.ContentHash == second.ContentHash {
		t.Fatalf("expected different hashes for different content")
	}
	if got, err := service.ReadPersisted("session-a", first.ContentHash, first.Name); err != nil || string(got) != "first bytes" {
		t.Fatalf("read first = %q, %v", got, err)
	}
	if got, err := service.ReadPersisted("session-a", second.ContentHash, second.Name); err != nil || string(got) != "second bytes" {
		t.Fatalf("read second = %q, %v", got, err)
	}

	path, err := service.persistedPath("session-a", first.ContentHash, first.Name)
	if err != nil {
		t.Fatalf("persisted path failed: %v", err)
	}
	if err := os.WriteFile(path, []byte("tampered"), 0o600); err != nil {
		t.Fatalf("tamper failed: %v", err)
	}
	if _, err := service.ReadPersisted("session-a", first.ContentHash, first.Name); !errors.Is(err, ErrAttachmentUnavailable) {
		t.Fatalf("expected ErrAttachmentUnavailable for changed bytes, got %v", err)
	}
	if _, err := service.ReadPersisted("session-a", second.ContentHash, "../shot.png"); err != nil {
		t.Fatalf("path traversal must resolve to the base name, got %v", err)
	}
	if _, err := service.ReadPersisted("session-a", "not-a-hash", first.Name); !errors.Is(err, ErrAttachmentUnavailable) {
		t.Fatalf("expected ErrAttachmentUnavailable for an invalid hash, got %v", err)
	}
}

func TestSweepSessionKeepsReferencedFilesOnly(t *testing.T) {
	service := NewChatUploadService(t.TempDir())
	kept := stageTestUpload(t, service, "session-b", "kept.png", []byte("kept"))
	dropped := stageTestUpload(t, service, "session-b", "dropped.png", []byte("dropped"))
	if err := service.Commit([]UploadedAttachment{kept, dropped}); err != nil {
		t.Fatalf("commit failed: %v", err)
	}

	if err := service.SweepSession("session-b", []domain.MessageAttachment{{Name: kept.Name, ContentHash: kept.ContentHash}}); err != nil {
		t.Fatalf("sweep failed: %v", err)
	}
	if _, err := service.ReadPersisted("session-b", kept.ContentHash, kept.Name); err != nil {
		t.Fatalf("kept attachment should stay readable: %v", err)
	}
	if _, err := service.ReadPersisted("session-b", dropped.ContentHash, dropped.Name); !errors.Is(err, ErrAttachmentUnavailable) {
		t.Fatalf("unreferenced attachment should be gone, got %v", err)
	}

	if err := service.PurgeSession("session-b"); err != nil {
		t.Fatalf("purge failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(service.root, persistedRootDirName, "session-b")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("session directory should be removed, stat err = %v", err)
	}
}

func TestSweepOrphanSessionsOnlyRemovesMissingSessionUUIDs(t *testing.T) {
	service := NewChatUploadService(t.TempDir())
	existing := "11111111-2222-3333-4444-555555555555"
	missing := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	platform := "telegram:12345"
	for _, sessionID := range []string{existing, missing} {
		item := stageTestUpload(t, service, sessionID, "shot.png", []byte(sessionID))
		if err := service.Commit([]UploadedAttachment{item}); err != nil {
			t.Fatalf("commit for %q failed: %v", sessionID, err)
		}
	}
	// Platform session ids cannot be staged on Windows, so their retained directory is created directly.
	platformDir := filepath.Join(service.root, persistedRootDirName, sanitizePathSegment(platform))
	if err := os.MkdirAll(platformDir, 0o755); err != nil {
		t.Fatalf("create platform dir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(platformDir, "shot.png"), []byte("platform"), 0o600); err != nil {
		t.Fatalf("write platform file failed: %v", err)
	}

	if err := service.SweepOrphanSessions(func(sessionID string) bool { return sessionID == existing }); err != nil {
		t.Fatalf("sweep orphans failed: %v", err)
	}
	stored, err := service.StoredSessions()
	if err != nil {
		t.Fatalf("stored sessions failed: %v", err)
	}
	want := map[string]bool{existing: true, sanitizePathSegment(platform): true}
	if len(stored) != len(want) {
		t.Fatalf("stored sessions = %v, want %v", stored, want)
	}
	for _, id := range stored {
		if !want[id] {
			t.Fatalf("unexpected retained session %q in %v", id, stored)
		}
	}
}

func TestIsSessionUUID(t *testing.T) {
	for value, expected := range map[string]bool{
		"11111111-2222-3333-4444-555555555555": true,
		"AAAAAAAA-2222-3333-4444-555555555555": false,
		"telegram_12345":                       false,
		"11111111222233334444555555555555":     false,
		"":                                     false,
	} {
		if got := isSessionUUID(value); got != expected {
			t.Fatalf("isSessionUUID(%q) = %v, want %v", value, got, expected)
		}
	}
}
