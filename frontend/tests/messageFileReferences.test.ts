import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

import { getUserMessageImages, splitMessageFileReferences } from '../src/utils/messageFileReferences'

test('user message previews use the session image route or the original remote URL', () => {
  const content = '@"charts/my plot.PNG" @README.md @https://images.example.test/photo?id=1 @ftp://images.example.test/chart.png @file:///tmp/chart.png'
  assert.deepEqual(getUserMessageImages(content, 'session 1').map(({ src }) => src), [
    '/api/sessions/session%201/workspace/image?path=charts%2Fmy%20plot.PNG',
    'https://images.example.test/photo?id=1',
  ])
})

test('user message previews deduplicate resolved sources and stop at eight', () => {
  const content = '@charts\\a.png @charts/a.png ' + Array.from({ length: 9 }, (_, i) => '@chart' + i + '.png').join(' ')
  const images = getUserMessageImages(content, 'session')
  assert.deepEqual(images.map(({ originalSrc }) => originalSrc), [
    'charts/a.png', 'chart0.png', 'chart1.png', 'chart2.png', 'chart3.png', 'chart4.png', 'chart5.png', 'chart6.png',
  ])
})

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
  assert.match(item, /<FileReferenceText v-else :content="userMessage\.body" :open-file="openReferencedFile" \/>/)
  assert.match(item, /copyTextToClipboard\(userMessage\.value\.body\)/)
  assert.match(renderer, /message-file-token/)
  assert.match(renderer, /data-sb-tooltip/)
  assert.match(renderer, /mdiFileOutline/)
})

test('only Markdown prose file references produce image previews', () => {
  const content = '**Chart** @charts/live.png' + '\n\n' + '\x60@charts/inline.png\x60'
    + '\n\n\x60\x60\x60txt\n@charts/example.png\n\x60\x60\x60'
  assert.deepEqual(getUserMessageImages(content, 'session', true).map(image => image.originalSrc), ['charts/live.png'])
})

test('sent and composer references open the same workspace file inspector', () => {
  const item = readFileSync(new URL('../src/components/chat/ChatMessageItem.vue', import.meta.url), 'utf8')
  const renderer = readFileSync(new URL('../src/components/chat/FileReferenceText.vue', import.meta.url), 'utf8')
  const composer = readFileSync(new URL('../src/components/chat/ChatComposer.vue', import.meta.url), 'utf8')
  const home = readFileSync(new URL('../src/pages/HomePage.vue', import.meta.url), 'utf8')

  assert.match(item, /ctx\.openWorkspaceFile\?\.\(path\)/)
  assert.match(item, /typeof props\.item\.seq === 'number' && !ctx\.isFailedUserMessage\(props\.item\.id\) \? handleReferencedFileClick : undefined/)
  assert.match(renderer, /:is="openFile \? 'button' : 'span'"/)
  assert.match(renderer, /@click="openFile\?\.\(segment\.path\)"/)
  assert.match(composer, /onEditorClick\(event\)/)
  assert.match(composer, /if \(path\) emit\('openFile', path\)/)
  assert.match(composer, /function onEditorKeydown\(e: KeyboardEvent\): boolean[\s\S]*?if \(e\.target instanceof Element && e\.target\.closest\('\.composer-file-token'\)\) return false/)
  assert.equal([...home.matchAll(/@open-file="openWorkspaceFile"/g)].length, 2)
  assert.match(home, /requestedFile\.value = \{ path: previewPath, lineStart, lineEnd, nonce: \+\+fileRequestNonce, directory \}\s+openInspector\('files'\)/)
})
