import type { ThinkingCapability, ThinkingLevel } from '../types/settings'

export const THINKING_LEVEL_ORDER = ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'] as const
export const GRADED_THINKING_LEVELS = ['minimal', 'low', 'medium', 'high', 'xhigh', 'max'] as const

const aliases: Record<string, ThinkingLevel> = {
  none: 'off', ultra: 'max', light: 'low', extra_high: 'xhigh', default: 'medium',
}

const labels: Record<ThinkingLevel, string> = {
  off: 'thinkingOff',
  minimal: 'thinkingMinimal',
  low: 'thinkingLow',
  medium: 'thinkingMedium',
  high: 'thinkingHigh',
  xhigh: 'thinkingXHigh',
  max: 'thinkingMax',
}

export function normalizeThinkingLevel(value: string): ThinkingLevel | undefined {
  const level = value.trim().toLowerCase()
  if (!level) return 'off'
  if ((THINKING_LEVEL_ORDER as readonly string[]).includes(level)) return level as ThinkingLevel
  return Object.prototype.hasOwnProperty.call(aliases, level) ? aliases[level] : undefined
}

export function availableThinkingLevels(capability?: ThinkingCapability): readonly ThinkingLevel[] {
  if (!capability) return THINKING_LEVEL_ORDER
  if (capability.mode === 'none' || capability.mode === 'always') return []
  if (capability.mode === 'toggle') return ['off', 'high']
  return capability.levels ?? THINKING_LEVEL_ORDER
}

/**
 * Returns the full user-selectable effort ladder for a model (modeled after Hermes Agent):
 * graded reasoning models always present the full canonical scale (with or without `off`
 * depending on `canDisable`), while wire-level clamping happens cleanly at request time.
 */
export function selectableThinkingLevels(capability?: ThinkingCapability): readonly ThinkingLevel[] {
  if (!capability) return THINKING_LEVEL_ORDER
  if (capability.mode === 'none' || capability.mode === 'always') return []
  if (capability.mode === 'toggle') return ['off', 'high']
  const canDisable = capability.canDisable || Boolean(capability.levels?.includes('off'))
  return canDisable ? THINKING_LEVEL_ORDER : GRADED_THINKING_LEVELS
}

export function fitThinkingLevel(want: string, capability?: ThinkingCapability): ThinkingLevel {
  const desired = normalizeThinkingLevel(want) ?? 'off'
  const supported = availableThinkingLevels(capability)
  if (!supported.length) return 'off'
  if (supported.includes(desired)) return desired

  const target = THINKING_LEVEL_ORDER.indexOf(desired)
  let best = desired
  let bestDistance = Infinity
  for (const level of supported) {
    if (level === 'off') continue
    const rank = THINKING_LEVEL_ORDER.indexOf(level)
    const distance = Math.abs(rank - target)
    if (distance < bestDistance || (distance === bestDistance && rank > THINKING_LEVEL_ORDER.indexOf(best))) {
      best = level
      bestDistance = distance
    }
  }
  return best
}

/**
 * Resolves the active option in the picker without discarding the user's preferred graded
 * level when a model's wire vocabulary is narrower.
 */
export function selectThinkingLevel(want: string, capability?: ThinkingCapability): ThinkingLevel {
  const desired = normalizeThinkingLevel(want) ?? 'off'
  const options = selectableThinkingLevels(capability)
  if (!options.length) return 'off'
  if (options.includes(desired)) return desired
  return fitThinkingLevel(desired, capability)
}

export function buildThinkingOptions(
  capability: ThinkingCapability | undefined,
  t: (key: string, params?: Record<string, unknown>) => string,
) {
  const wireSupported = capability?.mode !== 'toggle' && capability?.levels?.length
    ? availableThinkingLevels(capability)
    : null
  return selectableThinkingLevels(capability).map(value => {
    const baseLabel = t(capability?.mode === 'toggle' && value === 'high' ? 'thinkingOn' : labels[value])
    if (wireSupported && value !== 'off' && !wireSupported.includes(value)) {
      const wireLevel = fitThinkingLevel(value, capability)
      if (wireLevel !== value) {
        const wireLabel = t(labels[wireLevel])
        const formatted = t('thinkingClampedHint', { label: baseLabel, wire: wireLabel })
        return {
          value,
          label: formatted === 'thinkingClampedHint' ? `${baseLabel} (${wireLabel})` : formatted,
        }
      }
    }
    return { value, label: baseLabel }
  })
}

export function fixedThinkingLabel(capability: ThinkingCapability | undefined, t: (key: string) => string) {
  if (capability?.mode === 'none') return t('thinkingUnsupported')
  if (capability?.mode === 'always') return t('thinkingAlwaysOn')
  return ''
}
