package gemini

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"slimebot/internal/services/llm"
)

type groundingTestTransport struct{ target *url.URL }

func (t groundingTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	forward := r.Clone(r.Context())
	forward.URL.Scheme, forward.URL.Host = t.target.Scheme, t.target.Host
	return http.DefaultTransport.RoundTrip(forward)
}

func TestGeminiGroundingAndSearchFallback(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		t.Run(fmt.Sprint(refuse), func(t *testing.T) {
			requests := make(chan string, 3)
			call := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				requests <- string(body)
				call++
				if refuse && call == 1 {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":{"message":"Tool use with function calling is unsupported"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if !refuse {
					writeEvent(w, `{"candidates":[{"content":{"parts":[{"text":"Sunny."}]},"groundingMetadata":{"webSearchQueries":["weather","weather"],"groundingChunks":[{"web":{"uri":"https://example.org/report","title":"Report"}}],"groundingSupports":[{"segment":{"text":"Clear skies"},"groundingChunkIndices":[0]}]}}]}`)
				}
				writeEvent(w, `{"candidates":[{"content":{"parts":[{"text":"Done."}]},"finishReason":"STOP"}]}`)
			}))
			defer server.Close()
			base, _ := url.Parse(server.URL)
			client := &GeminiClient{client: &http.Client{Transport: groundingTestTransport{base}}}
			cfg := llm.ModelRuntimeConfig{Provider: llm.ProviderGemini, BaseURL: "https://generativelanguage.googleapis.com/v1beta", Model: "grounding-test-" + fmt.Sprint(refuse), APIKey: "key", Purpose: "chat", WebSearchMode: "auto"}
			defs := []llm.ToolDef{{Name: llm.WebSearchFunction}, {Name: "web_extract__extract"}}
			var event llm.NativeWebSearchEvent
			result, err := client.StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "weather"}}, defs,
				llm.StreamCallbacks{OnWebSearch: func(value llm.NativeWebSearchEvent) error { event = value; return nil }})
			if err != nil {
				t.Fatal(err)
			}
			first := <-requests
			if !strings.Contains(first, `"google_search":{}`) || strings.Contains(first, llm.WebSearchFunction) || !strings.Contains(first, "web_extract__extract") {
				t.Fatalf("incorrect native request: %s", first)
			}
			if refuse {
				retry := <-requests
				if strings.Contains(retry, "google_search") || !strings.Contains(retry, llm.WebSearchFunction) ||
					!llm.ThinkingRefusals.Has(cfg, llm.NativeWebSearchUnsupported) || len(result.WebSearches) > 0 {
					t.Fatalf("incorrect fallback: %s, %+v", retry, result)
				}
			} else if len(result.ToolCalls) != 0 || len(event.Queries) != 1 || len(result.Citations) != 1 || result.Citations[0].Snippet != "Clear skies" {
				t.Fatalf("incorrect grounding data: %+v, %+v", result, event)
			}
		})
	}
}
