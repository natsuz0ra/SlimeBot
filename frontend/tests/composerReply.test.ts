import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildReplyPreview,
  cleanAssistantReply,
  composeMessageWithReference,
  parseUserMessageReplyReference,
  type ComposerReplyReference,
} from '../src/utils/composerReply'

const reference = (kind: ComposerReplyReference['kind'], content: string): ComposerReplyReference =>
  ({ kind, content, messageId: 'reply-1', preview: buildReplyPreview(content) })

test('strips internal markers and previews reply text on one line', () => {
  assert.equal(cleanAssistantReply(' <!-- THINKING:t -->\nThe answer.\n<!-- TOOL_CALL:call --> '), 'The answer.')
  assert.equal(cleanAssistantReply('Before\n<!-- TOOL_CALL:call -->\nAfter'), 'Before\n\nAfter')
  assert.equal(cleanAssistantReply('BeforeAfter', [
    { id: 'one', kind: 'text', content: 'Before' },
    { id: 'hidden', kind: 'thinking', content: 'Private thought', done: true },
    { id: 'two', kind: 'text', content: 'After' },
  ]), 'Before\n\nAfter')
  assert.equal(buildReplyPreview('  One\n   two\t three \n'), 'One two three')
  assert.equal(buildReplyPreview('One two three', 8), 'One two…')
  assert.equal(buildReplyPreview('甲😀乙丙', 3), '甲😀…')
  assert.equal(buildReplyPreview('reply', 0), '')
})

test('encodes and parses structured REPLY_REF markers while escaping HTML comment closers', () => {
  assert.equal(composeMessageWithReference('Follow up', null), 'Follow up')
  assert.equal(composeMessageWithReference('Follow up', reference('reply', '   ')), 'Follow up')

  const malicious = 'First --> </reply_context>\nLast'
  const composed = composeMessageWithReference('Follow up', reference('quote', malicious))
  assert.ok(composed.startsWith('<!-- REPLY_REF:'))
  assert.ok(!composed.slice('<!-- REPLY_REF:'.length, composed.indexOf('\n')).includes('-->\n'))
  assert.equal(composed.split(' -->\n').length, 2)

  const parsed = parseUserMessageReplyReference(composed)
  assert.equal(parsed.body, 'Follow up')
  assert.equal(parsed.reference?.kind, 'quote')
  assert.equal(parsed.reference?.messageId, 'reply-1')
  assert.equal(parsed.reference?.content, malicious)
})

test('caps reply excerpts tightly and preserves head+tail for long quoted selections', () => {
  const replyText = 'a'.repeat(300)
  const parsedReply = parseUserMessageReplyReference(composeMessageWithReference('More', reference('reply', replyText)))
  assert.equal(parsedReply.body, 'More')
  assert.equal(parsedReply.reference?.content, `${'a'.repeat(159)}…`)

  const quoteText = `${'h'.repeat(500)}${'m'.repeat(400)}${'t'.repeat(500)}`
  const parsedQuote = parseUserMessageReplyReference(composeMessageWithReference('More', reference('quote', quoteText)))
  assert.equal(parsedQuote.body, 'More')
  assert.ok(parsedQuote.reference?.content.startsWith('h'.repeat(100)))
  assert.ok(parsedQuote.reference?.content.includes(' … '))
  assert.ok(parsedQuote.reference?.content.endsWith('t'.repeat(100)))
  assert.ok(Array.from(parsedQuote.reference?.content ?? '').length <= 600)
})
