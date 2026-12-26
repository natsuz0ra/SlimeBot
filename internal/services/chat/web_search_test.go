package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	llm "slimebot/internal/services/llm"
)

type searchTestProvider func(llm.ModelRuntimeConfig, []llm.ToolDef, llm.StreamCallbacks) (*llm.StreamResult, error)

func (p searchTestProvider) StreamChatWithTools(_ context.Context, cfg llm.ModelRuntimeConfig, _ []llm.ChatMessage, defs []llm.ToolDef, cb llm.StreamCallbacks) (*llm.StreamResult, error) {
	return p(cfg, defs, cb)
}

func TestChatNativeWebSearchPersistenceAndToolSelection(t *testing.T) {
	for _, mode := range []string{"auto", "tool_only", "off"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("SLIMEBOT_HOME", t.TempDir())
			ctx := t.Context()
			repo := newTestRepo(t)
			req := turnTestRequest(t, repo)
			model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{
				Name: "official search", Provider: llm.ProviderDeepSeek, BaseURL: "https://api.deepseek.com/v1",
				APIKey: "test", Model: "native-search-persistence",
			})
			if err != nil {
				t.Fatal(err)
			}
			req.ModelID = model.ID
			if err := repo.SetSetting(ctx, constants.SettingWebSearchMode, mode); err != nil {
				t.Fatal(err)
			}
			provider := searchTestProvider(func(cfg llm.ModelRuntimeConfig, defs []llm.ToolDef, callbacks llm.StreamCallbacks) (*llm.StreamResult, error) {
				if cfg.Purpose != "chat" {
					return &llm.StreamResult{}, nil
				}
				if cfg.WebSearchMode != mode || containsToolName(defs, llm.WebSearchFunction) != (mode == "tool_only") {
					t.Errorf("mode %q sent incorrect search definitions: %q %v", mode, cfg.WebSearchMode, toolNames(defs))
				}
				if !containsToolName(defs, "web_extract__extract") {
					t.Error("web_extract was removed from this turn")
				}
				if err := callbacks.OnChunk("Weather report."); err != nil {
					return nil, err
				}
				result := &llm.StreamResult{AssistantMessage: llm.ChatMessage{Role: "assistant", Content: "Weather report."}}
				if mode == "auto" {
					event := llm.NativeWebSearchEvent{ID: "server-id", Provider: "deepseek", Queries: []string{"weather", "forecast"},
						Results: []llm.WebSearchCitation{{Title: "Weather source", URL: "https://example.org/weather", Snippet: "Sunny"}}}
					result.WebSearches = []llm.NativeWebSearchEvent{event}
					if err := callbacks.OnWebSearch(event); err != nil {
						return nil, err
					}
				}
				return result, nil
			})
			service := NewChatService(repo, repo, llm.NewFactory(provider), nil, nil)
			var results []ToolCallResult
			turn, err := service.RunTurn(ctx, req, AgentCallbacks{OnToolCallResult: func(result ToolCallResult) error {
				results = append(results, result)
				return nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			tools, err := repo.ListSessionToolCallRecordsByAssistantMessageIDs(ctx, req.SessionID, []string{turn.AssistantMessageID})
			if err != nil {
				t.Fatal(err)
			}
			if mode != "auto" {
				if len(tools) != 0 || len(results) != 0 {
					t.Fatalf("unexpected native records: %+v, %+v", tools, results)
				}
				return
			}
			if len(tools) != 1 || len(results) != 1 || tools[0].ToolName != "web_search" || tools[0].Status != constants.ToolCallStatusCompleted ||
				!strings.Contains(turn.Answer, tools[0].ToolCallID) {
				t.Fatalf("missing search activity: %+v, %+v, %+v", tools, results, turn)
			}
			var found nativeWebSearchOutput
			if err := json.Unmarshal([]byte(tools[0].Output), &found); err != nil || !found.Native || found.Provider != "deepseek" ||
				len(found.Queries) != 2 || found.Query != "weather" || len(found.Results) != 1 || found.Results[0].Content != "Sunny" {
				t.Fatalf("wrong persisted search output: %+v, %v", found, err)
			}
			if _, _, replay := buildHistoricalToolReplay(tools); replay {
				t.Fatal("native search was replayed as a local function call")
			}
		})
	}
}
