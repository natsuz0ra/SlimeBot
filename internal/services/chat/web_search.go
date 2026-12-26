package chat

import (
	"context"
	"encoding/json"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	llm "slimebot/internal/services/llm"
	"slimebot/internal/services/settings"

	"github.com/google/uuid"
)

func (a *AgentService) configureWebSearch(ctx context.Context, model *llm.ModelRuntimeConfig, opts AgentLoopOptions) (*domain.WebSearchCredential, error) {
	if a.settingsStore == nil && model.WebSearchMode == "" {
		return nil, nil
	}
	if model.Purpose == "" {
		model.Purpose = "chat"
	}
	if len(opts.AllowedToolFunctions) > 0 {
		if _, allowed := opts.AllowedToolFunctions[llm.WebSearchFunction]; !allowed {
			model.WebSearchMode = llm.WebSearchOff
		}
	}
	if model.WebSearchMode == llm.WebSearchOff {
		return nil, nil
	}
	config, err := settings.LoadWebSearchSettings(ctx, a.settingsStore)
	if err != nil {
		return nil, err
	}
	if model.WebSearchMode == "" {
		model.WebSearchMode = config.Mode
	}
	if model.WebSearchMode == llm.WebSearchOff {
		return nil, nil
	}
	credential, _, err := settings.ResolveWebSearch(ctx, config, *model, a.settingsStore)
	if err != nil {
		return nil, err
	}
	return &credential, nil
}

type nativeWebSearchOutput struct {
	Native   bool                    `json:"native"`
	Provider string                  `json:"provider"`
	Query    string                  `json:"query"`
	Queries  []string                `json:"queries"`
	Results  []nativeWebSearchSource `json:"results"`
}

type nativeWebSearchSource struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Content string `json:"content"`
	Source  string `json:"source,omitempty"`
}

// Record completed search activity using the UI tool trace. It is never added
// to the model transcript as an assistant function call.
func recordNativeWebSearch(result *llm.StreamResult, streamed []llm.NativeWebSearchEvent, callbacks AgentCallbacks) error {
	events := result.WebSearches
	if len(events) == 0 {
		events = streamed
	}
	if len(events) == 0 && len(result.Citations) > 0 {
		events = []llm.NativeWebSearchEvent{{Provider: result.Citations[0].Source, Results: result.Citations}}
	}
	for _, event := range events {
		output := nativeWebSearchOutput{
			Native: true, Provider: event.Provider, Queries: append([]string{}, event.Queries...),
			Results: make([]nativeWebSearchSource, 0, len(event.Results)),
		}
		if len(event.Queries) > 0 {
			output.Query = event.Queries[0]
		}
		for _, citation := range event.Results {
			output.Results = append(output.Results, nativeWebSearchSource{
				Title: citation.Title, URL: citation.URL, Content: citation.Snippet, Source: citation.Source,
			})
		}
		encoded, err := json.Marshal(output)
		if err != nil {
			return err
		}
		id := uuid.NewString()
		params := map[string]any{"native": true}
		if output.Query != "" {
			params["query"] = output.Query
		}
		if callbacks.OnToolCallStart != nil {
			if err := callbacks.OnToolCallStart(ApprovalRequest{
				ToolCallID: id, ToolName: "web_search", Command: "search", Params: params,
			}); err != nil {
				return err
			}
		}
		if callbacks.OnToolCallResult != nil {
			if err := callbacks.OnToolCallResult(ToolCallResult{
				ToolCallID: id, ToolName: "web_search", Command: "search",
				Status: constants.ToolCallStatusCompleted, Output: string(encoded),
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
