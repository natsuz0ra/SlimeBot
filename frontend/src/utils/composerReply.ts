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
const replyReferenceMarker = /^<!-- REPLY_REF:([^\r\n]*?) -->(?:\r?\n|$)/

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
  const normalized = reference && normalizeReference(reference)
  if (!normalized) return userText
  const json = JSON.stringify(normalized).replace(/</g, '\\u003c').replace(/>/g, '\\u003e')
  return `<!-- REPLY_REF:${json} -->\n${userText}`
}

function normalizeReference(reference: ComposerReplyReference): ComposerReplyReference | null {
  if (!reference.messageId.trim()) return null
  const trimmed = reference.content.trim()
  const content = reference.kind === 'reply'
    ? excerpt(trimmed.replace(/\s+/g, ' '), MAX_REPLY_EXCERPT_CHARS)
    : excerptQuoteSpan(trimmed, MAX_QUOTE_EXCERPT_CHARS)
  if (!content) return null
  return {
    kind: reference.kind,
    messageId: reference.messageId,
    preview: buildReplyPreview(reference.preview) || buildReplyPreview(content),
    content,
  }
}

export function parseUserMessageReplyReference(content: string): { reference: ComposerReplyReference | null; body: string } {
  const match = replyReferenceMarker.exec(content)
  const plain = { reference: null, body: content }
  if (!match || match[1]!.includes('-->')) return plain
  try {
    const value = JSON.parse(match[1]!) as Partial<ComposerReplyReference> | null
    if (!value || (value.kind !== 'reply' && value.kind !== 'quote')
      || typeof value.messageId !== 'string' || typeof value.preview !== 'string' || typeof value.content !== 'string') return plain
    const reference = normalizeReference(value as ComposerReplyReference)
    return reference ? { reference, body: content.slice(match[0].length) } : plain
  } catch {
    return plain
  }
}
