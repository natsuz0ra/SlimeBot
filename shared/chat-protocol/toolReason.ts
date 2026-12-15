// Keep the explanation shown to users in sync with the approval review request.
export function extractToolReason(params?: Record<string, unknown>): string {
  for (const value of [params?.description, params?.reason]) {
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

// Keep a second, conflicting explanation visible for manual inspection.
export function toolReasonKeys(params?: Record<string, unknown>): string[] {
  const reason = extractToolReason(params)
  if (!reason) return []
  return ['description', 'reason'].filter(key => {
    const value = params?.[key]
    return typeof value === 'string' && (!value.trim() || value.trim() === reason)
  })
}
