import assert from 'node:assert/strict'
import test from 'node:test'
import { parseLocalFileLink } from '../src/utils/localFileLink'

test('parses absolute Windows and POSIX file links with optional line ranges', () => {
  assert.deepEqual(parseLocalFileLink('file:///C:/path/to/file.ts#L10-L20'), { path: 'C:/path/to/file.ts', lineStart: 10, lineEnd: 20 })
  assert.deepEqual(parseLocalFileLink('file:///abs/path.go#L42'), { path: '/abs/path.go', lineStart: 42 })
  assert.deepEqual(parseLocalFileLink('G:/gitCode/SlimeBot/foo.ts:42'), { path: 'G:/gitCode/SlimeBot/foo.ts', lineStart: 42 })
  assert.deepEqual(parseLocalFileLink('G:\\gitCode\\SlimeBot\\foo.ts'), { path: 'G:/gitCode/SlimeBot/foo.ts' })
  assert.deepEqual(parseLocalFileLink('/abs/path/file.go:10-20'), { path: '/abs/path/file.go', lineStart: 10, lineEnd: 20 })
})

test('parses workspace-relative file links and escaped filenames', () => {
  assert.deepEqual(parseLocalFileLink('internal/platforms/commands.go:42'), { path: 'internal/platforms/commands.go', lineStart: 42 })
  assert.deepEqual(parseLocalFileLink('frontend/src/App.vue#L10-L20'), { path: 'frontend/src/App.vue', lineStart: 10, lineEnd: 20 })
  assert.deepEqual(parseLocalFileLink('docs/part%20one%23intro.md#l3-5'), { path: 'docs/part one#intro.md', lineStart: 3, lineEnd: 5 })
  assert.deepEqual(parseLocalFileLink('file://localhost/abs/%E6%B5%8B%E8%AF%95.go'), { path: '/abs/测试.go' })
  assert.deepEqual(parseLocalFileLink('README:4'), { path: 'README', lineStart: 4 })
})

test('excludes URL protocols, ordinary anchors and invalid line references', () => {
  for (const href of [
    '', 'https://slimebot.dev/readme.md#L1', 'http://localhost/a', '//host/a.go#L2',
    'mailto:user@example.com', 'tel:12345', 'javascript:42', 'data:image/png;base64,nothing',
    'ftp://host/file.txt', '#L4', '#overview', 'doc.md#overview', 'foo.go?raw=true',
    'main.go:0', 'main.go:20-10', 'main.go#L9007199254740992', 'folder/', 'bad%zz.go',
  ]) {
    assert.equal(parseLocalFileLink(href), undefined, href)
  }
})
