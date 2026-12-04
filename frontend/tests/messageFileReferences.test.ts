import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

import { splitMessageFileReferences } from '../src/utils/messageFileReferences'

test('message text renders simple and quoted file mentions as rich reference segments', () => {
  assert.deepEqual(splitMessageFileReferences('Review @docs/a.txt and @"docs/meeting notes.md" now'), [
    { kind: 'text', text: 'Review ' },
    { kind: 'reference', path: 'docs/a.txt', name: 'a.txt', raw: '@docs/a.txt' },
    { kind: 'text', text: ' and ' },
    { kind: 'reference', path: 'docs/meeting notes.md', name: 'meeting notes.md', raw: '@"docs/meeting notes.md"' },
    { kind: 'text', text: ' now' },
  ])
})

test('message references decode Windows paths and preserve surrounding newlines', () => {
  assert.deepEqual(splitMessageFileReferences('before\n@"C:\\\\work\\\\user.cfg"\nafter'), [
    { kind: 'text', text: 'before\n' },
    { kind: 'reference', path: 'C:\\work\\user.cfg', name: 'user.cfg', raw: '@"C:\\\\work\\\\user.cfg"' },
    { kind: 'text', text: '\nafter' },
  ])
  const raw = '@"C:\\temp\\new file.md"'
  assert.deepEqual(splitMessageFileReferences(raw), [
    { kind: 'reference', path: 'C:\\temp\\new file.md', name: 'new file.md', raw },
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
  assert.match(item, /<FileReferenceText :content="item\.content" :open-file="openReferencedFile" \/>/)
  assert.match(item, /copyTextToClipboard\(props\.item\.content\)/)
  assert.match(renderer, /message-file-token/)
  assert.match(renderer, /data-sb-tooltip/)
  assert.match(renderer, /mdiFileOutline/)
})

test('sent and composer references open the same workspace file inspector', () => {
  const item = readFileSync(new URL('../src/components/chat/ChatMessageItem.vue', import.meta.url), 'utf8')
  const renderer = readFileSync(new URL('../src/components/chat/FileReferenceText.vue', import.meta.url), 'utf8')
  const composer = readFileSync(new URL('../src/components/chat/ChatComposer.vue', import.meta.url), 'utf8')
  const home = readFileSync(new URL('../src/pages/HomePage.vue', import.meta.url), 'utf8')

  assert.match(item, /typeof props\.item\.seq === 'number' && !ctx\.isFailedUserMessage\(props\.item\.id\) \? ctx\.openWorkspaceFile : undefined/)
  assert.match(renderer, /:is="openFile \? 'button' : 'span'"/)
  assert.match(renderer, /@click="openFile\?\.\(segment\.path\)"/)
  assert.match(composer, /@click="onEditorClick"/)
  assert.match(composer, /if \(path\) emit\('openFile', path\)/)
  assert.match(composer, /function onEditorKeydown\(e: KeyboardEvent\)[\s\S]*?if \(e\.target instanceof Element && e\.target\.closest\('\.composer-file-token'\)\) return/)
  assert.equal([...home.matchAll(/@open-file="openWorkspaceFile"/g)].length, 2)
  assert.match(home, /requestedFile\.value = \{ path: previewPath, lineStart, lineEnd, nonce: \+\+fileRequestNonce, directory \}\s+openInspector\('files'\)/)
})
