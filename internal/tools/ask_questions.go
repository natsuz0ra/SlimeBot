package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"slimebot/internal/constants"
)

type askQuestionsTool struct{}

type questionItem struct {
	ID                 string   `json:"id"`
	Question           string   `json:"question"`
	Options            []string `json:"options"`
	OptionDescriptions []string `json:"option_descriptions,omitempty"`
}

func init() {
	Register(&askQuestionsTool{})
}

func (a *askQuestionsTool) Name() string { return constants.AskQuestionsTool }

func (a *askQuestionsTool) Description() string {
	return "Ask structured questions before proceeding when user intent is ambiguous. " +
		"Up to 5 presets per question; the UI always adds custom input. " +
		"Option descriptions are optional. " +
		"Returns each question and selected answer as plain text."
}

func (a *askQuestionsTool) Commands() []Command {
	return []Command{
		{
			Name:        "ask",
			Description: "Ask early instead of guessing about ambiguous requests, missing details, conflicts, technical choices, preferences, or configuration. Confirm decisions with multiple-choice questions. The UI adds free text.",
			Params: []CommandParam{
				{
					Name:        "questions",
					Required:    true,
					Description: "JSON array of up to 5 questions. Each needs a unique id, question text and up to 5 options. Optional option_descriptions must match options in length.",
					Example:     `[{"id":"q1","question":"Which framework do you prefer?","options":["React","Vue","Angular"],"option_descriptions":["A declarative component-based UI library","A progressive framework for building UIs","A full-featured enterprise framework"]}]`,
				},
			},
		},
	}
}

func (a *askQuestionsTool) Execute(ctx context.Context, command string, params map[string]any) (*ExecuteResult, error) {
	switch command {
	case "ask":
		return a.ask(params)
	default:
		return nil, fmt.Errorf("ask_questions tool does not support command: %s", command)
	}
}

func (a *askQuestionsTool) ask(params map[string]any) (*ExecuteResult, error) {
	raw := paramStringTrim(params, "questions")
	if raw == "" {
		return nil, fmt.Errorf("questions parameter is required.")
	}

	var questions []questionItem
	if err := json.Unmarshal([]byte(raw), &questions); err != nil {
		return nil, fmt.Errorf("failed to parse questions JSON: %w", err)
	}

	if len(questions) == 0 {
		return nil, fmt.Errorf("at least one question is required.")
	}
	if len(questions) > constants.AskQuestionsMaxQuestions {
		return nil, fmt.Errorf("too many questions: got %d, max %d.", len(questions), constants.AskQuestionsMaxQuestions)
	}

	for i, q := range questions {
		if strings.TrimSpace(q.ID) == "" {
			return nil, fmt.Errorf("question %d: id is required.", i+1)
		}
		if strings.TrimSpace(q.Question) == "" {
			return nil, fmt.Errorf("question %d (%s): question text is required.", i+1, q.ID)
		}
		if len(q.Options) > constants.AskQuestionsMaxOptionsPerQ {
			return nil, fmt.Errorf("question %d (%s): too many options: got %d, max %d.", i+1, q.ID, len(q.Options), constants.AskQuestionsMaxOptionsPerQ)
		}
		if len(q.OptionDescriptions) > 0 && len(q.OptionDescriptions) != len(q.Options) {
			return nil, fmt.Errorf("question %d (%s): option_descriptions length (%d) must match options length (%d) or be omitted.", i+1, q.ID, len(q.OptionDescriptions), len(q.Options))
		}
	}

	return &ExecuteResult{
		Output: "Questions validated successfully. Waiting for user answers.",
	}, nil
}
