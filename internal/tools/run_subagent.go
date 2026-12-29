package tools

import (
	"context"
	"fmt"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

type runSubagentTool struct{}

func init() {
	Register(&runSubagentTool{})
}

func (r *runSubagentTool) Name() string { return constants.RunSubagentTool }

func (r *runSubagentTool) Description() string {
	return "Delegate bounded, concise, independent research, code inspection, validation, or summarization with a clear stopping point. The subagent has isolated context (no chat history). Integrate its result yourself."
}

func (r *runSubagentTool) Commands() []Command {
	return []Command{
		{
			Name:        "run",
			Description: "Run one bounded, independent nested-agent task.",
			Params: []CommandParam{
				{Name: "title", Required: true, Description: "Short one-line title, about 80 characters max."},
				{Name: "task", Required: true, Description: "Self-contained task with deliverable and boundaries."},
				{Name: "context", Description: "Provide only essential compressed background."},
			},
		},
	}
}

func (r *runSubagentTool) Execute(ctx context.Context, command string, params map[string]any) (*ExecuteResult, error) {
	switch command {
	case "run":
		return r.run(ctx, params)
	default:
		return nil, fmt.Errorf("run_subagent tool does not support command: %s", command)
	}
}

func (r *runSubagentTool) run(ctx context.Context, params map[string]any) (*ExecuteResult, error) {
	runner, ok := subagentRunnerFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("subagent runner is unavailable")
	}
	task := paramStringTrim(params, "task")
	if task == "" {
		return nil, fmt.Errorf("task is required")
	}
	request := SubagentRunRequest{
		Title:   paramStringTrim(params, "title"),
		Task:    task,
		Context: paramStringTrim(params, "context"),
		Params:  params,
	}
	return runner.RunSubagent(ctx, request)
}

// BuildRunSubagentToolDef builds the stable run_subagent definition.
func BuildRunSubagentToolDef() domain.ToolDef {
	return domain.ToolDef{
		Name:        constants.RunSubagentTool,
		Description: (&runSubagentTool{}).Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task": map[string]any{
					"type":        "string",
					"description": "Self-contained task with deliverable and boundaries.",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "Short one-line title, about 80 characters max.",
				},
				"context": map[string]any{
					"type":        "string",
					"description": "Provide only essential compressed background.",
				},
			},
			"required": []string{"title", "task"},
		},
	}
}
