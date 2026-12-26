package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/runtime"
	sandboxpolicy "slimebot/internal/sandbox"
	"slimebot/internal/services/llm"
	"strconv"
	"strings"
)

// AppSettings is the settings DTO exposed to the frontend.
type AppSettings struct {
	SubagentMaxDepth                int
	Language                        string
	DefaultModel                    string
	MessagePlatformDefaultModel     string
	MessagePlatformThinkingLevel    string
	MessagePlatformApprovalMode     string
	ScheduledTaskDefaultModel       string
	WebSearchAPIKey                 string
	WebSearchAPIKeys                map[string]string
	WebSearchMode                   string
	WebSearchProvider               string
	WebSearchStatus                 WebSearchStatus
	ProxyURL                        string
	ApprovalMode                    string
	ApprovalAllowRules              []domain.ApprovalAllowRule
	KeyboardShortcuts               map[string]string
	ThinkingLevel                   string
	SandboxMode                     string
	SandboxWritableRoots            []string
	SandboxNetworkEnabled           bool
	SandboxNetworkAllowedDomains    []string
	CLISandboxMode                  string
	CLISandboxWritableRoots         []string
	CLISandboxNetworkEnabled        bool
	CLISandboxNetworkAllowedDomains []string
	MemoryEnabled                   bool
	MemoryUserProfileEnabled        bool
	MemoryCharLimit                 int
	MemoryUserCharLimit             int
	MemoryNudgeInterval             int
	SkillAutoLearning               bool
}

// UpdateSettingsInput is the domain input for partial settings updates.
type UpdateSettingsInput struct {
	SubagentMaxDepth                *int
	Language                        *string
	DefaultModel                    *string
	MessagePlatformDefaultModel     *string
	MessagePlatformThinkingLevel    *string
	MessagePlatformApprovalMode     *string
	ScheduledTaskDefaultModel       *string
	WebSearchAPIKey                 *string
	WebSearchAPIKeys                *map[string]string
	WebSearchMode                   *string
	WebSearchProvider               *string
	ProxyURL                        *string
	ApprovalMode                    *string
	ApprovalAllowRules              *[]domain.ApprovalAllowRule
	KeyboardShortcuts               *map[string]string
	ThinkingLevel                   *string
	SandboxMode                     *string
	SandboxWritableRoots            *[]string
	SandboxNetworkEnabled           *bool
	SandboxNetworkAllowedDomains    *[]string
	CLISandboxMode                  *string
	CLISandboxWritableRoots         *[]string
	CLISandboxNetworkEnabled        *bool
	CLISandboxNetworkAllowedDomains *[]string
	MemoryEnabled                   *bool
	MemoryUserProfileEnabled        *bool
	MemoryCharLimit                 *int
	MemoryUserCharLimit             *int
	MemoryNudgeInterval             *int
	SkillAutoLearning               *bool
}

type SettingsService struct {
	store domain.SettingsStore
}

func NewSettingsService(store domain.SettingsStore) *SettingsService {
	return &SettingsService{store: store}
}

// Get loads settings and fills defaults for a stable API surface.
func (s *SettingsService) Get(ctx context.Context) (*AppSettings, error) {
	language, err := s.store.GetSetting(ctx, constants.SettingLanguage)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(language) == "" {
		language = "zh-CN"
	}
	defaultModel, err := s.store.GetSetting(ctx, constants.SettingDefaultModel)
	if err != nil {
		return nil, err
	}
	messagePlatformDefaultModel, err := s.getValidModelSetting(ctx, constants.SettingMessagePlatformDefaultModel)
	if err != nil {
		return nil, err
	}
	scheduledTaskDefaultModel, err := s.getValidModelSetting(ctx, constants.SettingScheduledTaskDefaultModel)
	if err != nil {
		return nil, err
	}
	messagePlatformThinkingLevel, err := s.store.GetSetting(ctx, constants.SettingMessagePlatformThinkingLevel)
	if err != nil {
		return nil, err
	}
	messagePlatformThinkingLevel = llm.NormalizeThinkingLevel(messagePlatformThinkingLevel)
	if messagePlatformThinkingLevel == "" {
		messagePlatformThinkingLevel = "off"
	}
	messagePlatformApprovalMode, err := s.store.GetSetting(ctx, constants.SettingMessagePlatformApprovalMode)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(messagePlatformApprovalMode) == "" {
		messagePlatformApprovalMode = constants.ApprovalModeStandard
	}
	webSearch, err := LoadWebSearchSettings(ctx, s.store)
	if err != nil {
		return nil, err
	}
	var current llm.ModelRuntimeConfig
	if reader, ok := s.store.(webSearchModelReader); ok && defaultModel != "" {
		if model, lookupErr := reader.GetLLMConfigByID(ctx, defaultModel); lookupErr == nil && model != nil {
			current = llm.ModelRuntimeConfig{PresetID: model.ProviderPresetID, BaseURL: model.BaseURL, APIKey: model.APIKey}
		}
	}
	_, webSearchStatus, err := ResolveWebSearch(ctx, webSearch, current, s.store)
	if err != nil {
		return nil, err
	}
	proxyURL, err := runtime.ReadEnvValue(runtime.ProxyEnvKey)
	if err != nil {
		return nil, err
	}
	approvalMode, err := s.store.GetSetting(ctx, constants.SettingApprovalMode)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(approvalMode) == "" {
		approvalMode = constants.ApprovalModeStandard
	}
	approvalAllowRules, err := s.getApprovalAllowRules(ctx)
	if err != nil {
		return nil, err
	}
	keyboardShortcuts, err := s.getStringMapSetting(ctx, constants.SettingKeyboardShortcuts)
	if err != nil {
		return nil, err
	}
	thinkingLevel, err := s.store.GetSetting(ctx, constants.SettingThinkingLevel)
	if err != nil {
		return nil, err
	}
	thinkingLevel = llm.NormalizeThinkingLevel(thinkingLevel)
	if thinkingLevel == "" {
		thinkingLevel = llm.ThinkingLevelOff
	}
	sandboxMode, err := s.store.GetSetting(ctx, constants.SettingSandboxMode)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(sandboxMode) == "" {
		sandboxMode = string(sandboxpolicy.ModeWorkspaceWrite)
	}
	sandboxWritableRoots, err := s.getStringSliceSetting(ctx, constants.SettingSandboxWritableRoots)
	if err != nil {
		return nil, err
	}
	sandboxNetworkEnabled, err := s.getBoolStringSetting(ctx, constants.SettingSandboxNetworkEnabled, true)
	if err != nil {
		return nil, err
	}
	sandboxNetworkAllowedDomains, err := s.getStringSliceSetting(ctx, constants.SettingSandboxNetworkAllowedDomains)
	if err != nil {
		return nil, err
	}
	cliSandboxMode, err := s.store.GetSetting(ctx, constants.SettingCLISandboxMode)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cliSandboxMode) == "" {
		cliSandboxMode = string(sandboxpolicy.ModeWorkspaceWrite)
	}
	cliSandboxWritableRoots, err := s.getStringSliceSetting(ctx, constants.SettingCLISandboxWritableRoots)
	if err != nil {
		return nil, err
	}
	cliSandboxNetworkEnabled, err := s.getBoolStringSetting(ctx, constants.SettingCLISandboxNetworkEnabled, true)
	if err != nil {
		return nil, err
	}
	cliSandboxNetworkAllowedDomains, err := s.getStringSliceSetting(ctx, constants.SettingCLISandboxNetworkAllowedDomains)
	if err != nil {
		return nil, err
	}
	memoryEnabled, err := s.getBoolStringSetting(ctx, constants.SettingMemoryEnabled, true)
	if err != nil {
		return nil, err
	}
	memoryUserProfileEnabled, err := s.getBoolStringSetting(ctx, constants.SettingMemoryUserProfileEnabled, true)
	if err != nil {
		return nil, err
	}
	memoryCharLimit, err := s.getIntStringSetting(ctx, constants.SettingMemoryCharLimit, 2200, 200, 20000)
	if err != nil {
		return nil, err
	}
	memoryUserCharLimit, err := s.getIntStringSetting(ctx, constants.SettingMemoryUserCharLimit, 1375, 200, 20000)
	if err != nil {
		return nil, err
	}
	memoryNudgeInterval, err := s.getIntStringSetting(ctx, constants.SettingMemoryNudgeInterval, 10, 1, 100)
	if err != nil {
		return nil, err
	}
	skillAutoLearning, err := s.getBoolStringSetting(ctx, constants.SettingSkillAutoLearning, false)
	if err != nil {
		return nil, err
	}
	depth, err := s.getIntStringSetting(ctx, "SUBAGENT_MAX_DEPTH", 2, 0, 4)
	if err != nil {
		return nil, err
	}
	return &AppSettings{SubagentMaxDepth: depth,
		Language:                        language,
		DefaultModel:                    defaultModel,
		MessagePlatformDefaultModel:     messagePlatformDefaultModel,
		MessagePlatformThinkingLevel:    messagePlatformThinkingLevel,
		MessagePlatformApprovalMode:     messagePlatformApprovalMode,
		ScheduledTaskDefaultModel:       scheduledTaskDefaultModel,
		WebSearchAPIKey:                 webSearch.APIKey,
		WebSearchAPIKeys:                webSearch.APIKeys,
		WebSearchMode:                   webSearch.Mode,
		WebSearchProvider:               webSearch.Provider,
		WebSearchStatus:                 webSearchStatus,
		ProxyURL:                        proxyURL,
		ApprovalMode:                    approvalMode,
		ApprovalAllowRules:              approvalAllowRules,
		KeyboardShortcuts:               keyboardShortcuts,
		ThinkingLevel:                   thinkingLevel,
		SandboxMode:                     sandboxMode,
		SandboxWritableRoots:            sandboxWritableRoots,
		SandboxNetworkEnabled:           sandboxNetworkEnabled,
		SandboxNetworkAllowedDomains:    sandboxNetworkAllowedDomains,
		CLISandboxMode:                  cliSandboxMode,
		CLISandboxWritableRoots:         cliSandboxWritableRoots,
		CLISandboxNetworkEnabled:        cliSandboxNetworkEnabled,
		CLISandboxNetworkAllowedDomains: cliSandboxNetworkAllowedDomains,
		MemoryEnabled:                   memoryEnabled,
		MemoryUserProfileEnabled:        memoryUserProfileEnabled,
		MemoryCharLimit:                 memoryCharLimit,
		MemoryUserCharLimit:             memoryUserCharLimit,
		MemoryNudgeInterval:             memoryNudgeInterval,
		SkillAutoLearning:               skillAutoLearning,
	}, nil
}

// Update applies only fields that are explicitly set in the request.
func (s *SettingsService) Update(ctx context.Context, input UpdateSettingsInput) error {
	if err := s.updateWebSearch(ctx, input); err != nil {
		return err
	}
	if input.SubagentMaxDepth != nil {
		if err := validateRange("subagent depth", *input.SubagentMaxDepth, 0, 4); err != nil {
			return err
		}
		if err := s.store.SetSetting(ctx, "SUBAGENT_MAX_DEPTH", strconv.Itoa(*input.SubagentMaxDepth)); err != nil {
			return err
		}
	}
	if input.ProxyURL != nil {
		proxy := strings.TrimSpace(*input.ProxyURL)
		if err := runtime.ValidateProxyURL(proxy); err != nil {
			return fmt.Errorf("%w: %v", apperrors.ErrInvalidInput, err)
		}
		if err := runtime.UpsertEnvValue(runtime.ProxyEnvKey, proxy); err != nil {
			return err
		}
		if err := runtime.SetProxyURL(proxy); err != nil {
			return err
		}
	}
	if input.Language != nil && strings.TrimSpace(*input.Language) != "" {
		if err := s.store.SetSetting(ctx, constants.SettingLanguage, *input.Language); err != nil {
			return err
		}
	}
	if input.DefaultModel != nil && strings.TrimSpace(*input.DefaultModel) != "" {
		if err := s.store.SetSetting(ctx, constants.SettingDefaultModel, *input.DefaultModel); err != nil {
			return err
		}
	}
	if input.MessagePlatformDefaultModel != nil {
		if err := s.store.SetSetting(ctx, constants.SettingMessagePlatformDefaultModel, *input.MessagePlatformDefaultModel); err != nil {
			return err
		}
	}
	if input.ScheduledTaskDefaultModel != nil {
		if err := s.store.SetSetting(ctx, constants.SettingScheduledTaskDefaultModel, strings.TrimSpace(*input.ScheduledTaskDefaultModel)); err != nil {
			return err
		}
	}
	if input.MessagePlatformThinkingLevel != nil {
		thinkingLevel := llm.NormalizeThinkingLevel(*input.MessagePlatformThinkingLevel)
		if thinkingLevel == "" {
			return fmt.Errorf("%w: invalid message platform thinking level", apperrors.ErrInvalidInput)
		}
		if err := s.store.SetSetting(ctx, constants.SettingMessagePlatformThinkingLevel, thinkingLevel); err != nil {
			return err
		}
	}
	if input.MessagePlatformApprovalMode != nil {
		approvalMode := strings.TrimSpace(*input.MessagePlatformApprovalMode)
		if !isValidApprovalMode(approvalMode) {
			return fmt.Errorf("invalid message platform approval mode: %s", approvalMode)
		}
		if err := s.store.SetSetting(ctx, constants.SettingMessagePlatformApprovalMode, approvalMode); err != nil {
			return err
		}
	}
	if input.ApprovalMode != nil && strings.TrimSpace(*input.ApprovalMode) != "" {
		approvalMode := strings.TrimSpace(*input.ApprovalMode)
		if !isValidApprovalMode(approvalMode) {
			return fmt.Errorf("invalid approval mode: %s", approvalMode)
		}
		if err := s.store.SetSetting(ctx, constants.SettingApprovalMode, approvalMode); err != nil {
			return err
		}
	}
	if input.ApprovalAllowRules != nil {
		if err := s.setApprovalAllowRules(ctx, *input.ApprovalAllowRules); err != nil {
			return err
		}
	}
	if input.KeyboardShortcuts != nil {
		if err := s.setStringMapSetting(ctx, constants.SettingKeyboardShortcuts, *input.KeyboardShortcuts); err != nil {
			return err
		}
	}
	if input.ThinkingLevel != nil {
		thinkingLevel := llm.NormalizeThinkingLevel(*input.ThinkingLevel)
		if thinkingLevel == "" {
			return fmt.Errorf("%w: invalid thinking level", apperrors.ErrInvalidInput)
		}
		if err := s.store.SetSetting(ctx, constants.SettingThinkingLevel, thinkingLevel); err != nil {
			return err
		}
	}
	if input.SandboxMode != nil && strings.TrimSpace(*input.SandboxMode) != "" {
		mode := strings.TrimSpace(*input.SandboxMode)
		if !isValidSandboxMode(mode) {
			return fmt.Errorf("invalid sandbox mode: %s", mode)
		}
		if err := s.store.SetSetting(ctx, constants.SettingSandboxMode, mode); err != nil {
			return err
		}
	}
	if input.SandboxWritableRoots != nil {
		if err := s.setStringSliceSetting(ctx, constants.SettingSandboxWritableRoots, *input.SandboxWritableRoots); err != nil {
			return err
		}
	}
	if input.SandboxNetworkEnabled != nil {
		if err := s.store.SetSetting(ctx, constants.SettingSandboxNetworkEnabled, fmt.Sprintf("%t", *input.SandboxNetworkEnabled)); err != nil {
			return err
		}
	}
	if input.SandboxNetworkAllowedDomains != nil {
		if err := s.setStringSliceSetting(ctx, constants.SettingSandboxNetworkAllowedDomains, *input.SandboxNetworkAllowedDomains); err != nil {
			return err
		}
	}
	if input.CLISandboxMode != nil && strings.TrimSpace(*input.CLISandboxMode) != "" {
		mode := strings.TrimSpace(*input.CLISandboxMode)
		if !isValidSandboxMode(mode) {
			return fmt.Errorf("invalid CLI sandbox mode: %s", mode)
		}
		if err := s.store.SetSetting(ctx, constants.SettingCLISandboxMode, mode); err != nil {
			return err
		}
	}
	if input.CLISandboxWritableRoots != nil {
		if err := s.setStringSliceSetting(ctx, constants.SettingCLISandboxWritableRoots, *input.CLISandboxWritableRoots); err != nil {
			return err
		}
	}
	if input.CLISandboxNetworkEnabled != nil {
		if err := s.store.SetSetting(ctx, constants.SettingCLISandboxNetworkEnabled, fmt.Sprintf("%t", *input.CLISandboxNetworkEnabled)); err != nil {
			return err
		}
	}
	if input.CLISandboxNetworkAllowedDomains != nil {
		if err := s.setStringSliceSetting(ctx, constants.SettingCLISandboxNetworkAllowedDomains, *input.CLISandboxNetworkAllowedDomains); err != nil {
			return err
		}
	}
	if input.MemoryEnabled != nil {
		if err := s.store.SetSetting(ctx, constants.SettingMemoryEnabled, fmt.Sprintf("%t", *input.MemoryEnabled)); err != nil {
			return err
		}
	}
	if input.MemoryUserProfileEnabled != nil {
		if err := s.store.SetSetting(ctx, constants.SettingMemoryUserProfileEnabled, fmt.Sprintf("%t", *input.MemoryUserProfileEnabled)); err != nil {
			return err
		}
	}
	if input.MemoryCharLimit != nil {
		if err := validateRange("memory char limit", *input.MemoryCharLimit, 200, 20000); err != nil {
			return err
		}
		if err := s.store.SetSetting(ctx, constants.SettingMemoryCharLimit, strconv.Itoa(*input.MemoryCharLimit)); err != nil {
			return err
		}
	}
	if input.MemoryUserCharLimit != nil {
		if err := validateRange("memory user char limit", *input.MemoryUserCharLimit, 200, 20000); err != nil {
			return err
		}
		if err := s.store.SetSetting(ctx, constants.SettingMemoryUserCharLimit, strconv.Itoa(*input.MemoryUserCharLimit)); err != nil {
			return err
		}
	}
	if input.SkillAutoLearning != nil {
		if err := s.store.SetSetting(ctx, constants.SettingSkillAutoLearning, strconv.FormatBool(*input.SkillAutoLearning)); err != nil {
			return err
		}
	}
	if input.MemoryNudgeInterval != nil {
		if err := validateRange("memory nudge interval", *input.MemoryNudgeInterval, 1, 100); err != nil {
			return err
		}
		if err := s.store.SetSetting(ctx, constants.SettingMemoryNudgeInterval, strconv.Itoa(*input.MemoryNudgeInterval)); err != nil {
			return err
		}
	}
	return nil
}

func isValidApprovalMode(mode string) bool {
	switch strings.TrimSpace(mode) {
	case constants.ApprovalModeStandard, constants.ApprovalModeAutoReview, constants.ApprovalModeAuto:
		return true
	default:
		return false
	}
}

func isValidSandboxMode(mode string) bool {
	switch strings.TrimSpace(mode) {
	case string(sandboxpolicy.ModeReadOnly), string(sandboxpolicy.ModeWorkspaceWrite), string(sandboxpolicy.ModeDangerFullAccess):
		return true
	default:
		return false
	}
}

func (s *SettingsService) getStringMapSetting(ctx context.Context, key string) (map[string]string, error) {
	raw, err := s.store.GetSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return map[string]string{}, nil
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return map[string]string{}, nil
	}
	clean := make(map[string]string, len(values))
	for k, v := range values {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		clean[k] = strings.TrimSpace(v)
	}
	return clean, nil
}

func (s *SettingsService) setStringMapSetting(ctx context.Context, key string, values map[string]string) error {
	clean := make(map[string]string, len(values))
	for k, v := range values {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		clean[k] = strings.TrimSpace(v)
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, key, string(raw))
}

func (s *SettingsService) getApprovalAllowRules(ctx context.Context) ([]domain.ApprovalAllowRule, error) {
	raw, err := s.store.GetSetting(ctx, constants.SettingApprovalAllowRules)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return []domain.ApprovalAllowRule{}, nil
	}
	var rules []domain.ApprovalAllowRule
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return []domain.ApprovalAllowRule{}, nil
	}
	return normalizeApprovalAllowRules(rules), nil
}

func (s *SettingsService) setApprovalAllowRules(ctx context.Context, rules []domain.ApprovalAllowRule) error {
	clean := normalizeApprovalAllowRules(rules)
	raw, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, constants.SettingApprovalAllowRules, string(raw))
}

func normalizeApprovalAllowRules(rules []domain.ApprovalAllowRule) []domain.ApprovalAllowRule {
	clean := make([]domain.ApprovalAllowRule, 0, len(rules))
	seen := map[string]bool{}
	for i, rule := range rules {
		tool := strings.TrimSpace(rule.Tool)
		if tool == "" {
			continue
		}
		pattern := strings.TrimSpace(rule.Pattern)
		workspace := strings.TrimSpace(rule.Workspace)
		id := strings.TrimSpace(rule.ID)
		if id == "" {
			id = fmt.Sprintf("rule-%d", i+1)
		}
		dedupeKey := strings.ToLower(tool) + "\x00" + pattern + "\x00" + workspace
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true
		clean = append(clean, domain.ApprovalAllowRule{
			ID:        id,
			Tool:      tool,
			Pattern:   pattern,
			Workspace: workspace,
			Enabled:   rule.Enabled,
		})
	}
	return clean
}

func (s *SettingsService) getStringSliceSetting(ctx context.Context, key string) ([]string, error) {
	raw, err := s.store.GetSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, fmt.Errorf("invalid %s setting: %w", key, err)
	}
	clean := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			clean = append(clean, trimmed)
		}
	}
	return clean, nil
}

func (s *SettingsService) setStringSliceSetting(ctx context.Context, key string, values []string) error {
	clean := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			clean = append(clean, trimmed)
		}
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, key, string(raw))
}

func (s *SettingsService) getBoolStringSetting(ctx context.Context, key string, fallback bool) (bool, error) {
	raw, err := s.store.GetSetting(ctx, key)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return fallback, nil
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean setting %s: %s", key, raw)
	}
}

func (s *SettingsService) getIntStringSetting(ctx context.Context, key string, fallback int, min int, max int) (int, error) {
	raw, err := s.store.GetSetting(ctx, key)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid integer setting %s: %s", key, raw)
	}
	if err := validateRange(key, value, min, max); err != nil {
		return 0, err
	}
	return value, nil
}

func (s *SettingsService) getValidModelSetting(ctx context.Context, key string) (string, error) {
	value, err := s.store.GetSetting(ctx, key)
	if err != nil {
		return "", err
	}
	if value != "" {
		if models, ok := s.store.(interface {
			GetLLMConfigByID(context.Context, string) (*domain.LLMConfig, error)
		}); ok {
			_, lookupErr := models.GetLLMConfigByID(ctx, value)
			if errors.Is(lookupErr, apperrors.ErrNotFound) {
				if err := s.store.SetSetting(ctx, key, ""); err != nil {
					return "", err
				}
				return "", nil
			} else if lookupErr != nil {
				return "", lookupErr
			}
		}
	}
	return value, nil
}

func validateRange(name string, value int, min int, max int) error {
	if value < min || value > max {
		return fmt.Errorf("%s must be between %d and %d", name, min, max)
	}
	return nil
}
