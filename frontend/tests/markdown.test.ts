import assert from 'node:assert/strict'
import test from 'node:test'
import { renderMarkdown } from '../src/utils/markdown'

test('Markdown renders local paths as inspector links without navigable file URLs', () => {
  const fileUri = renderMarkdown('[source](file:///C:/work/src/file.ts#L10-L20)')
  assert.match(fileUri, /<a href="#" class="markdown-file-link" data-local-file-path="C:\/work\/src\/file.ts" data-line-start="10" data-line-end="20" title="C:\/work\/src\/file\.ts:10-20">source<\/a>/)
  assert.doesNotMatch(fileUri, /file:\/\/|target=|rel=/)

  const windows = renderMarkdown('[source](G:\\gitCode\\project files\\dir (old)\\file.ts:42)')
  assert.match(windows, /href="#" class="markdown-file-link" data-local-file-path="G:\/gitCode\/project files\/dir \(old\)\/file\.ts" data-line-start="42"/)
  assert.doesNotMatch(windows, /data-line-end=/)

  const relative = renderMarkdown('[source](frontend/src/App.vue)')
  assert.match(relative, /href="#" class="markdown-file-link" data-local-file-path="frontend\/src\/App\.vue"/)
  assert.doesNotMatch(relative, /data-line-start=/)
})

test('file link attributes escape filenames and external URLs keep their normal behavior', () => {
  const local = renderMarkdown('[source](<file:///project/a%22b%3Cc%3E.go#L2>)')
  assert.match(local, /data-local-file-path="\/project\/a&quot;b&lt;c&gt;\.go"/)

  const web = renderMarkdown('[web](https://example.com/source.go#L2) [anchor](#L2) [script](javascript:alert(1))')
  assert.match(web, /href="https:\/\/example\.com\/source\.go#L2" target="_blank" rel="noopener noreferrer nofollow"/)
  assert.match(web, /href="#L2"/)
  assert.doesNotMatch(web, /markdown-file-link|href="javascript:/)
})

test('Windows link preprocessing leaves examples inside code spans intact', () => {
  const example = '[source](G:\\gitCode\\file.ts)'
  const html = renderMarkdown('\x60' + example + '\x60')
  assert.ok(html.includes('<code>' + example + '</code>'))
  assert.doesNotMatch(html, /markdown-file-link/)
})
