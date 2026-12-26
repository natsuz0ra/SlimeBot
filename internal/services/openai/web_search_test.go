package openai

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	llm "slimebot/internal/services/llm"
)

func TestCompatibleNativeSearchAndRefusalFallback(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, field string
		refuse                bool
	}{
		{"deepseek-native", "https://api.deepseek.com/v1", "deepseek_web_search", false},
		{"deepseek-refusal", "https://api.deepseek.com/v1", "deepseek_web_search", true},
		{"dashscope-refusal", "https://dashscope.aliyuncs.com/compatible-mode/v1", "enable_search", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan string, 3)
			call := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				requests <- string(body)
				call++
				if tc.refuse && call == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusUnprocessableEntity)
					fmt.Fprintf(w, `{"error":{"message":%q}}`, tc.field+" is not supported")
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if !tc.refuse {
					fmt.Fprint(w, `data: {"id":"x","choices":[{"delta":{"tool_calls":[{"index":1,"id":"native-1","type":"deepseek_web_search","function":{"arguments":"{\"query\":\"weather\"}"}}]}}]}`+"\n\n")
					fmt.Fprint(w, `data: {"id":"x","choices":[{"delta":{"tool_calls":[{"index":0,"id":"local-1","type":"function","function":{"name":"web_extract__extract","arguments":"{}"}}]}}]}`+"\n\n")
					fmt.Fprint(w, `data: {"id":"x","choices":[{"delta":{"content":"Sunny.","annotations":[{"type":"url_citation","url_citation":{"url":"https://example.com/weather","title":"Weather report"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				} else {
					fmt.Fprint(w, `data: {"id":"x","choices":[{"delta":{"content":"Fallback"},"finish_reason":"stop"}]}`+"\n\n")
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer server.Close()
			base, _ := url.Parse(server.URL)
			client := &OpenAIClient{Client: &http.Client{Transport: testOpenCodeTransport{base}}}
			cfg := llm.ModelRuntimeConfig{Provider: llm.ProviderOpenAI, BaseURL: tc.endpoint, APIKey: "key", Model: tc.name, Purpose: "chat", WebSearchMode: "auto"}
			defs := []llm.ToolDef{{Name: llm.WebSearchFunction}, {Name: "web_extract__extract"}}
			ctx := llm.WithWebSearchFallback(t.Context(), defs)
			defs = llm.SearchToolDefs(cfg, llm.ResolveWebSearchPlan(cfg, nil), defs)
			var event llm.NativeWebSearchEvent
			callbacks := llm.StreamCallbacks{OnWebSearch: func(value llm.NativeWebSearchEvent) error { event = value; return nil }}
			result, err := client.StreamChatWithTools(ctx, cfg, []llm.ChatMessage{{Role: "user", Content: "search"}}, defs, callbacks)
			if err != nil {
				t.Fatal(err)
			}
			first := <-requests
			if !json.Valid([]byte(first)) || !strings.Contains(first, tc.field) || strings.Contains(first, llm.WebSearchFunction) || !strings.Contains(first, "web_extract__extract") {
				t.Fatalf("incorrect native request: %s", first)
			}
			if tc.refuse {
				retry := <-requests
				if strings.Contains(retry, tc.field) || !strings.Contains(retry, llm.WebSearchFunction) ||
					!llm.ThinkingRefusals.Has(cfg, llm.NativeWebSearchUnsupported) || result.AssistantMessage.Content != "Fallback" {
					t.Fatalf("incorrect retry: %s, %+v", retry, result)
				}
				return
			}
			if !strings.Contains(first, "deepseek_read_url") || len(result.ToolCalls) != 1 || result.ToolCalls[0].ID != "local-1" ||
				len(event.Queries) != 1 || event.Queries[0] != "weather" || len(event.Results) != 1 || event.Results[0].Source != "deepseek" ||
				len(result.Citations) != 1 || result.Citations[0].Title != "Weather report" {
				t.Fatalf("wrong native events or local calls: %+v, %+v", result, event)
			}
		})
	}
}
