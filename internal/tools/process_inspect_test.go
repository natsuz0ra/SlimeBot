package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"slimebot/internal/sandbox"
)

func TestBatchInspectRespectsSandboxAndWakeOwnership(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample")
	blocked := filepath.Join(dir, "blocked")
	for _, p := range []string{path, blocked} {
		if err := os.WriteFile(p, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := sandbox.NewPolicy(sandbox.Config{Mode: sandbox.ModeWorkspaceWrite, CWD: dir, DenyPaths: []string{blocked}})
	if err != nil {
		t.Fatal(err)
	}
	manager := NewProcessManager()
	ctx := WithProcessManager(sandbox.WithPolicy(t.Context(), policy), manager)
	id := manager.StartWithSpec("hidden command", ProcessSpec{AutoWake: true}, func(ctx context.Context) processRunResult { <-ctx.Done(); return processRunResult{} })
	defer manager.Stop(id)
	if manager.AutoWakeDone(id) != nil {
		t.Fatal("unattached process marked wakeable")
	}
	completed := make(chan struct{})
	manager.Detach(id, func(ProcessCompletion) { close(completed) })
	done := manager.AutoWakeDone(id)
	if done == nil {
		t.Fatal("missing completion signal")
	}
	p := &processTool{}
	out, err := p.Execute(ctx, "inspect", map[string]any{"paths": []string{path, blocked, dir}, "process_ids": []any{id, "unknown"}})
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if json.Unmarshal([]byte(out.Output), &rows) != nil || len(rows) != 5 || rows[0]["wake_on_completion"] != true || rows[1]["error"] == nil || rows[2]["size_bytes"] != float64(3) || rows[3]["error"] == nil || rows[3]["size_bytes"] != nil || rows[4]["directory"] != true {
		t.Fatal(out.Output)
	}
	status, err := p.status(ctx, map[string]any{"process_id": id})
	if err != nil || !strings.Contains(status.Output, "automatically") || strings.Contains(status.Output, "hidden command") {
		t.Fatal(status, err)
	}
	manager.Stop(id)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("not awakened")
	}
	select {
	case <-completed:
	default:
		t.Fatal("observer did not receive completion")
	}
	if manager.AutoWakeDone(id) != nil {
		t.Fatal("finished process still waits")
	}
}

func TestBatchInspectRejectsBadRequests(t *testing.T) {
	for _, v := range []any{nil, "x", []any{1}, make([]string, 33)} {
		if _, err := inspectTargets(t.Context(), map[string]any{"paths": v}); err == nil {
			t.Errorf("accepted %v", v)
		}
	}
}
