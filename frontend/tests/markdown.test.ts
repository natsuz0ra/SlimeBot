import assert from 'node:assert/strict'
import test from 'node:test'
import { JSDOM } from 'jsdom'
import { hasMarkdownSyntax } from '../src/utils/composerMarkdown'

// Initialize DOMPurify with a real DOM, including its HTML-only profile.
const dom = new JSDOM()
Object.defineProperty(globalThis, 'window', { value: dom.window, configurable: true })
const { renderMarkdown } = await import('../src/utils/markdown')
test.after(() => {
  Reflect.deleteProperty(globalThis, 'window')
  dom.window.close()
})

function rendered(content: string, streaming = false) {
  const element = dom.window.document.createElement('div')
  element.innerHTML = renderMarkdown(content, { streaming })
  return element
}

test('math delimiters preserve TeX, direction, MathML and surrounding Markdown for both message roles', () => {
  for (const [source, mode, tex] of [
    ['$x^2$', 'inline', 'x^2'], ['$ a * b $', 'inline', 'a * b'], ['$2 x + y$', 'inline', '2 x + y'],
    ['\\(\\alpha + 1\\)', 'inline', '\\alpha + 1'],
    ['$$x+y$$', 'display', 'x+y'], ['then $$a$$ and $$b$$', 'display', 'a'],
    ['$$\na = 1 \\\\\n\nb = 2\n$$', 'display', 'a = 1 \\\\\n\nb = 2'],
    ['\\[\\frac{a}{b}\\]', 'display', '\\frac{a}{b}'], ['\\[\nx + y\n\\]', 'display', 'x + y'],
  ]) {
    assert.equal(hasMarkdownSyntax(source), true, source)
    for (const fileReferences of [undefined, 'clickable'] as const) {
      const body = dom.window.document.createElement('div')
      body.innerHTML = renderMarkdown(source, { fileReferences })
      const wrapper = body.querySelector('[data-markdown-math]')
      assert.equal(wrapper?.getAttribute('data-markdown-math'), mode, source)
      assert.equal(wrapper?.getAttribute('data-markdown-copy'), tex, source)
      assert.equal(wrapper?.getAttribute('dir'), 'ltr')
      assert.ok(wrapper?.querySelector('.katex .katex-mathml math'))
    }
  }
})

test('prices, shell variables, escapes, table links and code remain literal', () => {
  for (const value of ['Costs $34.58 and $15.00', '$10 to $20', 'Set $HOME,$PATH and $FOO to $BAR.',
    'echo $HOME $PATH ${VAR}', '$HOME:$PATH', '$HOME$PATH', '\\$x\\$', '$$\\frac{a}{b}', '$$\nx']) {
    assert.equal(hasMarkdownSyntax(value), false, value)
    assert.equal(rendered(value).querySelector('[data-markdown-math]'), null)
  }
  const mixed = rendered('Costs $34.58 and $15.00, then $x^2 \\text{ for } n$. \\$5')
  assert.equal(mixed.querySelectorAll('.katex').length, 1)
  assert.ok(mixed.textContent.includes('Costs $34.58 and $15.00, then '))
  assert.ok(mixed.textContent.trimEnd().endsWith('$5'))
  const code = rendered('\x60$x$\x60\n\n~~~js\nconst s = "$x$"\n~~~\n\n| [a](https://example.com/$x) | \x60$x\x60 | y$ |\n| --- | --- | --- |')
  assert.equal(code.querySelectorAll('.katex').length, 0)
  assert.equal(code.querySelector('code')?.textContent, '$x$')
  assert.ok(code.querySelector('table a'))
})

test('only explicitly closed math fences render during streaming', () => {
  for (const language of ['math', 'latex', 'tex']) {
    const start = '~~~~' + language + '\nx^2'
    for (const tail of ['', '\n', '\n~~~', '\n~~~~extra']) {
      const partial = rendered(start + tail, true)
      assert.ok(partial.querySelector('pre code'), start + tail)
      assert.equal(partial.querySelector('.katex'), null)
    }
    assert.equal(rendered(start + '\n~~~~', true).querySelector('[data-markdown-math="display"]')?.getAttribute('data-markdown-copy'), 'x^2')
  }
  const fence = '\x60\x60\x60'
  assert.ok(rendered('> ' + fence + 'math\n> x^2\n> ' + fence).querySelector('blockquote .katex'))
  assert.equal(rendered('$$\n\\frac{a}{b}', true).textContent.trim(), '$$\n\\frac{a}{b}')
})

test('CJK emphasis cannot change math or code contents', () => {
  const source = '中文**重点**，$a * b$、$x^*$、$甲*乙$ 与 \x60甲*乙\x60'
  const body = rendered(source)
  assert.equal(body.querySelector('strong')?.textContent?.replaceAll('\u200b', ''), '重点')
  assert.equal(body.querySelector('code')?.textContent, '甲*乙')
  assert.deepEqual([...body.querySelectorAll('[data-markdown-math]')].map(el => el.getAttribute('data-markdown-copy')), ['a * b', 'x^*', '甲*乙'])
})

test('authored HTML, spoofed placeholders, TeX links and attribute injection cannot create active content', () => {
  const tex = '\\text{"><img src=x onerror=alert(1)>}'
  const body = rendered('<svg onload="alert(1)"></svg><span id="t3-math-0">fake</span> $' + tex
    + '$ $\\href{javascript:alert(1)}{click}$ $\\includegraphics{https://example.com/x}$ $\\sqrt{x}$')
  assert.equal(body.querySelector('[data-markdown-copy]')?.getAttribute('data-markdown-copy'), tex)
  assert.equal(body.querySelectorAll('[data-markdown-math]').length, 4)
  assert.equal(body.querySelector('img, a, script, [onload], [onerror], #t3-math-0'), null)
  assert.ok(body.querySelector('.katex svg'))
  assert.ok(rendered('$\\frac{$').querySelector('.katex-error'))
})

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

test('space-containing link destinations preserve code and distinguish local paths from URLs', () => {
  const local = renderMarkdown('[guide](./docs/user guide.md#L2) [wrapped](<./docs/other guide.md> "Title")')
  assert.match(local, /data-local-file-path="\.\/docs\/user guide\.md" data-line-start="2"/)
  assert.match(local, /data-local-file-path="\.\/docs\/other guide\.md"/)
  const example = '[guide](./docs/user guide.md)'
  assert.ok(renderMarkdown('\x60' + example + '\x60').includes('<code>' + example + '</code>'))
  assert.doesNotMatch(renderMarkdown('[web](https://example.com/user guide.md)'), /<a [^>]*>web<\/a>/)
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
