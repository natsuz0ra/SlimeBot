package anthropic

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

type nativeSearchTransport struct{ target *url.URL }

func (t nativeSearchTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	forward := r.Clone(r.Context())
	forward.URL.Scheme, forward.URL.Host = t.target.Scheme, t.target.Host
	return http.DefaultTransport.RoundTrip(forward)
}

func TestAnthropicNativeWebSearchWireAndCitations(t *testing.T) {
	for _, tc := range []struct{ name, base, serverTool, toolName string }{
		{"claude-native", "https://api.anthropic.com", "web_search_20250305", "web_search"},
		{"deepseek-native", "https://api.deepseek.com/anthropic", "deepseek_web_search", "deepseek_web_search"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				if !strings.Contains(body, tc.serverTool) || strings.Contains(body, llm.WebSearchFunction) || !strings.Contains(body, "web_extract__extract") {
					t.Errorf("invalid tools: %s", body)
				}
				switch tc.toolName {
				case "web_search":
					if !strings.Contains(body, `"max_uses":5`) {
						t.Errorf("missing native search usage bound: %s", body)
					}
				case "deepseek_web_search":
					if !strings.Contains(body, "deepseek_read_url") {
						t.Errorf("missing native read tool: %s", body)
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				events := []string{
					fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srv1","name":%q,"input":{}}}`, tc.toolName),
					`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"weather\"}"}}`,
					`{"type":"content_block_stop","index":0}`,
					`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srv1","content":[{"type":"web_search_result","url":"https://example.com/weather","title":"Weather"}]}}`,
					`{"type":"content_block_stop","index":1}`,
					`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":"Sunny."}}`,
					`{"type":"content_block_delta","index":2,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","url":"https://example.com/weather","cited_text":"Clear skies"}}}`,
					`{"type":"content_block_stop","index":2}`,
					`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":10}}`,
					`{"type":"message_stop"}`,
				}
				for _, event := range events {
					var frame struct {
						Type string `json:"type"`
					}
					if err := json.Unmarshal([]byte(event), &frame); err != nil {
						t.Error(err)
						return
					}
					fmt.Fprintf(w, "event: %s\ndata: %s\n\n", frame.Type, event)
				}
			}))
			defer server.Close()
			base, _ := url.Parse(server.URL)
			client := &AnthropicClient{Client: &http.Client{Transport: nativeSearchTransport{base}}}
			cfg := llm.ModelRuntimeConfig{BaseURL: tc.base, APIKey: "key", Model: tc.name, Purpose: "chat", WebSearchMode: "auto"}
			defs := []llm.ToolDef{{Name: llm.WebSearchFunction}, {Name: "web_extract__extract", Parameters: map[string]any{"type": "object"}}}
			var activityCount, localDeltas int
			callbacks := llm.StreamCallbacks{OnWebSearch: func(llm.NativeWebSearchEvent) error { activityCount++; return nil }, OnToolCallDelta: func() { localDeltas++ }}
			result, err := client.StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "search"}}, defs, callbacks)
			if err != nil {
				t.Fatal(err)
			}
			if result.AssistantMessage.Content != "Sunny." || len(result.ToolCalls) != 0 || localDeltas != 0 || activityCount != 1 ||
				len(result.WebSearches) != 1 || len(result.WebSearches[0].Queries) != 1 || result.WebSearches[0].Queries[0] != "weather" ||
				len(result.Citations) != 1 || result.Citations[0].Snippet != "Clear skies" {
				t.Fatalf("incorrect search result: %+v, callbacks %d/%d", result, activityCount, localDeltas)
			}
		})
	}
}
