package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
)

type webSearchTool struct {
	baseURL   string
	client    *http.Client
	getAPIKey func() string
}

type webSearchResult struct {
	Title   string   `json:"title"`
	URL     string   `json:"url"`
	Content string   `json:"content"`
	Score   *float64 `json:"score,omitempty"`
}

type webSearchOutput struct {
	Query    string            `json:"query"`
	Answer   string            `json:"answer"`
	Provider string            `json:"provider"`
	Results  []webSearchResult `json:"results"`
}

func init() {
	Register(newWebSearchTool(
		constants.WebSearchBaseURL,
		&http.Client{Timeout: constants.WebSearchTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		func() string { return os.Getenv(constants.SettingWebSearchAPIKey) },
	))
}

func newWebSearchTool(baseURL string, client *http.Client, getAPIKey func() string) *webSearchTool {
	return &webSearchTool{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:  client, getAPIKey: getAPIKey,
	}
}

func (w *webSearchTool) Name() string { return "web_search" }

func (w *webSearchTool) Description() string {
	return "Search the web for recent public information and return answer summaries with source links."
}

func (w *webSearchTool) Commands() []Command {
	return []Command{{
		Name:        "search",
		Description: "Run a web search and return structured results with source links.",
		Params: []CommandParam{{
			Name: "query", Required: true,
			Description: "Search query. Prefer complete and specific questions over empty or vague keywords.",
			Example:     "Who is Leo Messi?",
		}},
	}}
}

func (w *webSearchTool) Execute(ctx context.Context, command string, params map[string]any) (*ExecuteResult, error) {
	if command != "search" {
		return nil, fmt.Errorf("web_search tool does not support command: %s", command)
	}
	query := paramStringTrim(params, "query")
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}
	search := turnToolRuntimeFromContext(ctx).WebSearch
	if search == nil {
		key := strings.TrimSpace(w.getAPIKey())
		if key == constants.WebSearchAPIKeyPlaceholder {
			key = ""
		}
		search = &domain.WebSearchCredential{Provider: "tavily", APIKey: key}
	}
	if search.APIKey == "" {
		if search.Provider != "" && search.Provider != "tavily" {
			return nil, fmt.Errorf("web_search: configure a dedicated API key or a saved %s model provider API key", search.Provider)
		}
		return nil, fmt.Errorf("WEB_SEARCH_API_KEY is not configured; select a search provider and configure its key")
	}

	endpoint, body := w.searchRequest(*search, query)
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("build web_search request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+search.APIKey)
	resp, err := w.client.Do(req)
	if err != nil {
		return &ExecuteResult{Error: fmt.Sprintf("web_search request failed: %s", err)}, nil
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, constants.WebSearchMaxResponseSize+1))
	if err != nil {
		return &ExecuteResult{Error: fmt.Sprintf("read web_search response: %s", err)}, nil
	}
	if len(raw) > constants.WebSearchMaxResponseSize {
		return &ExecuteResult{Error: "web_search response exceeded the size limit"}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &ExecuteResult{Error: webSearchError(resp.StatusCode, raw, search.APIKey)}, nil
	}
	output, err := parseWebSearchResponse(raw, query, search.Provider)
	if err != nil {
		return &ExecuteResult{Error: strings.ReplaceAll(err.Error(), search.APIKey, "[redacted]")}, nil
	}
	encoded, err := json.Marshal(output)
	if err != nil {
		return nil, err
	}
	return &ExecuteResult{Output: string(encoded)}, nil
}

func (w *webSearchTool) searchRequest(search domain.WebSearchCredential, query string) (string, map[string]any) {
	const count = constants.WebSearchMaxSources
	switch search.Provider {
	case "deepseek":
		return "https://api.deepseek.com/v1/tools/search", map[string]any{"query": query, "count": count, "need_content": true}
	case "zhipu":
		return "https://open.bigmodel.cn/api/paas/v4/web_search", map[string]any{"search_engine": "search_pro", "search_query": query, "count": count}
	case "kimi":
		endpoint := search.Endpoint
		if endpoint == "" {
			endpoint = "https://api.moonshot.cn/v1/tools/search"
		}
		return endpoint, map[string]any{"query": query}
	default:
		return w.baseURL + "/search", map[string]any{"query": query, "max_results": count, "include_answer": true}
	}
}

type webSearchSource struct {
	Title   string   `json:"title"`
	URL     string   `json:"url"`
	Link    string   `json:"link"`
	Content string   `json:"content"`
	Snippet string   `json:"snippet"`
	Summary string   `json:"summary"`
	Score   *float64 `json:"score"`
}

type webSearchResponse struct {
	Answer        string            `json:"answer"`
	Results       []webSearchSource `json:"results"`
	SearchResults []webSearchSource `json:"search_results"`
	SearchResult  []webSearchSource `json:"search_result"`
	Data          json.RawMessage   `json:"data"`
	Error         json.RawMessage   `json:"error"`
}

func parseWebSearchResponse(raw []byte, query, provider string) (webSearchOutput, error) {
	out := webSearchOutput{Query: query, Provider: provider, Results: []webSearchResult{}}
	var data webSearchResponse
	if err := json.Unmarshal(raw, &data); err != nil {
		return out, fmt.Errorf("parse %s web_search response: %w", provider, err)
	}
	if len(data.Error) > 0 && string(data.Error) != "null" {
		return out, fmt.Errorf("%s web_search failed: %s", provider, searchErrorMessage(data.Error))
	}
	out.Answer = strings.TrimSpace(data.Answer)
	results := append(append(data.Results, data.SearchResults...), data.SearchResult...)
	if len(data.Data) > 0 && string(data.Data) != "null" {
		var nested webSearchResponse
		if err := json.Unmarshal(data.Data, &nested); err == nil {
			results = append(append(append(results, nested.Results...), nested.SearchResults...), nested.SearchResult...)
			if out.Answer == "" {
				out.Answer = strings.TrimSpace(nested.Answer)
			}
		} else {
			var sources []webSearchSource
			if err := json.Unmarshal(data.Data, &sources); err == nil {
				results = append(results, sources...)
			}
		}
	}
	seen := make(map[string]bool)
	for _, result := range results {
		link := firstWebSearchValue(result.URL, result.Link)
		parsed, err := url.Parse(link)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || seen[link] {
			continue
		}
		seen[link] = true
		out.Results = append(out.Results, webSearchResult{
			Title: strings.TrimSpace(result.Title), URL: link, Score: result.Score,
			Content: truncateRunes(firstWebSearchValue(result.Content, result.Snippet, result.Summary), constants.WebSearchMaxContentRunes),
		})
		if len(out.Results) == constants.WebSearchMaxSources {
			break
		}
	}
	return out, nil
}

func firstWebSearchValue(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func webSearchError(status int, body []byte, key string) string {
	return fmt.Sprintf("web_search request failed (status %d): %s", status, strings.ReplaceAll(searchErrorMessage(body), key, "[redacted]"))
}

func searchErrorMessage(raw []byte) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		for _, key := range []string{"message", "msg", "detail", "error"} {
			if value, ok := fields[key]; ok {
				return searchErrorMessage(value)
			}
		}
	}
	var message string
	if json.Unmarshal(raw, &message) != nil {
		message = strings.TrimSpace(string(raw))
	}
	if message == "" {
		message = "empty response body"
	}
	return truncateRunes(message, 1000)
}

func truncateRunes(input string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(input)
	if len(runes) <= max {
		return input
	}
	return string(runes[:max]) + "..."
}
