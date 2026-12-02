package llm

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"slimebot/internal/version"

	"github.com/google/uuid"
)

func IsAzureHost(host string) bool {
	for _, suffix := range []string{".openai.azure.com", ".cognitiveservices.azure.com", ".services.ai.azure.com"} {
		if len(host) > len(suffix) && strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func SetAzureOpenAIBase(endpoint *url.URL) {
	endpoint.Scheme = "https"
	endpoint.Path, endpoint.RawPath = "/openai/v1", ""
	endpoint.RawQuery, endpoint.ForceQuery = "", false
}

type ProviderEndpoint struct {
	BaseURL string
	Headers map[string]string
	Azure   bool
}

// ResolveProviderEndpoint shares authentication between discovery and streaming.
// Azure providers saved before v1 support can still have a bare resource URL.
func ResolveProviderEndpoint(cfg ModelRuntimeConfig) ProviderEndpoint {
	target := ProviderEndpoint{BaseURL: cfg.BaseURL, Headers: make(map[string]string, len(cfg.Headers)+2)}
	key := cfg.APIKey
	if key == "no-key-required" {
		key = ""
	}

	switch cfg.Provider {
	case ProviderGemini:
		if key != "" {
			target.Headers["X-Goog-Api-Key"] = key
		}
	case ProviderAnthropic:
		target.Headers["Anthropic-Version"] = "2023-06-01"
		if key != "" {
			switch {
			case anthropicAPIKeyOnly(cfg.PresetID, endpointHost(cfg.BaseURL)) || cfg.AuthHeader == "x-api-key":
				target.Headers["X-Api-Key"] = key
			case cfg.AuthHeader == "bearer":
				target.Headers["Authorization"] = "Bearer " + key
			default:
				target.Headers["X-Api-Key"] = key
				target.Headers["Authorization"] = "Bearer " + key
			}
		}
	default:
		parsed, err := url.Parse(cfg.BaseURL)
		azureHost := err == nil && IsAzureHost(strings.ToLower(parsed.Hostname()))
		target.Azure = cfg.PresetID == "azure" || azureHost
		if azureHost && parsed.Path != "/openai/v1" {
			SetAzureOpenAIBase(parsed)
			target.BaseURL = parsed.String()
		}
		if key != "" {
			if target.Azure {
				target.Headers["Api-Key"] = key
			} else {
				target.Headers["Authorization"] = "Bearer " + key
			}
		}
	}
	for name, value := range cfg.Headers {
		target.Headers[http.CanonicalHeaderKey(name)] = value
	}
	return target
}

const openCodeSessionHeader = "X-Opencode-Session"

// OpenCodeEndpoint returns the official gateway family for a configured base URL.
func OpenCodeEndpoint(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Hostname(), "opencode.ai") {
		return ""
	}
	path := strings.Trim(u.Path, "/") + "/"
	switch {
	case strings.HasPrefix(path, "inference/go/"), strings.HasPrefix(path, "zen/go/"):
		return "go"
	case strings.HasPrefix(path, "zen/"), strings.HasPrefix(path, "inference/"):
		return "zen"
	default:
		return ""
	}
}

// ResolveInferenceEndpoint adds routing information once per logical operation.
// The same local conversation scope already follows main and auxiliary requests.
func ResolveInferenceEndpoint(ctx context.Context, cfg ModelRuntimeConfig) ProviderEndpoint {
	target := ResolveProviderEndpoint(cfg)
	if OpenCodeEndpoint(target.BaseURL) == "" {
		return target
	}
	if strings.TrimSpace(target.Headers[openCodeSessionHeader]) == "" {
		if id := PrivacyScopeFromContext(ctx).SessionID; id != "" {
			hash := sha256.Sum256([]byte("slimebot/opencode/" + id))
			target.Headers[openCodeSessionHeader] = fmt.Sprintf("ses_%x", hash[:16])
		} else {
			target.Headers[openCodeSessionHeader] = "ses_" + uuid.NewString()
		}
	}
	if target.Headers["User-Agent"] == "" {
		target.Headers["User-Agent"] = "SlimeBot/" + version.Info().Version
	}
	return target
}

func (target ProviderEndpoint) ClassifyError(err error) error {
	if err != nil && target.Headers[openCodeSessionHeader] != "" && OpenCodeEndpoint(target.BaseURL) != "" && strings.Contains(err.Error(), "MissingSessionID") {
		return fmt.Errorf("OpenCode rejected the session header. Verify that the proxy forwards x-opencode-session: %w", err)
	}
	return ClassifyContextError(err)
}

func anthropicAPIKeyOnly(presetID, host string) bool {
	return presetID == "bedrock" || presetID == "bedrock-mantle" || presetID == "azure" ||
		host == "anthropic.com" || strings.HasSuffix(host, ".anthropic.com") ||
		(strings.HasPrefix(host, "bedrock-runtime.") && strings.HasSuffix(host, ".amazonaws.com")) ||
		(strings.HasPrefix(host, "bedrock-mantle.") && strings.HasSuffix(host, ".api.aws")) || IsAzureHost(host)
}

func endpointHost(baseURL string) string {
	endpoint, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(endpoint.Hostname())
}
