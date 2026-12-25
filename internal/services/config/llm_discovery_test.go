package config

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"slimebot/internal/repositories"
	"slimebot/internal/services/llm"
)

func TestDiscoverModelsUsesSavedProviderCredentials(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected request: %s %#v", r.URL, r.Header)
		}
		fmt.Fprint(w, `{"data":[{"id":"z-model"},{"id":"a-model"}]}`)
	}))
	defer server.Close()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "discover_openai"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(context.Background(), LLMProviderInput{Name: "Gateway", Protocol: "openai", BaseURL: server.URL + "/v1", APIKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	found, err := svc.DiscoverModels(context.Background(), provider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(found) != 2 || found[0].ID != "a-model" {
		t.Fatalf("unexpected discovery result: %+v", found)
	}
}

func TestDiscoverAnthropicModelsPaginatesAndKeepsContextSize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != "secret" || r.Header.Get("anthropic-version") == "" {
			t.Errorf("unexpected request: %s %#v", r.URL, r.Header)
		}
		if r.URL.Query().Get("after_id") == "" {
			fmt.Fprint(w, `{"data":[{"id":"claude-a","display_name":"Claude A","max_input_tokens":200000}],"has_more":true,"last_id":"claude-a"}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"claude-b","max_input_tokens":100000}],"has_more":false}`)
	}))
	defer server.Close()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "discover_anthropic"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(context.Background(), LLMProviderInput{Name: "Anthropic", Protocol: "anthropic", BaseURL: server.URL, APIKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	found, err := svc.DiscoverModels(context.Background(), provider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].ContextSize != 200000 || found[1].Name != "claude-b" {
		t.Fatalf("unexpected discovery result: %+v", found)
	}
}

func TestDiscoverModelsReadsCompatibleContextMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"a","context_length":131072},{"id":"b","max_model_len":"262144"},{"id":"c","metadata":{"context_window":32768}},{"id":"d"},{"id":"e","metadata":"unexpected"}]}`)
	}))
	defer server.Close()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "discover_context_metadata"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(context.Background(), LLMProviderInput{Name: "Gateway", Protocol: "openai", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	models, err := svc.DiscoverModels(context.Background(), provider.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{131072, 262144, 32768, 0, 0} {
		if models[i].ContextSize != want {
			t.Fatalf("%s: expected %d, got %d", models[i].ID, want, models[i].ContextSize)
		}
	}
}

func TestCreateModelAutomaticallyDetectsContextAndMarksFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"known","context_length":128000},{"id":"unknown"}]}`)
	}))
	defer server.Close()
	ctx := context.Background()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "auto_context_save"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(ctx, LLMProviderInput{Name: "Gateway", Protocol: "openai", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	known, err := svc.Create(ctx, LLMConfigInput{ProviderID: provider.ID, Name: "Known", Model: "known", ContextSizeSource: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := svc.Create(ctx, LLMConfigInput{ProviderID: provider.ID, Name: "Unknown", Model: "unknown", ContextSizeSource: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if known.ContextSize != 128000 || known.ContextSizeSource != "detected" {
		t.Fatalf("unexpected detected context: %+v", known)
	}
	if unknown.ContextSize != 1_000_000 || unknown.ContextSizeSource != "fallback" {
		t.Fatalf("unexpected fallback context: %+v", unknown)
	}
	stored, err := repo.GetLLMConfigByID(ctx, known.ID)
	if err != nil || stored.ContextSizeSource != "detected" {
		t.Fatalf("detected source was not persisted: %+v, %v", stored, err)
	}
}

func TestProviderKeyCanBeRetainedOrExplicitlyCleared(t *testing.T) {
	ctx := context.Background()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "provider_key_update"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(ctx, LLMProviderInput{Name: "Gateway", Protocol: "openai", BaseURL: "http://localhost:11434/v1", APIKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	model, err := svc.Create(ctx, LLMConfigInput{ProviderID: provider.ID, Name: "Test", Model: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.UpdateProvider(ctx, provider.ID, LLMProviderInput{Name: "Gateway", Protocol: "openai", BaseURL: "http://localhost:11434/v1"}); err != nil {
		t.Fatal(err)
	}
	retained, err := repo.GetLLMConfigByID(ctx, model.ID)
	if err != nil || retained.APIKey != "secret" {
		t.Fatalf("key was not retained: %+v, %v", retained, err)
	}
	if err := svc.UpdateProvider(ctx, provider.ID, LLMProviderInput{Name: "Gateway", Protocol: "openai", BaseURL: "http://localhost:11434/v1", ClearAPIKey: true}); err != nil {
		t.Fatal(err)
	}
	cleared, err := repo.GetLLMConfigByID(ctx, model.ID)
	if err != nil || cleared.APIKey != "no-key-required" {
		t.Fatalf("key was not cleared for keyless endpoint: %+v, %v", cleared, err)
	}
}

func TestDiscoverGeminiModelsFiltersAndPaginates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gemini/models" || r.URL.Query().Get("pageSize") != "200" ||
			r.Header.Get("X-Goog-Api-Key") != "secret" || r.Header.Get("X-Custom") != "custom" {
			t.Errorf("unexpected Gemini request: %s %#v", r.URL, r.Header)
		}
		switch r.URL.Query().Get("pageToken") {
		case "":
			fmt.Fprint(w, `{"models":[{"name":"models/gemini","displayName":"Gemini","inputTokenLimit":1048576,"supportedGenerationMethods":["generateContent"]},{"name":"models/embedding","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"next"}`)
		case "next":
			fmt.Fprint(w, `{"models":[{"name":"models/second"}]}`)
		default:
			t.Errorf("unexpected page: %s", r.URL)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "discover_gemini"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(ctx, LLMProviderInput{Name: "Gemini", PresetID: "google", BaseURL: server.URL + "/gemini", APIKey: "secret", Headers: map[string]string{"x-custom": "custom"}})
	if err != nil {
		t.Fatal(err)
	}
	models, err := svc.DiscoverModels(ctx, provider.ID)
	if err != nil || len(models) != 2 || models[0].ID != "gemini" || models[0].Name != "Gemini" || models[0].ContextSize != 1048576 || models[0].Thinking == nil || models[1].ID != "second" {
		t.Fatalf("discovered = %+v, %v", models, err)
	}
}

func TestDiscoverAzurePrefersDeploymentsAndFallsBack(t *testing.T) {
	for _, deploymentsSupported := range []bool{true, false} {
		t.Run(fmt.Sprint(deploymentsSupported), func(t *testing.T) {
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.RequestURI())
				if r.Header.Get("Api-Key") != "secret" || r.Header.Get("Authorization") != "" {
					t.Errorf("unexpected Azure headers: %#v", r.Header)
				}
				switch r.URL.Path {
				case "/openai/deployments":
					if deploymentsSupported {
						fmt.Fprint(w, `{"data":[{"id":"deployment"}]}`)
					} else {
						w.WriteHeader(http.StatusNotFound)
					}
				case "/openai/v1/models":
					fmt.Fprint(w, `{"data":[{"id":"model"}]}`)
				default:
					t.Errorf("unexpected path %q", r.URL.Path)
				}
			}))
			defer server.Close()

			ctx := context.Background()
			svc := NewLLMConfigService(repositories.New(repositories.NewSQLiteDBTest(t, "discover_azure")))
			provider, err := svc.CreateProvider(ctx, LLMProviderInput{Name: "Azure", PresetID: "azure", BaseURL: server.URL + "/openai/v1", APIKey: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			models, err := svc.DiscoverModels(ctx, provider.ID)
			wantID := "deployment"
			wantPaths := []string{"/openai/deployments?api-version=2022-12-01"}
			if !deploymentsSupported {
				wantID = "model"
				wantPaths = append(wantPaths, "/openai/v1/models")
			}
			if err != nil || len(models) != 1 || models[0].ID != wantID || !slices.Equal(paths, wantPaths) {
				t.Fatalf("found %+v via %v: %v", models, paths, err)
			}
		})
	}
}

func TestDiscoverPresetCuratedRegionsAndModelPrefix(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprint(w, `{"data":[{"id":"other"},{"id":"cline-pass/remote"},{"id":"cline-pass/glm-5.3","context_length":90000}]}`)
	}))
	defer server.Close()
	ctx := context.Background()
	svc := NewLLMConfigService(repositories.New(repositories.NewSQLiteDBTest(t, "discover_curated")))
	for _, tc := range []struct {
		preset, region, model string
		calls, contextSize    int
	}{
		{"volcengine", "coding", "ark-code-latest", 0, 0},
		{"volcengine", "api", "other", 1, 0},
		{"clinepass", "", "cline-pass/glm-5.3", 2, 90000},
	} {
		p, err := svc.CreateProvider(ctx, LLMProviderInput{Name: tc.preset, PresetID: tc.preset, RegionID: tc.region, BaseURL: server.URL})
		if err != nil {
			t.Fatal(err)
		}
		items, err := svc.DiscoverModels(ctx, p.ID)
		if err != nil || calls != tc.calls || !slices.ContainsFunc(items, func(m DiscoveredModel) bool { return m.ID == tc.model && m.ContextSize == tc.contextSize }) {
			t.Fatalf("%s/%s returned %+v with %d requests: %v", tc.preset, tc.region, items, calls, err)
		}
		if tc.preset == "clinepass" && (slices.ContainsFunc(items, func(m DiscoveredModel) bool { return m.ID == "other" }) ||
			!slices.ContainsFunc(items, func(m DiscoveredModel) bool { return m.ID == "cline-pass/remote" })) {
			t.Fatalf("unexpected ClinePass models: %+v", items)
		}
	}
}

func TestProviderPresetUpdatesHydrateModelsAndKeepSecret(t *testing.T) {
	ctx := context.Background()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "provider_metadata"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(ctx, LLMProviderInput{Name: "Google", PresetID: "google", BaseURL: "https://generativelanguage.googleapis.com/", APIKey: "secret", Headers: map[string]string{" x-route ": "original"}})
	if err != nil {
		t.Fatal(err)
	}
	if provider.Protocol != "gemini" || provider.Icon != "gemini-color" || provider.BaseURL != "https://generativelanguage.googleapis.com/v1beta" || provider.Headers["X-Route"] != "original" {
		t.Fatalf("provider was not normalized: %+v", provider)
	}
	model, err := svc.Create(ctx, LLMConfigInput{ProviderID: provider.ID, Name: "Test", Model: "gemini-test"})
	if err != nil {
		t.Fatal(err)
	}
	update := LLMProviderInput{Name: "Azure", PresetID: "azure", Icon: "azureai-color", BaseURL: "https://my-resource.cognitiveservices.azure.com/openai/deployments/old/chat/completions?api-version=2022-12-01", Headers: map[string]string{"x-route": "updated"}}
	if err := svc.UpdateProvider(ctx, provider.ID, update); err != nil {
		t.Fatal(err)
	}
	newModel, err := repo.GetLLMConfigByID(ctx, model.ID)
	if err != nil || newModel.Provider != "openai" || newModel.ProviderPresetID != "azure" || newModel.ProviderIcon != "azureai-color" ||
		newModel.ProviderHeaders["X-Route"] != "updated" || newModel.APIKey != "secret" || newModel.BaseURL != "https://my-resource.cognitiveservices.azure.com/openai/v1" {
		t.Fatalf("unexpected model after update: %+v, %v", newModel, err)
	}
	items, err := svc.List(ctx)
	if err != nil || len(items) != 1 || items[0].ProviderIcon != newModel.ProviderIcon || items[0].ProviderHeaders["X-Route"] != "updated" {
		t.Fatalf("unexpected list: %+v, %v", items, err)
	}
	update.Headers["x-route"] = "evil\r\nX-Other: nope"
	if err := svc.UpdateProvider(ctx, provider.ID, update); err == nil {
		t.Fatal("accepted header injection")
	}
	item, err := repo.GetLLMProvider(ctx, provider.ID)
	if err != nil || item.Headers["X-Route"] != "updated" {
		t.Fatalf("invalid update changed the provider: %+v, %v", item, err)
	}
}

func TestProviderShorthandAndKeylessAnthropic(t *testing.T) {
	for _, tc := range []struct {
		input   LLMProviderInput
		baseURL string
	}{
		{LLMProviderInput{Name: "Azure", PresetID: "azure", BaseURL: "resource"}, "https://resource.openai.azure.com/openai/v1"},
		{LLMProviderInput{Name: "Ollama", PresetID: "ollama", Protocol: "anthropic"}, "http://localhost:11434"},
		{LLMProviderInput{Name: "Local", Protocol: "anthropic", BaseURL: "http://[::1]:8000"}, "http://[::1]:8000"},
	} {
		provider, err := buildProvider(tc.input)
		if err != nil || provider.BaseURL != tc.baseURL {
			t.Errorf("%s provider = %+v, %v", tc.input.Name, provider, err)
		}
	}
	if _, err := buildProvider(LLMProviderInput{Name: "Anthropic", PresetID: "anthropic"}); err == nil {
		t.Error("accepted missing key for hosted Anthropic provider")
	}
}

func TestDiscoveryAndSavedModelProjectCatalogCapabilities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"glm-5.3"}]}`))
	}))
	defer server.Close()
	repo := repositories.New(repositories.NewSQLiteDBTest(t, "thinking_catalog"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(t.Context(), LLMProviderInput{Name: "Zhipu", PresetID: "zhipu", RegionID: "coding", BaseURL: server.URL, APIKey: "local"})
	if err != nil {
		t.Fatal(err)
	}
	discovered, err := svc.DiscoverModels(t.Context(), provider.ID)
	if err != nil || len(discovered) != 1 || discovered[0].ContextSize <= 0 || discovered[0].Thinking == nil || discovered[0].Thinking.CanDisable {
		t.Fatalf("discovery did not borrow GLM capability/context: %+v, %v", discovered, err)
	}
	// The GLM 5.3 protocol override includes medium alongside the catalog levels.
	wantLevels := []string{"low", "medium", "high", "max"}
	if !slices.Equal(discovered[0].Thinking.Levels, wantLevels) {
		t.Fatalf("discovered thinking levels = %v, want %v", discovered[0].Thinking.Levels, wantLevels)
	}
	created, err := svc.Create(t.Context(), LLMConfigCreateInput{Name: "GLM", ProviderID: provider.ID, Model: "glm-5.3"})
	if err != nil || created.Thinking == nil || created.ProviderRegionID != "coding" {
		t.Fatalf("created=%+v err=%v", created, err)
	}
	listed, err := svc.List(t.Context())
	if err != nil || len(listed) != 1 || listed[0].ProviderRegionID != "coding" || listed[0].Thinking == nil || listed[0].Thinking.CanDisable {
		t.Fatalf("listed=%+v err=%v", listed, err)
	}
	got, err := svc.Get(t.Context(), created.ID)
	if err != nil || got.Thinking == nil || got.ProviderRegionID != "coding" {
		t.Fatalf("get=%+v err=%v", got, err)
	}
	if !slices.Equal(got.Thinking.Levels, wantLevels) {
		t.Fatalf("saved model thinking levels = %v, want %v", got.Thinking.Levels, wantLevels)
	}
}

func TestAnthropicDiscoveryFallsBackOnDualAuthRejectionAndUnversionedModelsPath(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hasKey := r.Header.Get("X-Api-Key") != ""
		hasBearer := r.Header.Get("Authorization") != ""
		seen = append(seen, r.URL.Path+fmt.Sprintf("[k=%v,b=%v]", hasKey, hasBearer))
		if r.URL.Path == "/v1/models" {
			if hasKey && hasBearer {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"x-api-key and Authorization cannot both be present"}}`))
				return
			}
			if hasKey {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"Authorization bearer required"}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Path == "/models" && hasBearer && !hasKey {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-6","display_name":"Claude Sonnet 4.6"}]}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	repo := repositories.New(repositories.NewSQLiteDBTest(t, "anthropic_discovery_fallback"))
	svc := NewLLMConfigService(repo)
	provider, err := svc.CreateProvider(t.Context(), LLMProviderInput{
		Name:     "Relay Anthropic",
		Protocol: "anthropic",
		BaseURL:  server.URL,
		APIKey:   "relay-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	models, err := svc.DiscoverModels(t.Context(), provider.ID)
	if err != nil {
		t.Fatalf("DiscoverModels failed: %v (seen=%v)", err, seen)
	}
	if len(models) != 1 || models[0].ID != "claude-sonnet-4-6" {
		t.Fatalf("discovered models = %+v", models)
	}
	if got := llm.ThinkingRefusals.LearnedAnthropicAuth(llm.ModelRuntimeConfig{ProviderID: provider.ID, Provider: llm.ProviderAnthropic}); got != "bearer" {
		t.Fatalf("learned auth = %q, want bearer", got)
	}
}

func TestGeminiDiscoverySupportsOpenAIListFormatPageSizeFallbackAndBearerRetry(t *testing.T) {
	t.Run("v1-openai-data-envelope", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/models" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gemini-2.5-pro","display_name":"Gemini 2.5 Pro","context_length":1048576}]}`))
		}))
		defer server.Close()
		repo := repositories.New(repositories.NewSQLiteDBTest(t, "gemini_discovery_v1_data"))
		svc := NewLLMConfigService(repo)
		provider, err := svc.CreateProvider(t.Context(), LLMProviderInput{
			Name:     "Magpie Gemini",
			Protocol: "gemini",
			BaseURL:  server.URL + "/v1",
			APIKey:   "magpie-key",
		})
		if err != nil {
			t.Fatal(err)
		}
		models, err := svc.DiscoverModels(t.Context(), provider.ID)
		if err != nil || len(models) != 1 || models[0].ID != "gemini-2.5-pro" || models[0].ContextSize != 1048576 {
			t.Fatalf("DiscoverModels = %+v, err=%v", models, err)
		}
	})

	t.Run("pagesize-and-bearer-fallback", func(t *testing.T) {
		var seen []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.URL.RequestURI()+"[goog="+r.Header.Get("X-Goog-Api-Key")+",auth="+r.Header.Get("Authorization")+"]")
			if r.Header.Get("Authorization") != "Bearer relay-key" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"missing_token"}`))
				return
			}
			if r.URL.Query().Get("pageSize") == "200" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":400,"message":"pageSize must be between 1 and 100"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-3-flash-preview","displayName":"Gemini 3 Flash","supportedGenerationMethods":["generateContent"]}]}`))
		}))
		defer server.Close()
		repo := repositories.New(repositories.NewSQLiteDBTest(t, "gemini_discovery_fallback"))
		svc := NewLLMConfigService(repo)
		provider, err := svc.CreateProvider(t.Context(), LLMProviderInput{
			Name:     "Gemini Relay",
			Protocol: "gemini",
			BaseURL:  server.URL,
			APIKey:   "relay-key",
		})
		if err != nil {
			t.Fatal(err)
		}
		models, err := svc.DiscoverModels(t.Context(), provider.ID)
		if err != nil || len(models) != 1 || models[0].ID != "gemini-3-flash-preview" {
			t.Fatalf("DiscoverModels = %+v, err=%v, seen=%v", models, err, seen)
		}
	})
}

func TestMixedGatewayModelDiscovery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"chat","type":"chat"},{"id":"unknown","type":["text"]},{"id":"other"},{"id":"router","type":"decision"},{"id":"vector","type":"embedding"},{"id":"rank","type":"rerank"}]}`)
	}))
	defer server.Close()
	for _, protocol := range []string{llm.ProviderOpenAI, llm.ProviderDeepSeek, llm.ProviderGemini, llm.ProviderAnthropic} {
		models, err := discoverRemoteModels(t.Context(), llm.ModelRuntimeConfig{BaseURL: server.URL + "/v1", Provider: protocol, APIKey: "test"})
		if err != nil || len(models) != 3 || models[0].ID != "chat" || models[1].ID != "unknown" || models[2].ID != "other" {
			t.Errorf("%s: %+v %v", protocol, models, err)
		}
	}
}
