package openai

import (
	"encoding/json"
	"slices"
	"strings"

	"slimebot/internal/services/llm"

	"github.com/openai/openai-go/v3"
)

type compatibleSearchWire struct {
	ID            string                      `json:"id"`
	ToolUseID     string                      `json:"tool_use_id"`
	Type          string                      `json:"type"`
	Name          string                      `json:"name"`
	Query         string                      `json:"query"`
	Queries       []string                    `json:"queries"`
	SearchQueries []string                    `json:"search_queries"`
	Results       []llm.WebSearchWireCitation `json:"results"`
	SearchResults []llm.WebSearchWireCitation `json:"search_results"`
	Annotations   []struct {
		llm.WebSearchWireCitation
		URLCitation *llm.WebSearchWireCitation `json:"url_citation"`
	} `json:"annotations"`
	SearchInfo      json.RawMessage   `json:"search_info"`
	Input           json.RawMessage   `json:"input"`
	Action          json.RawMessage   `json:"action"`
	Content         json.RawMessage   `json:"content"`
	ContentBlocks   []json.RawMessage `json:"content_blocks"`
	ServerToolCalls []json.RawMessage `json:"server_tool_calls"`
	llm.WebSearchWireCitation
}

func captureCompatibleSearch(activity *llm.WebSearchActivity, raw json.RawMessage, eventID string, depth int) {
	if len(raw) == 0 || depth > 5 {
		return
	}
	if raw[0] == '[' {
		var blocks []json.RawMessage
		if json.Unmarshal(raw, &blocks) == nil {
			for _, block := range blocks {
				captureCompatibleSearch(activity, block, eventID, depth+1)
			}
		}
		return
	}
	var wire compatibleSearchWire
	if json.Unmarshal(raw, &wire) != nil {
		return
	}
	if wire.ToolUseID != "" {
		eventID = wire.ToolUseID
	} else if wire.ID != "" && (compatibleNativeSearchType(wire.Type) || llm.IsNativeSearchToolName(wire.Name)) {
		eventID = wire.ID
	}
	for _, annotation := range wire.Annotations {
		if annotation.URLCitation != nil {
			activity.Cite(annotation.URLCitation.Citation())
		} else {
			activity.Cite(annotation.Citation())
		}
	}
	var queries []string
	if wire.Query != "" {
		queries = append(queries, wire.Query)
	}
	queries = append(append(queries, wire.Queries...), wire.SearchQueries...)
	var results []llm.WebSearchCitation
	for _, item := range append(wire.Results, wire.SearchResults...) {
		results = append(results, item.Citation())
	}
	if source := wire.Citation(); source.URL != "" {
		results = append(results, source)
	}
	if len(queries) > 0 || len(results) > 0 || compatibleNativeSearchType(wire.Type) || llm.IsNativeSearchToolName(wire.Name) {
		activity.Add(eventID, queries, results)
	}
	for _, child := range []json.RawMessage{wire.SearchInfo, wire.Input, wire.Action, wire.Content} {
		captureCompatibleSearch(activity, child, eventID, depth+1)
	}
	for _, block := range append(wire.ContentBlocks, wire.ServerToolCalls...) {
		captureCompatibleSearch(activity, block, eventID, depth+1)
	}
}

func compatibleNativeSearchType(kind string) bool {
	return llm.IsNativeSearchToolName(kind) || strings.HasPrefix(kind, "web_search_") ||
		strings.HasPrefix(kind, "deepseek_web_search_") || strings.HasPrefix(kind, "deepseek_read_url_")
}

type compatibleStreamTool struct {
	id, kind, name string
	arguments      strings.Builder
}

func (t *compatibleStreamTool) local() bool {
	return (t.kind == "" || t.kind == "function") && !llm.IsNativeSearchToolName(t.name)
}

func (t *compatibleStreamTool) add(delta openai.ChatCompletionChunkChoiceDeltaToolCall) {
	if delta.ID != "" {
		t.id = delta.ID
	}
	if delta.Type != "" {
		t.kind = string(delta.Type)
	}
	t.name += delta.Function.Name
	t.arguments.WriteString(delta.Function.Arguments)
}

func finishCompatibleTools(tools map[int64]*compatibleStreamTool, activity *llm.WebSearchActivity) (calls []llm.ToolCallInfo, complete bool) {
	indexes := make([]int64, 0, len(tools))
	for index := range tools {
		indexes = append(indexes, index)
	}
	slices.Sort(indexes)
	complete = true
	for _, index := range indexes {
		call := tools[index]
		args := strings.TrimSpace(call.arguments.String())
		if !call.local() {
			if compatibleNativeSearchType(call.kind) || llm.IsNativeSearchToolName(call.name) || call.kind == "server_tool_use" {
				activity.Add(call.id, nil, nil)
				captureCompatibleSearch(activity, json.RawMessage(args), call.id, 0)
			}
			continue
		}
		if strings.TrimSpace(call.name) == "" || (args != "" && !json.Valid([]byte(args))) {
			complete = false
		}
		if args == "" {
			args = "{}"
		}
		calls = append(calls, llm.ToolCallInfo{ID: call.id, Name: call.name, Arguments: args})
	}
	return calls, complete
}
