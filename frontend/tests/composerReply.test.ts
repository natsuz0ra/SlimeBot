import assert from 'node:assert/strict'
import test from 'node:test'
import { buildReplyPreview, cleanAssistantReply, composeMessageWithReference, type ComposerReplyReference } from '../src/utils/composerReply'

const reference = (kind: ComposerReplyReference['kind'], content: string): ComposerReplyReference =>
  ({ kind, content, messageId: 'reply', preview: buildReplyPreview(content) })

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

test('formats each reference line as a Markdown blockquote before the unchanged user input', () => {
  assert.equal(composeMessageWithReference('Follow up', null), 'Follow up')
  assert.equal(composeMessageWithReference('Follow up', reference('quote', '  First\r\n\r\n> Detail\nLast  ')),
    '> First\n> \n> > Detail\n> Last\n\nFollow up')
  assert.equal(composeMessageWithReference('Follow up', reference('reply', '   ')), 'Follow up')
})

test('caps reply excerpts tightly and preserves head+tail for long quoted selections', () => {
  const replyText = 'a'.repeat(300)
  assert.equal(composeMessageWithReference('More', reference('reply', replyText)), `> ${'a'.repeat(159)}…\n\nMore`)
  const quoteText = `${'h'.repeat(500)}${'m'.repeat(400)}${'t'.repeat(500)}`
  const composed = composeMessageWithReference('More', reference('quote', quoteText))
  assert.ok(composed.startsWith(`> ${'h'.repeat(100)}`))
  assert.ok(composed.includes(' … '))
  assert.ok(composed.endsWith(`${'t'.repeat(100)}\n\nMore`))
  assert.ok(Array.from(composed).length <= 615)
})
