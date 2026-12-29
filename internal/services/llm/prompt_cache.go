package llm

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"slimebot/internal/domain"
)

type PromptCacheScope struct {
	ScopeID, RootScopeID, RouteHash string
	TTL                             string
	IsInteractive, IsMachinePaced   bool
}

type promptCacheScopeKey struct{}

func WithPromptCacheScope(ctx context.Context, scope PromptCacheScope) context.Context {
	return context.WithValue(ctx, promptCacheScopeKey{}, scope)
}

func PromptCacheScopeFromContext(ctx context.Context) PromptCacheScope {
	scope, _ := ctx.Value(promptCacheScopeKey{}).(PromptCacheScope)
	if scope.ScopeID == "" {
		scope.ScopeID = PrivacyScopeFromContext(ctx).SessionID
	}
	return scope
}

type PromptCachePlan struct {
	Key               string
	Explicit          bool
	TTL               string
	ToolResultMarkers bool
}

func dashScopeHost(host string) bool {
	return hostMatches(host, "aliyuncs.com") || hostMatches(host, "qianwenaiapi.com") || hostMatches(host, "qwencloudapi.com")
}

func IsSlotKeyedPromptCache(c ModelRuntimeConfig) bool {
	return endpointHost(c.BaseURL) == "api.x.ai" || c.PresetID == "xai"
}

func ExplicitPromptCache(c ModelRuntimeConfig) (enabled, longTTL bool) {
	host := endpointHost(c.BaseURL)
	model := strings.ToLower(c.Model)
	if c.Provider == ProviderAnthropic {
		if strings.HasPrefix(c.PresetID, "minimax") || strings.Contains(model, "minimax-m3") {
			return false, false
		}
		return true, !dashScopeHost(host) && !strings.Contains(model, "qwen")
	}
	if dashScopeHost(host) {
		return true, false
	}
	if host == "openrouter.ai" || c.PresetID == "openrouter" {
		for _, family := range []string{"claude", "kimi", "moonshot", "qwen"} {
			if strings.Contains(model, family) {
				return true, strings.Contains(model, "claude")
			}
		}
	}
	return false, false
}

func PlanPromptCache(ctx context.Context, c ModelRuntimeConfig, messages []ChatMessage, tools []ToolDef) PromptCachePlan {
	switch c.Purpose {
	case "title", "prompt_suggestion", "compaction", "memory", "skill_learning", "approval_review":
		return PromptCachePlan{}
	}
	scope := PromptCacheScopeFromContext(ctx)
	explicit, longTTL := ExplicitPromptCache(c)
	var plan PromptCachePlan
	if explicit {
		userTurns := 0
		for _, m := range messages {
			if strings.EqualFold(strings.TrimSpace(m.Role), "user") && m.ContextLayer != "runtime_state" &&
				m.SourceKind != "tool_artifact" && m.SourceKind != "background_resume" {
				userTurns++
			}
		}
		plan.Explicit = len(tools) > 0 || userTurns > 1
		if plan.Explicit {
			plan.TTL = "5m"
			host := endpointHost(c.BaseURL)
			plan.ToolResultMarkers = c.Provider == ProviderAnthropic || host == "openrouter.ai"
			if longTTL && scope.TTL == "1h" && scope.IsInteractive && !scope.IsMachinePaced {
				plan.TTL = "1h"
			}
		}
	}
	host := endpointHost(c.BaseURL)
	slotKeyed := IsSlotKeyedPromptCache(c)
	if c.Provider != ProviderAnthropic && scope.ScopeID != "" && (host == "api.openai.com" || domain.IsAzureHost(host) || c.PresetID == "azure" || slotKeyed) {
		id := scope.ScopeID
		if scope.RootScopeID != "" && scope.RootScopeID != id && !slotKeyed {
			root := sha256.Sum256([]byte(scope.RootScopeID))
			id = fmt.Sprintf("sub_%x", root[:12])
		}
		var system []string
		for _, m := range messages {
			if m.ContextLayer != "runtime_state" && systemRole(m.Role) {
				system = append(system, m.Content)
			}
		}
		canonicalTools, _ := json.Marshal(tools)
		hash := sha256.Sum256([]byte(id + "\x00" + strings.Join(system, "\n\n") + "\x00" + string(canonicalTools)))
		plan.Key = fmt.Sprintf("pck_%x", hash[:12])
	}
	return plan
}

// PromptCacheBreakpoints returns a static system marker, a last-system fallback,
// and the two newest stable conversation boundaries in transcript order.
func PromptCacheBreakpoints(messages []ChatMessage, cacheable func(int, ChatMessage) bool) (first, last int, rolling []int) {
	first, last = -1, -1
	tagged := false
	for i, m := range messages {
		if m.ContextLayer == "runtime_state" || !systemRole(m.Role) || !cacheable(i, m) {
			continue
		}
		last = i
		if first < 0 || (!tagged && m.ContextLayer == "system") {
			first = i
			tagged = m.ContextLayer == "system"
		}
	}
	for i := len(messages) - 1; i >= 0 && len(rolling) < 2; i-- {
		m := messages[i]
		if m.ContextLayer == "runtime_state" || systemRole(m.Role) || !cacheable(i, m) {
			continue
		}
		rolling = append([]int{i}, rolling...)
	}
	return first, last, rolling
}

func systemRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "system", "developer":
		return true
	default:
		return false
	}
}

// Downgrade handles validation errors before any stream event has been consumed.
func (p *PromptCachePlan) Downgrade(status int, raw string) bool {
	if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
		return false
	}
	raw = strings.ToLower(raw)
	cacheControl := strings.Contains(raw, "cache_control") || strings.Contains(raw, "cachecontrol")
	cacheTTL := strings.Contains(raw, `"ttl"`) || strings.Contains(raw, " ttl") || strings.Contains(raw, ".ttl")
	if p.Explicit && (cacheControl || cacheTTL) {
		if p.TTL == "1h" {
			p.TTL = "5m"
		} else {
			p.Explicit, p.TTL = false, ""
		}
		return true
	}
	if p.Key != "" && strings.Contains(raw, "prompt_cache_key") {
		p.Key = ""
		return true
	}
	return false
}
