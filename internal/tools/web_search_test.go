package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"slimebot/internal/domain"
)

func TestWebSearchToolSearchSuccess(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("unexpected auth header: %s", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{
			"query":"Who is Leo Messi?",
			"answer":"Messi is an Argentine footballer.",
			"results":[
				{"title":"Britannica","url":"https://www.britannica.com/facts/Lionel-Messi","content":"summary text","score":0.88}
			]
		}`)),
			Request: r,
		}, nil
	})}

	tool := newWebSearchTool("https://example.test", client, func() string { return "test-key" })
	result, err := tool.Execute(context.Background(), "search", map[string]any{"query": "Who is Leo Messi?"})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.Error != "" {
		t.Fatalf("expected empty result error, got %s", result.Error)
	}
	if !strings.Contains(result.Output, "Messi is an Argentine footballer.") {
		t.Fatalf("expected output to contain answer, got %s", result.Output)
	}
	if !strings.Contains(result.Output, "https://www.britannica.com/facts/Lionel-Messi") {
		t.Fatalf("expected output to contain source URL, got %s", result.Output)
	}
}

func TestWebSearchBackendsShareNormalizedOutput(t *testing.T) {
	for _, tc := range []struct {
		provider, endpoint, override, body string
		check                              func(map[string]any) bool
	}{
		{"tavily", "https://api.tavily.com/search", "", `{"answer":"yes","results":[{"title":"Source","url":"https://example.com","content":"Snippet","score":0.5}]}`,
			func(m map[string]any) bool {
				return m["query"] == "weather" && m["max_results"] == float64(5) && m["include_answer"] == true
			}},
		{"deepseek", "https://api.deepseek.com/v1/tools/search", "", `{"data":{"results":[{"title":"Source","link":"https://example.com","snippet":"Snippet"}]}}`,
			func(m map[string]any) bool {
				return m["query"] == "weather" && m["count"] == float64(5) && m["need_content"] == true
			}},
		{"zhipu", "https://open.bigmodel.cn/api/paas/v4/web_search", "", `{"search_result":[{"title":"Source","link":"https://example.com","content":"Snippet"}]}`,
			func(m map[string]any) bool {
				return m["search_query"] == "weather" && m["count"] == float64(5) && m["search_engine"] == "search_pro"
			}},
		{"kimi", "https://api.moonshot.ai/v1/tools/search", "https://api.moonshot.ai/v1/tools/search", `{"data":[{"title":"Source","url":"https://example.com","summary":"Snippet"},{"title":"Invalid","url":"javascript:alert(1)"}]}`,
			func(m map[string]any) bool { return m["query"] == "weather" }},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !tc.check(body) || r.URL.String() != tc.endpoint ||
					r.Header.Get("Authorization") != "Bearer vendor-secret" {
					t.Fatalf("incorrect search request: %s %+v (%v)", r.URL, body, err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
			})}
			tool := newWebSearchTool("https://api.tavily.com", client, func() string { return "env-fallback" })
			credential := domain.WebSearchCredential{Provider: tc.provider, Endpoint: tc.override, APIKey: "vendor-secret"}
			ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{WebSearch: &credential})
			result, err := tool.Execute(ctx, "search", map[string]any{"query": " weather "})
			if err != nil || result.Error != "" {
				t.Fatalf("search failed: %+v, %v", result, err)
			}
			var output webSearchOutput
			if err := json.Unmarshal([]byte(result.Output), &output); err != nil || output.Provider != tc.provider ||
				output.Query != "weather" || len(output.Results) != 1 || output.Results[0].Content != "Snippet" {
				t.Fatalf("incorrect result: %+v, %v", output, err)
			}
		})
	}
}

func TestWebSearchExplicitProviderDoesNotUseEnvironmentKey(t *testing.T) {
	tool := newWebSearchTool("https://api.tavily.com", &http.Client{}, func() string { return "env-fallback" })
	ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{WebSearch: &domain.WebSearchCredential{Provider: "zhipu"}})
	_, err := tool.Execute(ctx, "search", map[string]any{"query": "weather"})
	if err == nil || !strings.Contains(err.Error(), "zhipu") {
		t.Fatalf("expected a provider-specific key error, got %v", err)
	}
}

func TestWebSearchToolMissingAPIKey(t *testing.T) {
	tool := newWebSearchTool("https://api.tavily.com", &http.Client{}, func() string { return "" })
	_, err := tool.Execute(context.Background(), "search", map[string]any{"query": "test"})
	if err == nil {
		t.Fatal("expected error when API key is empty")
	}
	if !strings.Contains(err.Error(), "WEB_SEARCH_API_KEY") {
		t.Fatalf("expected env key hint in error, got %v", err)
	}
}

func TestWebSearchToolUpstreamError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"detail":{"error":"Invalid topic. Must be 'general' or 'news'."}}`)),
			Request:    r,
		}, nil
	})}

	tool := newWebSearchTool("https://example.test", client, func() string { return "test-key" })
	result, err := tool.Execute(context.Background(), "search", map[string]any{"query": "test"})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if !strings.Contains(result.Error, "Invalid topic") {
		t.Fatalf("expected upstream detail error, got %s", result.Error)
	}
}
