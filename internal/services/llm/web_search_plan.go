package llm

import (
	"context"
	"slices"
	"strings"
)

const (
	WebSearchAuto              = "auto"
	WebSearchToolOnly          = "tool_only"
	WebSearchOff               = "off"
	WebSearchFunction          = "web_search__search"
	NativeWebSearchUnsupported = "native_web_search_unsupported"
)

// ResolveWebSearchPlan returns the provider that should run search server-side.
func ResolveWebSearchPlan(cfg ModelRuntimeConfig, refusals *RefusalCache) string {
	if cfg.Purpose != "chat" || cfg.WebSearchMode != WebSearchAuto || refusals.Has(cfg, NativeWebSearchUnsupported) {
		return ""
	}
	host := endpointHost(cfg.BaseURL)
	preset := strings.ToLower(strings.TrimSpace(cfg.PresetID))
	// A configured endpoint overrides the preset for route detection.
	usePreset := strings.TrimSpace(cfg.BaseURL) == ""
	deepseek := host == "api.deepseek.com" || usePreset && preset == "deepseek"
	switch NormalizeProviderName(cfg.Provider) {
	case ProviderAnthropic:
		if deepseek {
			return "deepseek"
		}
		if host == "api.anthropic.com" || usePreset && (preset == "" || preset == "anthropic") {
			return "anthropic"
		}
	case ProviderGemini:
		if host == "generativelanguage.googleapis.com" || host == "aiplatform.googleapis.com" ||
			strings.HasSuffix(host, "-aiplatform.googleapis.com") || usePreset && (preset == "" || preset == "google" || preset == "google-vertex") {
			return "google"
		}
	default:
		if deepseek {
			return "deepseek"
		}
		officialDashScope := isDashScope("", host) &&
			(!strings.HasSuffix(host, ".aliyuncs.com") || strings.HasPrefix(host, "dashscope.") || strings.HasPrefix(host, "dashscope-"))
		if officialDashScope || usePreset && isDashScope(preset, "") {
			return "qwen"
		}
	}
	return ""
}

func NativeWebSearchTools(provider string) []map[string]any {
	switch provider {
	case "deepseek":
		return []map[string]any{
			{"type": "deepseek_web_search", "name": "deepseek_web_search"},
			{"type": "deepseek_read_url", "name": "deepseek_read_url"},
		}
	case "anthropic":
		return []map[string]any{{"type": "web_search_20250305", "name": "web_search", "max_uses": 5}}
	}
	return nil
}

// SearchToolDefs selects the local tool for this wire attempt. The full list
// remains available so a rejected native request can retry with the local tool.
func SearchToolDefs(cfg ModelRuntimeConfig, native string, defs []ToolDef) []ToolDef {
	if cfg.WebSearchMode != WebSearchOff && native == "" {
		return defs
	}
	filtered := make([]ToolDef, 0, len(defs))
	for _, def := range defs {
		if def.Name != WebSearchFunction {
			filtered = append(filtered, def)
		}
	}
	return filtered
}

type webSearchFallbackKey struct{}

type webSearchFallback struct {
	index int
	def   ToolDef
}

func WithWebSearchFallback(ctx context.Context, defs []ToolDef) context.Context {
	for i, def := range defs {
		if def.Name == WebSearchFunction {
			return context.WithValue(ctx, webSearchFallbackKey{}, webSearchFallback{index: i, def: def})
		}
	}
	return ctx
}

func WebSearchAttemptDefs(ctx context.Context, cfg ModelRuntimeConfig, native string, defs []ToolDef) []ToolDef {
	if cfg.WebSearchMode == WebSearchAuto && native == "" {
		if fallback, ok := ctx.Value(webSearchFallbackKey{}).(webSearchFallback); ok {
			for _, def := range defs {
				if def.Name == WebSearchFunction {
					return defs
				}
			}
			return slices.Insert(slices.Clone(defs), min(fallback.index, len(defs)), fallback.def)
		}
	}
	return SearchToolDefs(cfg, native, defs)
}

func IsNativeSearchToolName(name string) bool {
	return containsAny(strings.ToLower(name), "deepseek_web_search", "deepseek_read_url") ||
		name == "web_search" || name == "google_search" || name == "web_search_preview"
}
