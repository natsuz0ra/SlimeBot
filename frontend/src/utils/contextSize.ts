export const CONTEXT_SIZE_MIN = 8_000
export const CONTEXT_SIZE_MAX = 1_000_000
export const CONTEXT_SIZE_DEFAULT = 1_000_000

export function clampContextSize(value: number | string | null | undefined): number {
  const numeric = typeof value === 'string' ? Number(value.replace(/,/g, '').trim()) : Number(value)
  if (!Number.isFinite(numeric) || numeric <= 0) return CONTEXT_SIZE_DEFAULT
  return Math.min(CONTEXT_SIZE_MAX, Math.max(CONTEXT_SIZE_MIN, Math.round(numeric)))
}

function formatDecimalUnit(value: number, divisor: number, suffix: string): string {
  return `${(value / divisor).toFixed(1).replace(/\.0$/, '')}${suffix}`
}

export function formatContextSize(value?: number): string {
  const size = value !== undefined && Number.isFinite(value) && value > 0 ? Math.round(value) : CONTEXT_SIZE_DEFAULT
  if (size % 1_000_000 === 0) return `${size / 1_000_000}M`
  if (size % 1_048_576 === 0) return `${size / 1_048_576}M`
  if (size >= 1_000_000) return formatDecimalUnit(size, 1_000_000, 'M')
  if (size % 1_000 === 0) return `${size / 1_000}K`
  if (size >= 8_192 && size % 1_024 === 0) return `${size / 1_024}K`
  if (size >= 1_000) return formatDecimalUnit(size, 1_000, 'K')
  return String(size)
}

export function formatCompactNumber(value: number): string {
  const count = Number.isFinite(value) ? Math.max(0, Math.round(value)) : 0
  if (count < 1_000) return String(count)
  if (count < 999_950) return formatDecimalUnit(count, 1_000, 'K')
  if (count < 999_950_000) return formatDecimalUnit(count, 1_000_000, 'M')
  return formatDecimalUnit(count, 1_000_000_000, 'B')
}

export function formatContextTokenCount(value: number): string {
  return formatCompactNumber(value)
}

export type ContextUsageTone = 'normal' | 'warning' | 'danger'

export function contextUsageTone(usedPercent: number): ContextUsageTone {
  if (usedPercent >= 90) return 'danger'
  if (usedPercent >= 70) return 'warning'
  return 'normal'
}

export function contextSizeToSlider(value: number): number {
  const clamped = clampContextSize(value)
  const min = Math.log(CONTEXT_SIZE_MIN)
  const max = Math.log(CONTEXT_SIZE_MAX)
  return Math.round(((Math.log(clamped) - min) / (max - min)) * 100)
}

export function sliderToContextSize(value: number | string): number {
  const slider = Math.min(100, Math.max(0, Number(value) || 0))
  const min = Math.log(CONTEXT_SIZE_MIN)
  const max = Math.log(CONTEXT_SIZE_MAX)
  return clampContextSize(Math.exp(min + (slider / 100) * (max - min)))
}
