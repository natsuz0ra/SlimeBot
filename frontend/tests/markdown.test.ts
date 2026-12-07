import assert from 'node:assert/strict'
import test from 'node:test'
import { renderMarkdown } from '../src/utils/markdown'

test('user Markdown renders file references in prose and leaves code and links intact', () => {
  const code = '@code/example.png 你好** [src](C:\\work\\file.ts)'
  const content = '## Review\n\n**@src/file_name.ts** and @"docs/a < b.md"\n\n'
    + '[link to @service](https://example.com) ' + '\x60@inline/file.ts\x60\n\n'
    + '> \x60\x60\x60text\n> ' + code + '\n> \x60\x60\x60'
  const html = renderMarkdown(content, { codeCopyButton: true, fileReferences: 'clickable' })
  assert.match(html, /<h2>Review<\/h2>/)
  assert.match(html, /<strong><button type="button" data-message-file-path="src\/file_name\.ts"/)
  assert.match(html, /data-message-file-path="docs\/a &lt; b\.md"/)
  assert.match(html, />link to @service<\/a>/)
  assert.match(html, /<code>@inline\/file\.ts<\/code>/)
  assert.ok(html.includes(code))
  assert.match(html, /markdown-code-copy-btn/)
  assert.equal([...html.matchAll(/data-message-file-path=/g)].length, 2)
  const staticHtml = renderMarkdown('**@src/file.ts**', { fileReferences: 'static' })
  assert.match(staticHtml, /<strong><span class="message-file-token"/)
  assert.doesNotMatch(staticHtml, /data-message-file-path/)
})

test('Markdown renders local paths as inspector links without navigable file URLs', () => {
  const fileUri = renderMarkdown('[source](file:///C:/work/src/file.ts#L10-L20)')
  assert.match(fileUri, /<a href="#" class="markdown-file-link" data-local-file-path="C:\/work\/src\/file.ts" data-line-start="10" data-line-end="20" data-sb-tooltip="C:\/work\/src\/file\.ts:10-20">source<\/a>/)
  assert.doesNotMatch(fileUri, /file:\/\/|target=|rel=|title=/)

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

test('automatic links stop at Chinese punctuation without splitting the following sources together', () => {
  const html = renderMarkdown('主要来源：中国天气网（weather.com.cn/weather/101280701.shtml）、中央气象台（nmc.cn）、和风天气（qweather.com）。')

  assert.match(html, /<a href="http:\/\/weather\.com\.cn\/weather\/101280701\.shtml"[^>]*>weather\.com\.cn\/weather\/101280701\.shtml<\/a>）、中央气象台（/)
  assert.match(html, /<a href="http:\/\/nmc\.cn"[^>]*>nmc\.cn<\/a>）、和风天气（/)
  assert.match(html, /<a href="http:\/\/qweather\.com"[^>]*>qweather\.com<\/a>）。/)
  assert.doesNotMatch(html, /%EF%BC%89|%E3%80%81/)

  const explicit = renderMarkdown('https://example.com/path）、下一个（example.org）。')
  assert.match(explicit, /<a href="https:\/\/example\.com\/path"[^>]*>https:\/\/example\.com\/path<\/a>）、下一个（/)
  assert.match(explicit, /<a href="http:\/\/example\.org"[^>]*>example\.org<\/a>）。/)
})

test('automatic links preserve non-punctuation Chinese URL paths', () => {
  const html = renderMarkdown('https://example.com/天气/珠海')
  assert.match(html, /<a href="https:\/\/example\.com\/%E5%A4%A9%E6%B0%94\/%E7%8F%A0%E6%B5%B7"[^>]*>https:\/\/example\.com\/天气\/珠海<\/a>/)
})
