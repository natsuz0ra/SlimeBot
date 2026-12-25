package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
)

type DiscoveredModel struct {
	ID          string                     `json:"id"`
	Name        string                     `json:"name"`
	ContextSize int                        `json:"contextSize,omitempty"`
	Thinking    *domain.ThinkingCapability `json:"thinking,omitempty"`
}

// DiscoverModels probes the saved endpoint when discovery was requested.
func (s *LLMConfigService) DiscoverModels(ctx context.Context, providerID string) ([]DiscoveredModel, error) {
	provider, err := s.providers.GetLLMProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	baseURL := strings.TrimRight(provider.BaseURL, "/")
	preset := providerPreset(provider.PresetID)
	region := preset.region(provider.RegionID, provider.Protocol, baseURL)
	defaults := region.DefaultModels
	if len(defaults) == 0 && !region.Lists {
		defaults = preset.DefaultModels
	}
	cfg := llm.ModelRuntimeConfig{
		ProviderID: provider.ID, Provider: provider.Protocol, PresetID: provider.PresetID, RegionID: region.ID, BaseURL: baseURL,
		APIKey: provider.APIKey, AuthHeader: provider.AuthHeader, Headers: provider.Headers,
	}
	models := make(map[string]DiscoveredModel)
	if !preset.NoList || region.Lists {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		found, err := discoverRemoteModels(ctx, cfg)
		if err != nil && len(defaults) == 0 {
			return nil, err
		}
		for _, model := range found {
			if strings.HasPrefix(model.ID, preset.ModelPrefix) {
				models[model.ID] = model
			}
		}
	}
	if len(models) == 0 || preset.ModelPrefix != "" {
		for _, id := range defaults {
			if _, found := models[id]; !found {
				models[id] = DiscoveredModel{ID: id, Name: id}
			}
		}
	}
	items := make([]DiscoveredModel, 0, len(models))
	for _, model := range models {
		cfg.Model = model.ID
		model.Thinking = llm.ResolveThinkingCapability(cfg)
		if model.ContextSize <= 0 {
			model.ContextSize = llm.ModelCatalogSpec(cfg).Context
		}
		items = append(items, model)
	}
	sort.Slice(items, func(i, j int) bool {
		left, right := strings.ToLower(items[i].Name), strings.ToLower(items[j].Name)
		if left == right {
			return items[i].ID < items[j].ID
		}
		return left < right
	})
	return items, nil
}

type modelDiscovery struct {
	client  *http.Client
	headers map[string]string
}

type discoveryHTTPError struct {
	status int
	body   string
}

func (e *discoveryHTTPError) Error() string {
	return fmt.Sprintf("model discovery failed: HTTP %d", e.status)
}

func discoverRemoteModels(ctx context.Context, cfg llm.ModelRuntimeConfig) ([]DiscoveredModel, error) {
	if llm.OpenCodeEndpoint(cfg.BaseURL) == "go" {
		cfg.BaseURL = "https://opencode.ai/inference/go/v1"
		cfg.Provider = llm.ProviderOpenAI
	}
	if cfg.Provider == llm.ProviderAnthropic && cfg.AuthHeader == "" {
		if learned := llm.ThinkingRefusals.LearnedAnthropicAuth(cfg); learned != "" {
			cfg.AuthHeader = learned
		}
	}
	models, err := discoverRemoteModelsAttempt(ctx, cfg)
	if err == nil || cfg.Provider != llm.ProviderAnthropic || cfg.AuthHeader != "" {
		return models, err
	}
	var httpErr *discoveryHTTPError
	if !errors.As(err, &httpErr) || !llm.BothAuthRefused(httpErr.status, httpErr.body) {
		return nil, err
	}
	var lastErr error = err
	for _, mode := range []string{"x-api-key", "bearer"} {
		retryCfg := cfg
		retryCfg.AuthHeader = mode
		retryModels, retryErr := discoverRemoteModelsAttempt(ctx, retryCfg)
		if retryErr == nil {
			llm.ThinkingRefusals.RecordAnthropicAuth(cfg, mode)
			return retryModels, nil
		}
		lastErr = retryErr
		var retryHTTPErr *discoveryHTTPError
		if !errors.As(retryErr, &retryHTTPErr) || (retryHTTPErr.status != http.StatusUnauthorized && retryHTTPErr.status != http.StatusForbidden) {
			llm.ThinkingRefusals.RecordAnthropicAuth(cfg, mode)
			return nil, retryErr
		}
	}
	return nil, lastErr
}

func discoverRemoteModelsAttempt(ctx context.Context, cfg llm.ModelRuntimeConfig) ([]DiscoveredModel, error) {
	target := llm.ResolveInferenceEndpoint(ctx, cfg)
	baseURL := target.BaseURL
	d := modelDiscovery{
		client: &http.Client{
			Timeout:       12 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		headers: target.Headers,
	}
	switch cfg.Provider {
	case llm.ProviderAnthropic:
		if !strings.HasSuffix(baseURL, "/v1") {
			models, err := d.compatibleModels(ctx, baseURL+"/v1/models", true)
			if err == nil {
				return models, nil
			}
			var httpErr *discoveryHTTPError
			if errors.As(err, &httpErr) && httpErr.status == http.StatusNotFound {
				return d.compatibleModels(ctx, baseURL+"/models", true)
			}
			return nil, err
		}
	case llm.ProviderGemini:
		models, err := d.geminiModels(ctx, baseURL+"/models")
		if err == nil && len(models) > 0 {
			return models, nil
		}
		var httpErr *discoveryHTTPError
		if strings.HasSuffix(baseURL, "/v1") && (err == nil || (errors.As(err, &httpErr) && httpErr.status == http.StatusNotFound)) {
			if betaModels, betaErr := d.geminiModels(ctx, strings.TrimSuffix(baseURL, "/v1")+"/v1beta/models"); betaErr == nil && len(betaModels) > 0 {
				return betaModels, nil
			} else if err != nil {
				return nil, betaErr
			}
		}
		return models, err
	default:
		if target.Azure {
			deployments := strings.TrimSuffix(baseURL, "/v1") + "/deployments?api-version=2022-12-01"
			if models, err := d.compatibleModels(ctx, deployments, false); err == nil && len(models) > 0 {
				return models, nil
			}
		}
	}
	return d.compatibleModels(ctx, baseURL+"/models", cfg.Provider == llm.ProviderAnthropic)
}

func (d modelDiscovery) get(ctx context.Context, endpoint string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("invalid model discovery URL: %w", err)
	}
	for name, value := range d.headers {
		req.Header.Set(name, value)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("model discovery request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return &discoveryHTTPError{status: resp.StatusCode, body: string(body)}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(result); err != nil {
		return fmt.Errorf("invalid model list response: %w", err)
	}
	return nil
}

func (d modelDiscovery) compatibleModels(ctx context.Context, endpoint string, paginated bool) ([]DiscoveredModel, error) {
	var models []DiscoveredModel
	query := url.Values{"limit": {"200"}}
	for page := 0; page < 10 && len(models) < 2000; page++ {
		requestURL := endpoint
		if paginated {
			requestURL += "?" + query.Encode()
		}
		var result struct {
			Data []struct {
				ID             string          `json:"id"`
				DisplayName    string          `json:"display_name"`
				MaxInputTokens json.RawMessage `json:"max_input_tokens"`
				ContextLength  json.RawMessage `json:"context_length"`
				ContextWindow  json.RawMessage `json:"context_window"`
				MaxModelLen    json.RawMessage `json:"max_model_len"`
				Metadata       json.RawMessage `json:"metadata"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := d.get(ctx, requestURL, &result); err != nil {
			return nil, err
		}
		for _, model := range result.Data {
			id := strings.TrimSpace(model.ID)
			if id == "" {
				continue
			}
			name := strings.TrimSpace(model.DisplayName)
			if name == "" {
				name = id
			}
			var metadata map[string]json.RawMessage
			_ = json.Unmarshal(model.Metadata, &metadata)
			size := firstContextSize(model.MaxInputTokens, model.ContextLength, model.ContextWindow, model.MaxModelLen, metadata["context_length"], metadata["context_window"])
			models = append(models, DiscoveredModel{ID: id, Name: name, ContextSize: size})
		}
		if !paginated || !result.HasMore || result.LastID == "" {
			break
		}
		query.Set("after_id", result.LastID)
	}
	return models, nil
}

func (d modelDiscovery) geminiModels(ctx context.Context, endpoint string) ([]DiscoveredModel, error) {
	var models []DiscoveredModel
	pageSize := 200
	nextToken := ""
	active := d
	bearerRetried := false
	for page := 0; page < 10 && len(models) < 2000; page++ {
		var result struct {
			Models []struct {
				Name            string   `json:"name"`
				DisplayName     string   `json:"displayName"`
				InputTokenLimit int      `json:"inputTokenLimit"`
				Methods         []string `json:"supportedGenerationMethods"`
			} `json:"models"`
			Data []struct {
				ID             string          `json:"id"`
				DisplayName    string          `json:"display_name"`
				MaxInputTokens json.RawMessage `json:"max_input_tokens"`
				ContextLength  json.RawMessage `json:"context_length"`
				ContextWindow  json.RawMessage `json:"context_window"`
				MaxModelLen    json.RawMessage `json:"max_model_len"`
				Metadata       json.RawMessage `json:"metadata"`
			} `json:"data"`
			NextPageToken string `json:"nextPageToken"`
		}
		for {
			query := url.Values{}
			if pageSize > 0 {
				query.Set("pageSize", strconv.Itoa(pageSize))
			}
			if nextToken != "" {
				query.Set("pageToken", nextToken)
			}
			requestURL := endpoint
			if len(query) > 0 {
				requestURL += "?" + query.Encode()
			}
			err := active.get(ctx, requestURL, &result)
			if err == nil {
				break
			}
			var httpErr *discoveryHTTPError
			if errors.As(err, &httpErr) {
				if httpErr.status == http.StatusUnauthorized && !bearerRetried && active.headers["X-Goog-Api-Key"] != "" && active.headers["Authorization"] == "" {
					bearerRetried = true
					headers := make(map[string]string, len(active.headers))
					for k, v := range active.headers {
						if k != "X-Goog-Api-Key" {
							headers[k] = v
						}
					}
					headers["Authorization"] = "Bearer " + active.headers["X-Goog-Api-Key"]
					active.headers = headers
					continue
				}
				if (httpErr.status == http.StatusBadRequest || httpErr.status == http.StatusUnprocessableEntity) && pageSize > 0 {
					lower := strings.ToLower(httpErr.body)
					if lower == "" || strings.Contains(lower, "page") || strings.Contains(lower, "size") || strings.Contains(lower, "limit") {
						if pageSize > 100 {
							pageSize = 100
						} else {
							pageSize = 0
						}
						continue
					}
				}
			}
			return nil, err
		}
		if len(result.Models) > 0 {
			for _, model := range result.Models {
				id := strings.TrimPrefix(model.Name, "models/")
				if id == "" || (model.Methods != nil && !slices.Contains(model.Methods, "generateContent")) {
					continue
				}
				name := model.DisplayName
				if name == "" {
					name = id
				}
				models = append(models, DiscoveredModel{ID: id, Name: name, ContextSize: model.InputTokenLimit})
			}
		} else {
			for _, model := range result.Data {
				id := strings.TrimSpace(model.ID)
				if id == "" {
					continue
				}
				name := strings.TrimSpace(model.DisplayName)
				if name == "" {
					name = id
				}
				var metadata map[string]json.RawMessage
				_ = json.Unmarshal(model.Metadata, &metadata)
				size := firstContextSize(model.MaxInputTokens, model.ContextLength, model.ContextWindow, model.MaxModelLen, metadata["context_length"], metadata["context_window"])
				models = append(models, DiscoveredModel{ID: id, Name: name, ContextSize: size})
			}
		}
		if result.NextPageToken == "" {
			break
		}
		nextToken = result.NextPageToken
	}
	return models, nil
}

func firstContextSize(values ...json.RawMessage) int {
	for _, value := range values {
		if len(value) == 0 {
			continue
		}
		var number json.Number
		if err := json.Unmarshal(value, &number); err == nil {
			if size, err := strconv.Atoi(number.String()); err == nil && size > 0 {
				return size
			}
		}
		var stringValue string
		if err := json.Unmarshal(value, &stringValue); err == nil {
			if size, err := strconv.Atoi(stringValue); err == nil && size > 0 {
				return size
			}
		}
	}
	return 0
}
