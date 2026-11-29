package gemini

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"slimebot/internal/services/llm"
)

func TestGeminiThinkingRequestBodies(t *testing.T) {
	for _, tc := range []struct {
		model, level string
		want         *thinkingConfig
	}{
		{"gemini-1.5-pro", "high", nil},
		{"gemini-2.0-flash", "high", nil},
		{"gemini-2.5-pro", "off", &thinkingConfig{ThinkingBudget: new(128)}},
		{"gemini-2.5-pro", "max", &thinkingConfig{ThinkingBudget: new(32000), IncludeThoughts: new(true)}},
		{"gemini-2.5-flash", "off", &thinkingConfig{ThinkingBudget: new(0)}},
		{"gemini-2.5-flash-lite", "off", &thinkingConfig{ThinkingBudget: new(0)}},
		{"gemini-2.5-flash-lite", "xhigh", &thinkingConfig{ThinkingBudget: new(24576), IncludeThoughts: new(true)}},
		{"gemini-3-pro-preview", "medium", &thinkingConfig{ThinkingLevel: "high", IncludeThoughts: new(true)}},
		{"gemini-3.5-flash", "off", &thinkingConfig{ThinkingLevel: "minimal", IncludeThoughts: new(false)}},
		{"gemini-3.8-flash", "minimal", &thinkingConfig{ThinkingLevel: "low", IncludeThoughts: new(true)}},
		{"gemini-4-argon", "max", &thinkingConfig{ThinkingLevel: "high", IncludeThoughts: new(true)}},
		{"gemini-4-neon", "max", &thinkingConfig{ThinkingLevel: "xhigh", IncludeThoughts: new(true)}},
	} {
		t.Run(tc.model+"/"+tc.level, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body request
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if got := body.GenerationConfig.ThinkingConfig; !reflect.DeepEqual(got, tc.want) {
					raw, _ := json.Marshal(got)
					want, _ := json.Marshal(tc.want)
					t.Errorf("thinkingConfig = %s, want %s", raw, want)
				}
				finishGemini(w)
			}))
			defer s.Close()
			cfg := llm.ModelRuntimeConfig{BaseURL: s.URL, PresetID: "google-vertex", Model: tc.model, ThinkingLevel: tc.level}
			if _, err := NewGeminiClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func finishGemini(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	writeEvent(w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
}

func TestGeminiRetriesRejectedThinkingLevel(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		want := "low"
		if calls == 1 {
			want = "minimal"
		}
		if got := body.GenerationConfig.ThinkingConfig; got == nil || got.ThinkingLevel != want {
			t.Errorf("request %d: thinking = %+v, want %q", calls, got, want)
		}
		if calls == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"Thinking level is unsupported: THINKING_LEVEL_MINIMAL"}}`)
			return
		}
		finishGemini(w)
	}))
	defer s.Close()
	cfg := llm.ModelRuntimeConfig{BaseURL: s.URL, Model: "gemini-3.5-flash", ThinkingLevel: "off"}
	for _, want := range []int{2, 3} {
		if _, err := NewGeminiClient().StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, nil, llm.StreamCallbacks{}); err != nil || calls != want {
			t.Fatalf("calls=%d want %d, error %v", calls, want, err)
		}
	}
}
