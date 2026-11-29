package llm

import (
	"slices"
	"strings"
)

const (
	ThinkingLevelOff     = "off"
	ThinkingLevelMinimal = "minimal"
	ThinkingLevelLow     = "low"
	ThinkingLevelMedium  = "medium"
	ThinkingLevelHigh    = "high"
	ThinkingLevelXHigh   = "xhigh"
	ThinkingLevelMax     = "max"
)

var EffortRank = []string{ThinkingLevelOff, ThinkingLevelMinimal, ThinkingLevelLow, ThinkingLevelMedium, ThinkingLevelHigh, ThinkingLevelXHigh, ThinkingLevelMax}

var EffortAliases = map[string]string{
	"": ThinkingLevelOff, "none": ThinkingLevelOff, "light": ThinkingLevelLow,
	"default": ThinkingLevelMedium, "extra_high": ThinkingLevelXHigh, "ultra": ThinkingLevelMax,
}

func NormalizeThinkingLevel(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if level, ok := EffortAliases[value]; ok {
		return level
	}
	if slices.Contains(EffortRank, value) {
		return value
	}
	return ""
}

// NearestEffort rounds ties toward stronger reasoning. Only an explicit
// request to turn thinking off can select an off option.
func NearestEffort(want string, supported []string) string {
	rank := slices.Index(EffortRank, NormalizeThinkingLevel(want))
	if rank < 0 || len(supported) == 0 {
		return want
	}
	best, bestDistance, bestRank := want, len(EffortRank), -1
	for _, value := range supported {
		candidate := slices.Index(EffortRank, NormalizeThinkingLevel(value))
		if candidate == rank {
			return value
		}
		if candidate <= 0 {
			continue
		}
		distance := max(rank-candidate, candidate-rank)
		if distance < bestDistance || distance == bestDistance && candidate > bestRank {
			best, bestDistance, bestRank = value, distance, candidate
		}
	}
	return best
}

func BudgetForEffort(level string) int {
	switch level {
	case ThinkingLevelMinimal:
		return 1024
	case ThinkingLevelLow:
		return 4096
	case ThinkingLevelMedium:
		return 10000
	case ThinkingLevelHigh:
		return 24000
	case ThinkingLevelXHigh, ThinkingLevelMax:
		return 32000
	default:
		return 0
	}
}
