import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

import { splitMessageFileReferences } from '../src/utils/messageFileReferences'

test('message text renders simple and quoted file mentions as rich reference segments', () => {
  assert.deepEqual(splitMessageFileReferences('Review @docs/a.txt and @"docs/meeting notes.md" now'), [
    { kind: 'text', text: 'Review ' },
    { kind: 'reference', path: 'docs/a.txt', name: 'a.txt' },
    { kind: 'text', text: ' and ' },
    { kind: 'reference', path: 'docs/meeting notes.md', name: 'meeting notes.md' },
    { kind: 'text', text: ' now' },
  ])
})

test('message references decode Windows paths and preserve surrounding newlines', () => {
  assert.deepEqual(splitMessageFileReferences('before\n@"C:\\\\work\\\\user.cfg"\nafter'), [
    { kind: 'text', text: 'before\n' },
    { kind: 'reference', path: 'C:\\work\\user.cfg', name: 'user.cfg' },
    { kind: 'text', text: '\nafter' },
  ])
})

test('message parser leaves email addresses, bare at signs and ordinary text untouched', () => {
  for (const value of ['name@example.com', 'hello @ world', 'plain text']) {
    assert.deepEqual(splitMessageFileReferences(value), [{ kind: 'text', text: value }])
  }
})

test('sent user messages reuse the rich file-reference presentation without changing copy content', () => {
  const item = readFileSync(new URL('../src/components/chat/ChatMessageItem.vue', import.meta.url), 'utf8')
  const renderer = readFileSync(new URL('../src/components/chat/FileReferenceText.vue', import.meta.url), 'utf8')
  assert.match(item, /<FileReferenceText :content="item\.content" \/>/)
  assert.match(item, /copyTextToClipboard\(props\.item\.content\)/)
  assert.match(renderer, /message-file-token/)
  assert.match(renderer, /data-sb-tooltip/)
  assert.match(renderer, /mdiFileOutline/)
})
