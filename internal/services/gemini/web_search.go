package gemini

import "slimebot/internal/services/llm"

type groundingMetadata struct {
	Queries []string `json:"webSearchQueries"`
	Chunks  []struct {
		Web *llm.WebSearchWireCitation `json:"web"`
	} `json:"groundingChunks"`
	Supports []struct {
		Segment struct {
			Text string `json:"text"`
		} `json:"segment"`
		Indexes []int `json:"groundingChunkIndices"`
	} `json:"groundingSupports"`
}

func (g groundingMetadata) record(activity *llm.WebSearchActivity) {
	snippets := make(map[int]string)
	for _, support := range g.Supports {
		for _, index := range support.Indexes {
			if snippets[index] == "" {
				snippets[index] = support.Segment.Text
			}
		}
	}
	var results []llm.WebSearchCitation
	for index, chunk := range g.Chunks {
		if chunk.Web == nil {
			continue
		}
		citation := chunk.Web.Citation()
		if citation.Snippet == "" {
			citation.Snippet = snippets[index]
		}
		results = append(results, citation)
	}
	if len(g.Queries) > 0 || len(results) > 0 {
		activity.Add("", g.Queries, results)
	}
}
