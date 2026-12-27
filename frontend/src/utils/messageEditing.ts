import type { MessageItem } from '@/api/chat'
import type { AssistantReplyBatch } from '@/utils/replyBatchBuilder'
import { isMessagePlatformSessionId } from './messagePlatformSessions'

export function canEditUserMessage(message: MessageItem, options: {
  sessionId: string
  waiting: boolean
  compactedUntilSeq?: number
  failedUserMessageIds: ReadonlySet<string>
}): boolean {
  const { compactedUntilSeq = 0 } = options
  return message.role === 'user'
    && !!message.id
    && typeof message.seq === 'number'
    && !options.waiting
    && (compactedUntilSeq <= 0 || message.seq > compactedUntilSeq)
    && !isMessagePlatformSessionId(options.sessionId)
    && !isMessagePlatformSessionId(message.sessionId)
    && !options.failedUserMessageIds.has(message.id)
}

export function rollbackMessagesFromUserMessage(
  messages: MessageItem[],
  replyBatches: AssistantReplyBatch[],
  messageId: string,
) {
  const targetIndex = messages.findIndex((item) => item.id === messageId && item.role === 'user')
  if (targetIndex < 0) return null
  const keptMessages = messages.slice(0, targetIndex)
  const keptMessageIds = new Set(keptMessages.map((item) => item.id))
  return {
    messages: keptMessages,
    replyBatches: replyBatches.filter((batch) => keptMessageIds.has(batch.assistantMessageId)),
    removedMessage: messages[targetIndex]!,
  }
}

export function findLatestEditableUserMessageId(messages: MessageItem[], waiting: boolean, failedMessageIds: Set<string>, compactedUntilSeq = 0) {
  if (waiting) return ''
  for (let i = messages.length - 1; i >= 0; i--) {
    const item = messages[i]!
    if (item.role !== 'user') continue
    if (isMessagePlatformSessionId(item.sessionId)) return ''
    if (failedMessageIds.has(item.id)) return ''
    if (typeof item.seq !== 'number') return ''
    if (compactedUntilSeq > 0 && item.seq <= compactedUntilSeq) return ''
    return item.id
  }
  return ''
}

export function applyEditedUserMessage(
  messages: MessageItem[],
  replyBatches: AssistantReplyBatch[],
  messageId: string,
  content: string,
  createdAt?: string,
) {
  const targetIndex = messages.findIndex((item) => item.id === messageId)
  if (targetIndex < 0) {
    return { messages, replyBatches }
  }
  const keptMessages = messages.slice(0, targetIndex + 1)
  const target = keptMessages[targetIndex]!
  keptMessages[targetIndex] = { ...target, content, createdAt: createdAt || target.createdAt }
  const keptMessageIds = new Set(keptMessages.map((item) => item.id))
  return {
    messages: keptMessages,
    replyBatches: replyBatches.filter((batch) => keptMessageIds.has(batch.assistantMessageId)),
  }
}

export interface PersistedUserMessageRef {
  id: string
  seq?: number
  content: string
  createdAt?: string
}

/**
 * Reconciles optimistic client-side user messages (which lack a server `seq`) with
 * persisted server user records so features like editing the latest user message work
 * immediately after a turn completes without switching sessions.
 */
export function reconcilePersistedUserMessages(
  messages: MessageItem[],
  persistedUsers: PersistedUserMessageRef[],
  failedMessageIds: Set<string>,
  onPersisted?: (previousId: string, persistedId: string) => void,
): boolean {
  const optimisticIndices: number[] = []
  const existingPersistedIds = new Set<string>()
  for (let i = 0; i < messages.length; i += 1) {
    const item = messages[i]!
    if (item.role !== 'user' || failedMessageIds.has(item.id)) continue
    if (typeof item.seq === 'number') {
      existingPersistedIds.add(item.id)
    } else {
      optimisticIndices.push(i)
    }
  }
  if (optimisticIndices.length === 0) return false

  const candidates = persistedUsers.filter(
    (entry) => typeof entry.seq === 'number' && entry.id && !existingPersistedIds.has(entry.id),
  )
  if (candidates.length === 0) return false

  let changed = false
  const used = new Set<string>()
  for (const index of optimisticIndices) {
    const current = messages[index]!
    const exactMatch = candidates.find((entry) => !used.has(entry.id) && entry.content === current.content)
    const fallbackMatch = candidates.find((entry) => !used.has(entry.id))
    const matched = exactMatch ?? fallbackMatch
    if (!matched || typeof matched.seq !== 'number') continue
    used.add(matched.id)
    messages[index] = {
      ...current,
      id: matched.id,
      seq: matched.seq,
      createdAt: matched.createdAt || current.createdAt,
    }
    onPersisted?.(current.id, matched.id)
    changed = true
  }
  return changed
}
