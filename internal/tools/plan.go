package tools

import (
	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

// BuildPlanToolDefs returns the stable plan-mode control tools in call order.
func BuildPlanToolDefs() []domain.ToolDef {
	return []domain.ToolDef{
		BuildPlanStartToolDef(),
		BuildPlanCompleteToolDef(),
	}
}

// BuildPlanStartToolDef builds the plan_start control tool definition.
func BuildPlanStartToolDef() domain.ToolDef {
	return domain.ToolDef{
		Name:        constants.PlanStartTool,
		Description: "You must call this before writing the plan. Earlier text is narration; subsequent text is the plan body.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

// BuildPlanCompleteToolDef builds the plan_complete__submit control tool definition.
func BuildPlanCompleteToolDef() domain.ToolDef {
	return domain.ToolDef{
		Name:        constants.PlanCompleteTool,
		Description: "You must call this only after writing the full plan in your response. It opens the review menu.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{
					"type":        "string",
					"description": "Short title for the plan. Omit to auto-detect from the first heading.",
				},
			},
		},
	}
}
