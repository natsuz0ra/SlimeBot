package anthropic

import (
	"encoding/json"
	"strings"

	"slimebot/internal/services/llm"
)

type anthropicSearchBlock struct {
	Type      string                      `json:"type"`
	ID        string                      `json:"id"`
	Name      string                      `json:"name"`
	ToolUseID string                      `json:"tool_use_id"`
	Input     json.RawMessage             `json:"input"`
	Content   json.RawMessage             `json:"content"`
	Citations []llm.WebSearchWireCitation `json:"citations"`
}

type pendingServerSearch struct {
	id     string
	input  json.RawMessage
	deltas strings.Builder
}

func (p *pendingServerSearch) finish(activity *llm.WebSearchActivity) {
	var args struct {
		Query   string   `json:"query"`
		Queries []string `json:"queries"`
	}
	input := p.input
	if p.deltas.Len() > 0 {
		input = json.RawMessage(p.deltas.String())
	}
	_ = json.Unmarshal(input, &args)
	activity.Add(p.id, append([]string{args.Query}, args.Queries...), nil)
}

func readAnthropicSearchBlock(raw string, activity *llm.WebSearchActivity) (*pendingServerSearch, bool) {
	var block anthropicSearchBlock
	if json.Unmarshal([]byte(raw), &block) != nil {
		return nil, false
	}
	for _, citation := range block.Citations {
		activity.Cite(citation.Citation())
	}
	if (block.Type == "server_tool_use" || block.Type == "tool_use" || llm.IsNativeSearchToolName(block.Type)) &&
		(llm.IsNativeSearchToolName(block.Name) || llm.IsNativeSearchToolName(block.Type)) {
		activity.Add(block.ID, nil, nil)
		return &pendingServerSearch{id: block.ID, input: block.Input}, true
	}
	if strings.Contains(block.Type, "web_search") && strings.Contains(block.Type, "result") ||
		strings.Contains(block.Type, "read_url") && strings.Contains(block.Type, "result") {
		var content []llm.WebSearchWireCitation
		_ = json.Unmarshal(block.Content, &content)
		var results []llm.WebSearchCitation
		for _, item := range content {
			results = append(results, item.Citation())
		}
		activity.Add(block.ToolUseID, nil, results)
		return nil, true
	}
	return nil, block.Type == "server_tool_use"
}

func readAnthropicCitationDelta(raw string, activity *llm.WebSearchActivity) {
	var event struct {
		Delta struct {
			Citation llm.WebSearchWireCitation `json:"citation"`
		} `json:"delta"`
	}
	if json.Unmarshal([]byte(raw), &event) == nil {
		activity.Cite(event.Delta.Citation.Citation())
	}
}
