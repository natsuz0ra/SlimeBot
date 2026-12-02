export function formatCacheHitRate(cacheReads: number, totalInput: number, locale?: string): string {
  if (!Number.isFinite(totalInput) || totalInput <= 0) return '—'
  const ratio = Math.min(1, Math.max(0, cacheReads / totalInput))
  return new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: 1 }).format(ratio)
}
