import type { ReplyTimelineEntry } from '@/types/chat'
import { parseContentMarkers } from '../../../shared/chat-protocol/timeline.js'

export interface ComposerReplyReference {
  kind: 'reply' | 'quote'
  messageId: string
  preview: string
  content: string
}

export function cleanAssistantReply(text: string, timeline?: readonly ReplyTimelineEntry[]): string {
  const reply = timeline?.flatMap(entry => entry.kind === 'text' || entry.kind === 'plan' ? [entry.content.trim()] : [])
    .filter(Boolean).join('\n\n')
  return reply || parseContentMarkers(text).filter(segment => segment.type === 'text')
    .map(segment => segment.content.trim()).join('\n\n')
}

function excerpt(text: string, maxLength: number): string {
  const characters = Array.from(text)
  if (maxLength <= 0) return ''
  if (characters.length <= maxLength) return text
  return characters.slice(0, maxLength - 1).join('').trimEnd() + '…'
}

export function buildReplyPreview(text: string, maxLen = 100): string {
  return excerpt(text.trim().replace(/\s+/g, ' '), maxLen)
}

export function composeMessageWithReference(userText: string, reference: ComposerReplyReference | null): string {
  if (!reference) return userText
  const content = excerpt(reference.content.trim(), reference.kind === 'reply' ? 400 : 2000)
  if (!content) return userText
  const quote = content.split(/\r\n?|\n/).map(line => `> ${line}`).join('\n')
  return `${quote}\n\n${userText}`
}
