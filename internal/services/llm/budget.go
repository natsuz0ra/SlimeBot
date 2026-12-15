package llm

import (
	"errors"
	"fmt"
	"strings"

	"slimebot/internal/constants"
)

// DefaultOutputLimit is the native output limit for APIs that require one.
func DefaultOutputLimit(c ModelRuntimeConfig) int {
	if output := ModelCatalogSpec(c).Output; output > 0 {
		return output
	}
	return 16384
}

// ContextMargins are shared with RequestBudget so a default reserve always
// leaves space below the compaction threshold.
func ContextMargins(window int) (safety, targetGap int) {
	return max(512, window*3/100), max(128, window*3/100)
}

// ResolveRequestConfig is used by both budgeting and wire adapters.
func ResolveRequestConfig(c ModelRuntimeConfig) (ModelRuntimeConfig, error) {
	if c.ContextSize <= 0 {
		c.ContextSize = constants.DefaultContextSize
	}
	defaultOutput := c.MaxOutputTokens <= 0 || c.UnboundedOutput
	if defaultOutput {
		c.UnboundedOutput = true
		c.MaxOutputTokens = max(128, min(DefaultOutputLimit(c), c.ContextSize/4))
	}
	if NormalizeProviderName(c.Provider) == ProviderAnthropic {
		plan := ResolveThinkingPlan(c, &ThinkingRefusals)
		if plan.AnthropicMode == AnthropicThinkingEnabled && plan.BudgetTokens > 0 {
			if defaultOutput {
				c.MaxOutputTokens = max(c.MaxOutputTokens, min(c.ContextSize-1, plan.BudgetTokens+8192))
			}
			c.MaxOutputTokens = max(c.MaxOutputTokens, plan.BudgetTokens+1)
		}
	}
	if c.MaxOutputTokens >= c.ContextSize {
		return c, fmt.Errorf("输出/思考预算 %d 已达到上下文窗口 %d，请调整模型配置", c.MaxOutputTokens, c.ContextSize)
	}
	if defaultOutput {
		safety, gap := ContextMargins(c.ContextSize)
		// Do not squeeze the compaction target down to a single token when
		// a large thinking budget would otherwise consume the entire window.
		available := c.ContextSize - safety - gap
		c.MaxOutputTokens = min(c.MaxOutputTokens, max(1, available-1), max(128, available-c.ContextSize/8))
	}
	return c, nil
}

type ContextWindowError struct{ Err error }

func (e *ContextWindowError) Error() string  { return e.Err.Error() }
func (e *ContextWindowError) Unwrap() error  { return e.Err }
func IsContextWindowExceeded(err error) bool { var e *ContextWindowError; return errors.As(err, &e) }

// ClassifyContextError requires explicit context-window semantics, never a generic 400.
func ClassifyContextError(err error) error {
	if err == nil {
		return nil
	}
	text := strings.ToLower(err.Error())
	for _, code := range []string{"context_length_exceeded", "context_window_exceeded", "maximum context length", "prompt is too long", "exceeds the context window", "input token count exceeds the maximum", "exceeds the maximum number of tokens"} {
		if strings.Contains(text, code) {
			return &ContextWindowError{Err: err}
		}
	}
	return err
}
