package config_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"slimebot/internal/services/anthropic"
	"slimebot/internal/services/config"
	"slimebot/internal/services/gemini"
	"slimebot/internal/services/llm"
	"slimebot/internal/services/openai"
)

// Keep the preset path, but send every SDK request to loopback with a dummy key.
// Host-based routing is covered separately by TestProviderPresetRequestTargets.
func TestPresetStreamingRoutes(t *testing.T) {
	factory := llm.NewFactory(openai.NewOpenAIClient())
	factory.Register(llm.ProviderAnthropic, anthropic.NewAnthropicClient())
	factory.Register(llm.ProviderGemini, gemini.NewGeminiClient())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools []json.RawMessage `json:"tools"`
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Tools) == 0 || r.URL.Path != r.Header.Get("X-Test-Path") {
			http.Error(w, "unexpected request: "+r.URL.Path, 400)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-key" && r.Header.Get("X-Api-Key") != "test-key" && r.Header.Get("Api-Key") != "test-key" && r.Header.Get("X-Goog-Api-Key") != "test-key" {
			http.Error(w, "missing auth", 403)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch {
		case strings.HasSuffix(r.URL.Path, "/messages"):
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		case strings.HasSuffix(r.URL.Path, ":streamGenerateContent"):
			fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]}\n\n")
		default:
			fmt.Fprint(w, "data: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}
	}))
	defer server.Close()
	for _, preset := range config.ListProviderPresets().Presets {
		check := func(region string, endpoints map[string]string) {
			for protocol, endpoint := range endpoints {
				t.Run(preset.ID+"/"+region+"/"+protocol, func(t *testing.T) {
					u, err := url.Parse(endpoint)
					if err != nil {
						t.Fatal(err)
					}
					base := strings.TrimRight(u.Path, "/")
					if endpoint == "" && preset.ID == "azure" {
						base = "/openai/v1"
					}
					path := base + "/chat/completions"
					switch protocol {
					case llm.ProviderAnthropic:
						path = strings.TrimSuffix(base, "/v1") + "/v1/messages"
					case llm.ProviderGemini:
						path = base + "/models/test-model:streamGenerateContent"
					}
					cfg := llm.ModelRuntimeConfig{Provider: protocol, PresetID: preset.ID, RegionID: region, BaseURL: server.URL + base, Model: "test-model", APIKey: "test-key", Headers: map[string]string{"X-Test-Path": path}, ContextSize: 8192, MaxOutputTokens: 512}
					client, err := factory.ResolveProvider(protocol)
					if err != nil {
						t.Fatal(err)
					}
					res, err := client.StreamChatWithTools(t.Context(), cfg, []llm.ChatMessage{{Role: "user", Content: "hi"}}, []llm.ToolDef{{Name: "example", Description: "Test tool", Parameters: map[string]any{"type": "object", "properties": map[string]any{}}}}, llm.StreamCallbacks{DisableSDKRetries: true})
					if err != nil || res == nil || res.FinishReason == "" {
						t.Fatalf("stream=%+v err=%v", res, err)
					}
				})
			}
		}
		check("default", preset.Endpoints)
		for _, region := range preset.Regions {
			check(region.ID, region.Endpoints)
		}
	}
}
