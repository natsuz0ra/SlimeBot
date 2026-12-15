package tools

import "testing"

func TestOptionalToolReason(t *testing.T) {
	for _, name := range []string{"file_write", "file_edit", "http_request", "browser", "computer", "schedule", "process"} {
		tool, ok := Get(name)
		if !ok {
			t.Fatal(name)
		}
		for _, cmd := range tool.Commands() {
			if name == "schedule" && (cmd.Name == "list" || cmd.Name == "runs" || cmd.Name == "targets") || name == "process" && cmd.Name != "stop" {
				continue
			}
			count := 0
			for _, p := range cmd.Params {
				if p.Name == "reason" && !p.Required {
					count++
				}
			}
			if count != 1 {
				t.Errorf("%s.%s has %d optional reasons", name, cmd.Name, count)
			}
		}
	}
	params := map[string]any{"reason": "Check page", "url": "https://example.org"}
	if args := withoutToolReason(params); len(args) != 1 || args["url"] != params["url"] || params["reason"] == nil {
		t.Fatalf("driver arguments = %v, approval arguments = %v", args, params)
	}
}
