package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

func inspectTargets(ctx context.Context, params map[string]any) (*ExecuteResult, error) {
	var targets struct {
		IDs   []string `json:"process_ids"`
		Paths []string `json:"paths"`
	}
	raw, err := json.Marshal(params)
	if err != nil || json.Unmarshal(raw, &targets) != nil {
		return nil, fmt.Errorf("paths and process_ids must be arrays of strings")
	}
	n := len(targets.IDs) + len(targets.Paths)
	if n == 0 || n > 32 {
		return nil, fmt.Errorf("provide 1 to 32 targets")
	}
	results := make([]map[string]any, 0, n)
	manager := processManagerFromContext(ctx)
	for _, id := range targets.IDs {
		id = strings.TrimSpace(id)
		if len(id) > 128 || id == "" {
			return nil, fmt.Errorf("invalid process id")
		}
		row := map[string]any{"process_id": id}
		if item, done, ok := manager.snapshot(id); ok {
			row["status"] = item.Status
			row["wake_on_completion"] = done != nil
			if !item.EndedAt.IsZero() {
				row["exit_code"] = item.Result.ExitCode
				row["timed_out"] = item.Result.TimedOut
			}
		} else {
			row["error"] = "not found"
		}
		results = append(results, row)
	}
	for _, name := range targets.Paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(name) > 4096 {
			return nil, fmt.Errorf("path too long")
		}
		row := map[string]any{"path": name}
		path, err := resolveFilePath(name, ctx)
		if err != nil || checkSandboxRead(ctx, path) != nil || isBlockedDevicePath(path) {
			row["error"] = "invalid or inaccessible path"
		} else if info, err := os.Stat(path); err == nil {
			row["directory"] = info.IsDir()
			row["size_bytes"] = info.Size()
			row["modified"] = info.ModTime().UTC().Format(time.RFC3339Nano)
		} else if os.IsNotExist(err) {
			row["error"] = "not found"
		} else {
			row["error"] = "stat failed"
		}
		results = append(results, row)
	}
	data, err := json.Marshal(results)
	return &ExecuteResult{Output: string(data)}, err
}
