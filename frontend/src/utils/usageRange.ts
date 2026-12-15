import type { UsageGroup, UsageSummary } from '../api/usage'
import { isMessagePlatformSessionId, platformSessionName } from './messagePlatformSessions'

export const usageTimeRanges = ['today', '7d', '30d'] as const
export type UsageTimeRange = typeof usageTimeRanges[number]
export const defaultUsageTimeRange: UsageTimeRange = 'today'

export interface UsageTimeWindow {
  since: string
  until?: string
}

export function resolveUsageTimeRange(range: UsageTimeRange, now: Date = new Date()): UsageTimeWindow {
  const year = now.getFullYear()
  const month = now.getMonth()
  const day = now.getDate()
  const offsetDays = range === 'today' ? 0 : range === '7d' ? 6 : 29
  const start = new Date(year, month, day - offsetDays, 0, 0, 0, 0)
  return { since: start.toISOString() }
}

export function formatUsageRowLabel(
  group: UsageGroup,
  row: UsageSummary,
  labels: { unclassified: string; telegram: string; translate?: (key: string) => string },
): string {
  if (group === 'session') {
    const id = (row.rootSessionId || row.groupKey || '').trim()
    if (id && isMessagePlatformSessionId(id)) {
      return platformSessionName(id, labels.translate ?? labels.telegram, row.sessionName)
    }
    if (row.sessionName?.trim()) {
      return row.sessionName.trim()
    }
    if (id) {
      return id.length > 14 ? `${id.slice(0, 8)}…` : id
    }
    return labels.unclassified
  }
  if (group === 'model') {
    if (row.model?.trim()) {
      return row.model.trim()
    }
    return row.groupKey?.trim() || labels.unclassified
  }
  return row.workingDirectory?.trim() || labels.unclassified
}

export function canJumpToUsageSession(row: UsageSummary): boolean {
  const id = (row.rootSessionId || '').trim()
  if (!id || !row.sessionExists) return false
  return !row.sessionKind || row.sessionKind === 'chat'
}
