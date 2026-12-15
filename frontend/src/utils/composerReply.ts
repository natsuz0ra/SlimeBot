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

const MAX_REPLY_EXCERPT_CHARS = 160
const MAX_QUOTE_EXCERPT_CHARS = 600

function excerpt(text: string, maxLength: number): string {
  const characters = Array.from(text)
  if (maxLength <= 0) return ''
  if (characters.length <= maxLength) return text
  return characters.slice(0, maxLength - 1).join('').trimEnd() + '…'
}

function excerptQuoteSpan(text: string, maxLength: number): string {
  const characters = Array.from(text)
  if (maxLength <= 0) return ''
  if (characters.length <= maxLength) return text
  const marker = ' … '
  const available = maxLength - marker.length
  if (available <= 2) return excerpt(text, maxLength)
  const headLen = Math.ceil(available * 0.65)
  const tailLen = available - headLen
  const head = characters.slice(0, headLen).join('').trimEnd()
  const tail = characters.slice(characters.length - tailLen).join('').trimStart()
  return `${head}${marker}${tail}`
}

export function buildReplyPreview(text: string, maxLen = 100): string {
  return excerpt(text.trim().replace(/\s+/g, ' '), maxLen)
}

export function composeMessageWithReference(userText: string, reference: ComposerReplyReference | null): string {
  if (!reference) return userText
  const trimmed = reference.content.trim()
  const content = reference.kind === 'reply'
    ? excerpt(trimmed.replace(/\s+/g, ' '), MAX_REPLY_EXCERPT_CHARS)
    : excerptQuoteSpan(trimmed, MAX_QUOTE_EXCERPT_CHARS)
  if (!content) return userText
  const quote = content.split(/\r\n?|\n/).map(line => `> ${line}`).join('\n')
  return `${quote}\n\n${userText}`
}
