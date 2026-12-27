import type { ReplyTimelineEntry } from '@/types/chat'

export type ContextCompactionState = 'compacting' | 'completed'
export type ReplyCompactionEntry = { id: string; kind: 'context_compaction'; state: ContextCompactionState }

interface ReplyPosition {
  keys: string[]
  occurrence: number
  textLength?: number
}

export interface ContextCompactionActivity {
  id: string
  afterMessageId?: string
  replyPosition?: ReplyPosition
  state: ContextCompactionState
  compactedAt?: string
}

const storageKey = (sessionId: string) => `slimebot:context-compactions:${sessionId}`

export function loadCompletedCompactions(sessionId?: string): ContextCompactionActivity[] {
  if (!sessionId) return []
  try {
    const stored = JSON.parse(window.sessionStorage.getItem(storageKey(sessionId)) || '[]')
    return Array.isArray(stored) ? stored.filter(activity => activity?.state === 'completed' && typeof activity.id === 'string') : []
  } catch {
    return []
  }
}

export function saveCompletedCompactions(sessionId: string | undefined, activities: readonly ContextCompactionActivity[]) {
  if (!sessionId) return
  try {
    const completed = activities.filter(activity => activity.state === 'completed').slice(-100)
    if (completed.length) window.sessionStorage.setItem(storageKey(sessionId), JSON.stringify(completed))
    else window.sessionStorage.removeItem(storageKey(sessionId))
  } catch {
    // The in-memory timeline remains available when session storage is unavailable.
  }
}

function entryKey(entry: ReplyTimelineEntry): string {
  if ('toolCallId' in entry) return `${entry.kind}:${entry.toolCallId}`
  if (entry.kind === 'steering') return `${entry.kind}:${entry.messageId}`
  return entry.kind
}

export function captureReplyPosition(timeline: readonly ReplyTimelineEntry[]): ReplyPosition | undefined {
  const last = timeline[timeline.length - 1]
  if (!last) return undefined
  if (last.kind === 'tool_result') {
    // History groups results with their calls, so parallel completions can change order.
    const keys: string[] = []
    for (let index = timeline.length - 1; index >= 0; index--) {
      const entry = timeline[index]!
      if (entry.kind === 'tool_result') keys.push(entryKey(entry))
      else if (entry.kind !== 'tool_start') break
    }
    return { keys, occurrence: 1 }
  }
  const key = entryKey(last)
  const occurrence = timeline.filter(entry => entryKey(entry) === key).length
  return { keys: [key], occurrence, textLength: last.kind === 'text' ? last.content.length : undefined }
}

export function placeReplyCompactions(timeline: ReplyTimelineEntry[], activities: readonly ContextCompactionActivity[], message: { id: string; persistedId?: string }) {
  const inline = activities.filter(activity => activity.replyPosition &&
    (activity.afterMessageId === message.id || activity.afterMessageId === message.persistedId))
  if (!inline.length) return timeline

  const indices = new Map<string, number[]>()
  timeline.forEach((entry, index) => {
    const key = entryKey(entry)
    const matching = indices.get(key) ?? []
    matching.push(index)
    indices.set(key, matching)
  })
  const activitiesByIndex = new Map<number, ContextCompactionActivity[]>()
  for (const activity of inline) {
    const { keys, occurrence } = activity.replyPosition!
    const index = keys.reduce((last, key) => Math.max(last, indices.get(key)?.[occurrence - 1] ?? -1), -1)
    const matching = activitiesByIndex.get(index) ?? []
    matching.push(activity)
    activitiesByIndex.set(index, matching)
  }

  const rendered: (ReplyTimelineEntry | ReplyCompactionEntry)[] = []
  timeline.forEach((entry, index) => {
    const matching = activitiesByIndex.get(index) ?? []
    let offset = 0
    if (entry.kind !== 'text' || !matching.length) rendered.push(entry)
    for (const activity of matching) {
      if (entry.kind === 'text') {
        const end = Math.max(offset, activity.replyPosition?.textLength ?? entry.content.length)
        if (end > offset) rendered.push({ ...entry, id: offset ? `${entry.id}:${offset}` : entry.id, content: entry.content.slice(offset, end) })
        offset = end
      }
      rendered.push({ id: activity.id, kind: 'context_compaction', state: activity.state })
    }
    if (entry.kind === 'text' && matching.length && offset < entry.content.length) {
      rendered.push({ ...entry, id: `${entry.id}:${offset}`, content: entry.content.slice(offset) })
    }
  })
  // History projection can omit an interrupted step. Keep the notice inside its reply.
  for (const activity of activitiesByIndex.get(-1) ?? []) {
    rendered.push({ id: activity.id, kind: 'context_compaction', state: activity.state })
  }
  return rendered
}
