package llm

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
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
	key := strings.TrimSpace(cfg.APIKey)
	if key == NoAPIKey {
		key = ""
	}

	switch cfg.Provider {
	case ProviderGemini:
		if parsed, err := url.Parse(target.BaseURL); err == nil && (parsed.Path == "" || parsed.Path == "/") {
			parsed.Path = "/v1beta"
			target.BaseURL = strings.TrimRight(parsed.String(), "/")
		}
		if key != "" {
			target.Headers["X-Goog-Api-Key"] = key
		}
	case ProviderAnthropic:
		target.Headers["Anthropic-Version"] = "2023-06-01"
		if key != "" {
			switch {
			case anthropicAPIKeyOnly(cfg.PresetID, endpointHost(cfg.BaseURL)) || cfg.AuthHeader == "x-api-key":
				target.Headers["X-Api-Key"] = key
			case cfg.AuthHeader == "bearer" || anthropicBearerOnly(cfg):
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
	if key == "" && openCodeFamily(cfg) == "zen" {
		target.Headers["Authorization"] = "Bearer " + OpenCodeAnonymousKey
	}
	for name, value := range cfg.Headers {
		target.Headers[http.CanonicalHeaderKey(name)] = value
	}
	return target
}

const (
	NoAPIKey             = "no-key-required"
	OpenCodeAnonymousKey = "public"

	openCodeSessionHeader = "X-Opencode-Session"
	sessionAffinityHeader = "X-Session-Affinity"
)

// OpenCodeEndpoint returns the official gateway family for a configured base URL.
func OpenCodeEndpoint(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || !hostMatches(strings.ToLower(u.Hostname()), "opencode.ai") {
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

func openCodeFamily(cfg ModelRuntimeConfig) string {
	if family := OpenCodeEndpoint(cfg.BaseURL); family != "" {
		return family
	}
	switch cfg.PresetID {
	case "opencode-go":
		return "go"
	case "opencode-zen":
		return "zen"
	default:
		return ""
	}
}

// ResolveInferenceEndpoint adds routing information once per logical operation.
// The same local conversation scope already follows main and auxiliary requests.
func ResolveInferenceEndpoint(ctx context.Context, cfg ModelRuntimeConfig) ProviderEndpoint {
	target := ResolveProviderEndpoint(cfg)
	setDefault := func(name, value string) {
		if _, exists := target.Headers[name]; !exists {
			target.Headers[name] = value
		}
	}
	sessionID := PrivacyScopeFromContext(ctx).SessionID
	if openCodeFamily(cfg) != "" {
		id := strings.TrimSpace(target.Headers[openCodeSessionHeader])
		if id == "" {
			if sessionID != "" {
				hash := sha256.Sum256([]byte("slimebot/opencode/" + sessionID))
				id = fmt.Sprintf("ses_%x", hash[:16])
			} else {
				id = "ses_" + uuid.NewString()
			}
		}
		for _, name := range []string{openCodeSessionHeader, "X-Opencode-Session-Id", sessionAffinityHeader, "X-Session-Id"} {
			setDefault(name, id)
		}
		setDefault("User-Agent", "SlimeBot/"+version.Info().Version)
	}
	host := endpointHost(target.BaseURL)
	switch {
	case cfg.PresetID == "kimi-code", cfg.PresetID == "kimi-code-cn",
		(host == "api.kimi.ai" || host == "api.kimi.com") && endpointHasPath(target.BaseURL, "/coding"):
		setDefault("User-Agent", "claude-code/0.1.0")
	}
	if IsSlotKeyedPromptCache(cfg) {
		if slot := PromptCacheScopeFromContext(ctx).ScopeID; slot != "" {
			setDefault("X-Grok-Conv-Id", slot)
		}
	}
	if host == "openrouter.ai" || host == "ai-gateway.vercel.sh" || host == "api.kilo.ai" {
		setDefault("Http-Referer", "https://slimebot.dev")
		setDefault("X-Title", "SlimeBot")
	}
	if host == "api.kilo.ai" && sessionID != "" {
		setDefault(sessionAffinityHeader, sessionID)
	}
	if dashScopeHost(host) {
		setDefault("X-Dashscope-Cachecontrol", "enable")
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

func anthropicBearerOnly(cfg ModelRuntimeConfig) bool {
	switch cfg.PresetID {
	case "minimax", "minimax-cn", "commandcode", "nous", "longcat", "teleai", "aiand":
		return true
	}
	switch endpointHost(cfg.BaseURL) {
	case "api.commandcode.ai", "inference-api.nousresearch.com", "api.longcat.chat", "api-maas.teleai.com.cn", "api.aiand.com":
		return true
	case "api.minimax.io", "api.minimaxi.com":
		return endpointHasPath(cfg.BaseURL, "/anthropic")
	default:
		return false
	}
}

// BothAuthRefused reports whether an HTTP 401 body indicates the upstream
// rejected receiving both x-api-key and Authorization headers together.
func BothAuthRefused(status int, body string) bool {
	if status != http.StatusUnauthorized {
		return false
	}
	lower := strings.ToLower(body)
	if !strings.Contains(lower, "x-api-key") || !strings.Contains(lower, "authorization") {
		return false
	}
	return containsAny(lower,
		"同时", "并存", "共存", "只能使用一个", "只能选择一个", "只能有一个",
		"cannot both", "can't both", "can not both", "cannot be both", "not both",
		"together", "at the same time", "simultaneous", "mutually exclusive",
		"only one of", "only one auth", "only one header",
		"both present", "both be present", "both provided", "both be provided",
	)
}

func hostMatches(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func endpointHasPath(baseURL, prefix string) bool {
	endpoint, err := url.Parse(baseURL)
	return err == nil && (endpoint.Path == prefix || strings.HasPrefix(endpoint.Path, prefix+"/"))
}

func endpointHost(baseURL string) string {
	endpoint, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(endpoint.Hostname())
}

// GeminiBearerFallback supports compatible relays that reject the native header.
// Use a fresh map so an alternate credential never leaks into another request.
func GeminiBearerFallback(headers map[string]string) (map[string]string, bool) {
	key := headers["X-Goog-Api-Key"]
	if _, explicit := headers["Authorization"]; explicit || key == "" {
		return nil, false
	}
	next := maps.Clone(headers)
	delete(next, "X-Goog-Api-Key")
	next["Authorization"] = "Bearer " + key
	return next, true
}
