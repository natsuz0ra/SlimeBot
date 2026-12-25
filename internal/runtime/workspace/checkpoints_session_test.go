package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionSummaryDiffAndSingleFileRollback(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	storeDir := t.TempDir()
	mgr := NewCheckpoints(storeDir)

	fileA := filepath.Join(root, "a.txt")
	fileB := filepath.Join(root, "b.txt")
	if err := os.WriteFile(fileA, []byte("a-v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("b-v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Turn 1 edits both a.txt and b.txt.
	cap1, err := mgr.BeginCapture(ctx, "sess-1", root, "req-1", "msg-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileA, []byte("a-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("b-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cap1.Finish(ctx, root, false); err != nil {
		t.Fatal(err)
	}

	// Turn 2 edits a.txt again and adds c.txt.
	cap2, err := mgr.BeginCapture(ctx, "sess-1", root, "req-2", "msg-2")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileA, []byte("a-v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "c.txt"), []byte("c-new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cap2.Finish(ctx, root, false); err != nil {
		t.Fatal(err)
	}

	summary, err := mgr.SessionSummary("sess-1", root)
	if err != nil {
		t.Fatal(err)
	}
	if summary.CheckpointCount != 2 || len(summary.Files) != 3 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Files[0].Path != "a.txt" || summary.Files[0].EditCount != 2 || summary.Files[0].Kind != "modified" {
		t.Fatalf("expected a.txt to aggregate 2 edits, got %+v", summary.Files[0])
	}
	if summary.Files[2].Path != "c.txt" || summary.Files[2].Kind != "added" {
		t.Fatalf("expected c.txt added, got %+v", summary.Files[2])
	}

	diffA, err := mgr.SessionFileDiff("sess-1", root, "a.txt")
	if err != nil || !strings.Contains(diffA.Diff, "-a-v0") || !strings.Contains(diffA.Diff, "+a-v2") {
		t.Fatalf("expected net session diff v0->v2, got %+v err=%v", diffA, err)
	}

	// Revert only a.txt back to pre-session baseline; b.txt and c.txt must remain intact.
	if err := mgr.RollbackSessionFile(ctx, "sess-1", root, "a.txt", nil); err != nil {
		t.Fatal(err)
	}
	gotA, _ := os.ReadFile(fileA)
	gotB, _ := os.ReadFile(fileB)
	if string(gotA) != "a-v0\n" {
		t.Fatalf("expected a.txt reverted to a-v0, got %q", string(gotA))
	}
	if string(gotB) != "b-v1\n" {
		t.Fatalf("expected b.txt untouched at b-v1, got %q", string(gotB))
	}

	// After reverting a.txt, session summary should only report b.txt and c.txt.
	afterSummary, err := mgr.SessionSummary("sess-1", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterSummary.Files) != 2 || afterSummary.Files[0].Path != "b.txt" || afterSummary.Files[1].Path != "c.txt" {
		t.Fatalf("expected a.txt removed from net session summary, got %+v", afterSummary.Files)
	}
}

func TestRollbackPathsRevertsSingleFileFromCheckpoint(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := NewCheckpoints(t.TempDir())

	fileA := filepath.Join(root, "a.txt")
	fileB := filepath.Join(root, "b.txt")
	_ = os.WriteFile(fileA, []byte("a0\n"), 0o644)
	_ = os.WriteFile(fileB, []byte("b0\n"), 0o644)

	cap1, err := mgr.BeginCapture(ctx, "sess-2", root, "req-1", "msg-1")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(fileA, []byte("a1\n"), 0o644)
	_ = os.WriteFile(fileB, []byte("b1\n"), 0o644)
	if err := cap1.Finish(ctx, root, false); err != nil {
		t.Fatal(err)
	}

	list, err := mgr.List("sess-2")
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 checkpoint, got %+v err=%v", list, err)
	}
	if err := mgr.RollbackPaths(ctx, "sess-2", root, list[0].ID, "undo", []string{"b.txt"}, nil); err != nil {
		t.Fatal(err)
	}
	gotA, _ := os.ReadFile(fileA)
	gotB, _ := os.ReadFile(fileB)
	if string(gotA) != "a1\n" || string(gotB) != "b0\n" {
		t.Fatalf("expected only b.txt undone: a=%q b=%q", string(gotA), string(gotB))
	}
}
