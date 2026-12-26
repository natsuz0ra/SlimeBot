package llm

import (
	"net/url"
	"strings"
)

// WebSearchWireCitation is the source shape shared by compatible provider streams.
type WebSearchWireCitation struct {
	Title     string `json:"title"`
	URL       string `json:"url"`
	URI       string `json:"uri"`
	Link      string `json:"link"`
	Snippet   string `json:"snippet"`
	Content   string `json:"content"`
	CitedText string `json:"cited_text"`
	Source    string `json:"source"`
}

func (c WebSearchWireCitation) Citation() WebSearchCitation {
	return WebSearchCitation{
		Title: c.Title, URL: firstSearchText(c.URL, c.URI, c.Link),
		Snippet: firstSearchText(c.Snippet, c.Content, c.CitedText), Source: c.Source,
	}
}

func firstSearchText(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// WebSearchActivity coalesces search events and citation deltas until the
// provider stream completes. Events are kept in first-seen order.
type WebSearchActivity struct {
	Provider  string
	events    []NativeWebSearchEvent
	citations []WebSearchCitation
}

func (a *WebSearchActivity) Add(id string, queries []string, results []WebSearchCitation) {
	if a.Provider == "" {
		return
	}
	for i := range a.events {
		if a.events[i].ID == id {
			event := &a.events[i]
			event.Queries = mergeSearchQueries(event.Queries, queries)
			event.Results = mergeSearchCitations(event.Results, results, a.Provider)
			return
		}
	}
	a.events = append(a.events, NativeWebSearchEvent{
		ID: id, Provider: a.Provider, Queries: mergeSearchQueries(nil, queries),
		Results: mergeSearchCitations(nil, results, a.Provider),
	})
}

func (a *WebSearchActivity) Cite(citation WebSearchCitation) {
	a.citations = mergeSearchCitations(a.citations, []WebSearchCitation{citation}, a.Provider)
}

func (a *WebSearchActivity) Attach(result *StreamResult, callbacks StreamCallbacks) error {
	if len(a.citations) > 0 && len(a.events) == 0 {
		a.Add("", nil, a.citations)
	}
	for _, citation := range a.citations {
		attached := false
		for i := range a.events {
			event := &a.events[i]
			for _, source := range event.Results {
				if source.URL == citation.URL {
					event.Results = mergeSearchCitations(event.Results, []WebSearchCitation{citation}, a.Provider)
					attached = true
					break
				}
			}
		}
		if !attached && len(a.events) > 0 {
			event := &a.events[len(a.events)-1]
			event.Results = mergeSearchCitations(event.Results, []WebSearchCitation{citation}, a.Provider)
		}
	}
	for _, event := range a.events {
		result.WebSearches = append(result.WebSearches, event)
		result.Citations = mergeSearchCitations(result.Citations, event.Results, a.Provider)
		if callbacks.OnWebSearch != nil {
			if err := callbacks.OnWebSearch(event); err != nil {
				return err
			}
		}
	}
	return nil
}

func mergeSearchQueries(queries, incoming []string) []string {
	for _, query := range incoming {
		query = strings.TrimSpace(query)
		if query == "" {
			continue
		}
		found := false
		for _, existing := range queries {
			if existing == query {
				found = true
				break
			}
		}
		if !found {
			queries = append(queries, query)
		}
	}
	return queries
}

func mergeSearchCitations(citations, incoming []WebSearchCitation, provider string) []WebSearchCitation {
	for _, item := range incoming {
		item.URL = strings.TrimSpace(item.URL)
		u, err := url.Parse(item.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			continue
		}
		u.Fragment = ""
		item.URL = u.String()
		item.Title = strings.TrimSpace(item.Title)
		item.Snippet = strings.TrimSpace(item.Snippet)
		item.Source = firstSearchText(item.Source, provider)
		matched := false
		for i := range citations {
			current := &citations[i]
			if current.URL != item.URL {
				continue
			}
			current.Title = firstSearchText(current.Title, item.Title)
			current.Snippet = firstSearchText(current.Snippet, item.Snippet)
			matched = true
			break
		}
		if !matched {
			citations = append(citations, item)
		}
	}
	return citations
}
