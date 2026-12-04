import assert from 'node:assert/strict'
import test from 'node:test'
import { findFileMention, formatFileMention, insertFileMention } from '../../shared/chat-protocol/fileMentions.js'

test('file mentions use the token at the caret and leave email addresses alone', () => {
  assert.equal(findFileMention('name@example.com', 12), undefined)
  assert.equal(findFileMention('查看@README', 9)?.query, 'README')
  const draft = 'Compare @old-name with @another'
  assert.deepEqual(findFileMention(draft, 12), { start: 8, end: 17, query: 'old' })
  assert.equal(findFileMention(draft, 22), undefined)
  assert.deepEqual(findFileMention(draft, draft.length), { start: 23, end: 31, query: 'another' })
})

test('formatFileMention shares quoting between picked and dropped paths', () => {
  assert.equal(formatFileMention('docs/README.md'), '@docs/README.md')
  assert.equal(formatFileMention('docs/meeting notes.md'), '@"docs/meeting notes.md"')
  assert.equal(formatFileMention('C:\\work\\notes.md'), '@"C:\\\\work\\\\notes.md"')
})

test('selecting a file quotes whitespace and preserves the rest of the draft', () => {
  const draft = 'Compare @old-name with the report'
  const mention = findFileMention(draft, 12)!
  const result = insertFileMention(draft, mention, 'docs/meeting notes.md')
  assert.equal(result.value, 'Compare @"docs/meeting notes.md" with the report')
  assert.equal(result.value.slice(result.caret), 'with the report')
  assert.equal(findFileMention(result.value, result.caret), undefined)
  const partial = 'Review @"docs/meeting n'
  assert.equal(findFileMention(partial, partial.length)?.query, 'docs/meeting n')
})
