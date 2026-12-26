package controller

import (
	"net/http"

	"slimebot/internal/domain"
	settingssvc "slimebot/internal/services/settings"
)

// GetSettings returns global settings with service-layer defaults.
func (h *HTTPController) GetSettings(c WebContext) {
	settings, err := h.settings.Get(c.Request().Context())
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, map[string]any{
		"subagentMaxDepth":                settings.SubagentMaxDepth,
		"language":                        settings.Language,
		"defaultModel":                    settings.DefaultModel,
		"messagePlatformDefaultModel":     settings.MessagePlatformDefaultModel,
		"messagePlatformThinkingLevel":    settings.MessagePlatformThinkingLevel,
		"messagePlatformApprovalMode":     settings.MessagePlatformApprovalMode,
		"scheduledTaskDefaultModel":       settings.ScheduledTaskDefaultModel,
		"webSearchApiKey":                 settings.WebSearchAPIKey,
		"webSearchApiKeys":                settings.WebSearchAPIKeys,
		"webSearchMode":                   settings.WebSearchMode,
		"webSearchProvider":               settings.WebSearchProvider,
		"webSearchStatus":                 settings.WebSearchStatus,
		"proxyUrl":                        settings.ProxyURL,
		"approvalMode":                    settings.ApprovalMode,
		"approvalAllowRules":              settings.ApprovalAllowRules,
		"keyboardShortcuts":               settings.KeyboardShortcuts,
		"thinkingLevel":                   settings.ThinkingLevel,
		"sandboxMode":                     settings.SandboxMode,
		"sandboxWritableRoots":            settings.SandboxWritableRoots,
		"sandboxNetworkEnabled":           settings.SandboxNetworkEnabled,
		"sandboxNetworkAllowedDomains":    settings.SandboxNetworkAllowedDomains,
		"cliSandboxMode":                  settings.CLISandboxMode,
		"cliSandboxWritableRoots":         settings.CLISandboxWritableRoots,
		"cliSandboxNetworkEnabled":        settings.CLISandboxNetworkEnabled,
		"cliSandboxNetworkAllowedDomains": settings.CLISandboxNetworkAllowedDomains,
		"memoryEnabled":                   settings.MemoryEnabled,
		"memoryUserProfileEnabled":        settings.MemoryUserProfileEnabled,
		"memoryCharLimit":                 settings.MemoryCharLimit,
		"memoryUserCharLimit":             settings.MemoryUserCharLimit,
		"memoryNudgeInterval":             settings.MemoryNudgeInterval,
		"skillAutoLearning":               settings.SkillAutoLearning,
	})
}

// UpdateSettings patches global settings by field.
func (h *HTTPController) UpdateSettings(c WebContext) {
	var req struct {
		SubagentMaxDepth                *int                        `json:"subagentMaxDepth"`
		Language                        *string                     `json:"language"`
		DefaultModel                    *string                     `json:"defaultModel"`
		MessagePlatformDefaultModel     *string                     `json:"messagePlatformDefaultModel"`
		MessagePlatformThinkingLevel    *string                     `json:"messagePlatformThinkingLevel"`
		MessagePlatformApprovalMode     *string                     `json:"messagePlatformApprovalMode"`
		ScheduledTaskDefaultModel       *string                     `json:"scheduledTaskDefaultModel"`
		WebSearchAPIKey                 *string                     `json:"webSearchApiKey"`
		WebSearchAPIKeys                *map[string]string          `json:"webSearchApiKeys"`
		WebSearchMode                   *string                     `json:"webSearchMode"`
		WebSearchProvider               *string                     `json:"webSearchProvider"`
		ProxyURL                        *string                     `json:"proxyUrl"`
		ApprovalMode                    *string                     `json:"approvalMode"`
		ApprovalAllowRules              *[]domain.ApprovalAllowRule `json:"approvalAllowRules"`
		KeyboardShortcuts               *map[string]string          `json:"keyboardShortcuts"`
		ThinkingLevel                   *string                     `json:"thinkingLevel"`
		SandboxMode                     *string                     `json:"sandboxMode"`
		SandboxWritableRoots            *[]string                   `json:"sandboxWritableRoots"`
		SandboxNetworkEnabled           *bool                       `json:"sandboxNetworkEnabled"`
		SandboxNetworkAllowedDomains    *[]string                   `json:"sandboxNetworkAllowedDomains"`
		CLISandboxMode                  *string                     `json:"cliSandboxMode"`
		CLISandboxWritableRoots         *[]string                   `json:"cliSandboxWritableRoots"`
		CLISandboxNetworkEnabled        *bool                       `json:"cliSandboxNetworkEnabled"`
		CLISandboxNetworkAllowedDomains *[]string                   `json:"cliSandboxNetworkAllowedDomains"`
		MemoryEnabled                   *bool                       `json:"memoryEnabled"`
		MemoryUserProfileEnabled        *bool                       `json:"memoryUserProfileEnabled"`
		MemoryCharLimit                 *int                        `json:"memoryCharLimit"`
		MemoryUserCharLimit             *int                        `json:"memoryUserCharLimit"`
		MemoryNudgeInterval             *int                        `json:"memoryNudgeInterval"`
		SkillAutoLearning               *bool                       `json:"skillAutoLearning"`
	}
	if !bindJSONOrBadRequest(c, &req, "Invalid request payload format.") {
		return
	}
	err := h.settings.Update(c.Request().Context(), settingssvc.UpdateSettingsInput{SubagentMaxDepth: req.SubagentMaxDepth,
		Language:                        req.Language,
		DefaultModel:                    req.DefaultModel,
		MessagePlatformDefaultModel:     req.MessagePlatformDefaultModel,
		MessagePlatformThinkingLevel:    req.MessagePlatformThinkingLevel,
		MessagePlatformApprovalMode:     req.MessagePlatformApprovalMode,
		ScheduledTaskDefaultModel:       req.ScheduledTaskDefaultModel,
		WebSearchAPIKey:                 req.WebSearchAPIKey,
		WebSearchAPIKeys:                req.WebSearchAPIKeys,
		WebSearchMode:                   req.WebSearchMode,
		WebSearchProvider:               req.WebSearchProvider,
		ProxyURL:                        req.ProxyURL,
		ApprovalMode:                    req.ApprovalMode,
		ApprovalAllowRules:              req.ApprovalAllowRules,
		KeyboardShortcuts:               req.KeyboardShortcuts,
		ThinkingLevel:                   req.ThinkingLevel,
		SandboxMode:                     req.SandboxMode,
		SandboxWritableRoots:            req.SandboxWritableRoots,
		SandboxNetworkEnabled:           req.SandboxNetworkEnabled,
		SandboxNetworkAllowedDomains:    req.SandboxNetworkAllowedDomains,
		CLISandboxMode:                  req.CLISandboxMode,
		CLISandboxWritableRoots:         req.CLISandboxWritableRoots,
		CLISandboxNetworkEnabled:        req.CLISandboxNetworkEnabled,
		CLISandboxNetworkAllowedDomains: req.CLISandboxNetworkAllowedDomains,
		MemoryEnabled:                   req.MemoryEnabled,
		MemoryUserProfileEnabled:        req.MemoryUserProfileEnabled,
		MemoryCharLimit:                 req.MemoryCharLimit,
		MemoryUserCharLimit:             req.MemoryUserCharLimit,
		MemoryNudgeInterval:             req.MemoryNudgeInterval,
		SkillAutoLearning:               req.SkillAutoLearning,
	})
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// TestProxyConnection diagnoses a draft proxy without persisting it.
func (h *HTTPController) TestProxyConnection(c WebContext) {
	var req struct {
		ProxyURL string `json:"proxyUrl"`
	}
	if !bindJSONOrBadRequest(c, &req, "Invalid request payload format.") {
		return
	}
	result, err := h.settings.TestProxy(c.Request().Context(), req.ProxyURL)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
