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
			Name: "ask",
			Description: "Ask multiple-choice questions to clarify intent, gather preferences, confirm decisions, or resolve conflicts. " +
				"Up to 5 presets per question; the UI adds custom input. " +
				"Ask early rather than guessing when:\n" +
				"- The request has multiple interpretations\n" +
				"- Missing details have several plausible answers\n" +
				"- Technical approaches, frameworks, or strategies need a decision\n" +
				"- Preferences or configuration affect the outcome.",
			Params: []CommandParam{
				{
					Name:        "questions",
					Required:    true,
					Description: "JSON array of questions. Each item: {\"id\":\"unique_id\",\"question\":\"the question text\",\"options\":[\"option1\",\"option2\"],\"option_descriptions\":[\"desc for option1\",\"desc for option2\"]}. Max 5 questions, max 5 options each. option_descriptions is optional; if provided, its length must match options.",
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
