import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import { getAssistantMessageImages, renderMarkdown, resolveMarkdownImageSrc } from '../src/utils/markdown'

test('assistant message previews use bare paths and preserve the original HTTP URL', () => {
  const markdown = 'See C:\\temp\\chart.PNG, ./out/diagram.webp and https://img.test/chart.jpg?size=2#detail。'
  assert.deepEqual(getAssistantMessageImages([markdown], 'session').map(({ src }) => src), [
    '/api/sessions/session/workspace/image?path=C%3A%2Ftemp%2Fchart.PNG',
    '/api/sessions/session/workspace/image?path=.%2Fout%2Fdiagram.webp',
    'https://img.test/chart.jpg?size=2#detail',
  ])
})

test('assistant message previews skip code, explicit Markdown links and images, and other schemes', () => {
  const markdown = [
    '~~~text',
    'images/fenced.png https://img.test/fenced.png',
    '~~~',
    '',
    '    images/indented.png',
    '',
    'Use `images/inline.png`, [images/linked.png](docs/link.png), [reference][ref], ![caption.png](images/already.png),',
    '<https://img.test/explicit.png>, file:///tmp/private.png and ftp://img.test/other.png.',
    '',
    '[ref]: docs/reference.png',
    '',
    'Visible: images/already.png and images/shown.png.',
  ].join('\n')
  assert.deepEqual(getAssistantMessageImages([markdown], 'session').map(({ originalSrc }) => originalSrc), ['images/shown.png'])
})

test('assistant message previews skip bare filenames and validate paths in CJK prose', () => {
  const description = '0–17.jpg（含 1 组“同图不同格式”：Ayame0670.png 被 2.3MB 的 August T2 reward - 2.jpg 取代）'
  assert.deepEqual(getAssistantMessageImages([description], 'session'), [])

  const examples = '预览：「./out/diagram.png」和（“./out/August T2 reward - 2.jpg”），以及 https://img.test/chart.jpg。'
  const images = getAssistantMessageImages([examples, 'https://%/broken.png plain.jpg?next=/img/test.png'], 'session')
  assert.deepEqual(images.map(image => image.originalSrc), [
    './out/diagram.png', './out/August T2 reward - 2.jpg', 'https://img.test/chart.jpg',
  ])
  assert.ok(images.every(image => image.inferred))
  assert.deepEqual(getAssistantMessageImages(['./out/diagram.png']), [])
})

test('assistant message previews share the image budget across reply segments', () => {
  const parts = [
    '![existing](existing.png) images\\first.png',
    'images/first.png ' + Array.from({ length: 9 }, (_, i) => 'images/chart' + i + '.png').join(' '),
  ]
  assert.deepEqual(getAssistantMessageImages(parts, 'session').map(({ originalSrc }) => originalSrc), [
    'images/first.png', 'images/chart0.png', 'images/chart1.png', 'images/chart2.png', 'images/chart3.png', 'images/chart4.png', 'images/chart5.png',
  ])
})

const projectRoot = resolve(import.meta.dirname, '..')

test('renderMarkdown wraps fenced code blocks with a copy button', () => {
  const html = renderMarkdown('```ts\nconst value = 1\n```', { codeCopyButton: true })

  assert.match(html, /class="markdown-code-block markdown-code-block--single-line"/)
  assert.match(html, /class="markdown-code-copy-btn"/)
  assert.match(html, /aria-label="Copy code"/)
  assert.match(html, /<pre><code class="language-ts">/)
  assert.match(html, /hljs-keyword">const<\/span> value = <span class="hljs-number">1<\/span>/)
})

test('renderMarkdown keeps multiline copy buttons anchored as multiline blocks', () => {
  const html = renderMarkdown('```ts\nconst value = 1\nconsole.log(value)\n```', { codeCopyButton: true })

  assert.match(html, /class="markdown-code-block"/)
  assert.doesNotMatch(html, /markdown-code-block--single-line/)
})

test('renderMarkdown keeps fenced code blocks plain by default', () => {
  const html = renderMarkdown('```ts\nconst value = 1\n```')

  assert.doesNotMatch(html, /markdown-code-block/)
  assert.doesNotMatch(html, /markdown-code-copy-btn/)
  assert.match(html, /<pre><code class="language-ts">/)
})

test('renderMarkdown does not add copy controls for inline code', () => {
  const html = renderMarkdown('Use `const value = 1` inline.', { codeCopyButton: true })

  assert.doesNotMatch(html, /markdown-code-block/)
  assert.doesNotMatch(html, /markdown-code-copy-btn/)
})

test('PlanBlock enables copy controls for fenced code blocks', () => {
  const source = readFileSync(resolve(projectRoot, 'src/components/chat/PlanBlock.vue'), 'utf8')

  assert.match(source, /renderMarkdown\(props.content,\s*\{\s*codeCopyButton:\s*true\b/)
  assert.match(source, /@click="handleMarkdownClick"/)
})

test('markdown code actions share a keyboard-accessible toolbar', () => {
  const copySource = readFileSync(resolve(projectRoot, 'src/composables/chat/useMarkdownCodeCopy.ts'), 'utf8')
  const markdownStyles = readFileSync(resolve(projectRoot, 'src/styles/markdown.css'), 'utf8')

  assert.match(copySource, /replace\(\s*\/\\n\+\$\/,\s*''\s*\)/)
  assert.match(markdownStyles, /\.markdown-code-actions button\s*\{[^}]*width:\s*28px;[^}]*height:\s*28px;/)
  assert.match(markdownStyles, /\.markdown-code-copy-btn::before\s*\{[\s\S]*?width:\s*14px;[\s\S]*?height:\s*14px;/)
  assert.match(markdownStyles, /\.markdown-code-block:focus-within \.markdown-code-actions/)
})

test('terminal controls are limited to shell fences and escape their label', () => {
  const options = { codeCopyButton: true, terminalLabel: '"Send"' }
  const shell = renderMarkdown('\x60\x60\x60bash\necho hello\n\x60\x60\x60', options)
  const source = renderMarkdown('\x60\x60\x60ts\nconst x = 1\n\x60\x60\x60', options)
  assert.match(shell, /markdown-code-terminal-btn" data-code-lang="bash" title="&quot;Send&quot;"/)
  assert.doesNotMatch(source, /markdown-code-terminal-btn/)
})

test('markdown links omit underline and images render with safe sources and lightbox hooks', () => {
  const markdownStyles = readFileSync(resolve(projectRoot, 'src/styles/markdown.css'), 'utf8')
  assert.match(markdownStyles, /\.bubble-markdown a\s*\{[^}]*text-decoration:\s*none;/)
  assert.match(markdownStyles, /\.bubble-markdown \.markdown-image-frame/)
  assert.match(markdownStyles, /\.bubble-markdown \.markdown-image\s*\{/)

  const remoteHtml = renderMarkdown('![Weather chart](https://example.com/chart.png)')
  assert.match(remoteHtml, /class="markdown-image-frame"/)
  assert.match(remoteHtml, /src="https:\/\/example\.com\/chart\.png"/)
  assert.match(remoteHtml, /class="markdown-image-caption">Weather chart<\/span>/)

  const localHtml = renderMarkdown('![Diagram](assets/arch.png)', { sessionId: 'sess-1' })
  assert.match(localHtml, /src="\/api\/sessions\/sess-1\/workspace\/image\?path=assets%2Farch\.png"/)

  const winHtml = renderMarkdown('![Win](C:\\temp\\shot.png)', { sessionId: 'sess-1' })
  assert.match(winHtml, /src="\/api\/sessions\/sess-1\/workspace\/image\?path=C%3A%2Ftemp%2Fshot\.png"/)

  const mediaHtml = renderMarkdown('MEDIA:./out/graph.webp', { sessionId: 'sess-1' })
  assert.match(mediaHtml, /src="\/api\/sessions\/sess-1\/workspace\/image\?path=\.%2Fout%2Fgraph\.webp"/)

  const dataPng = 'data:image/png;base64,iVBORw0KGgo='
  assert.equal(resolveMarkdownImageSrc(dataPng)?.src, dataPng)
  assert.equal(resolveMarkdownImageSrc('javascript:alert(1)', 'sess-1'), null)
  assert.equal(resolveMarkdownImageSrc('data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=', 'sess-1'), null)
})

test('local image destinations with forward slashes preserve spaces, Unicode and optional titles', () => {
  const path = 'H:/图片/样图 34.jpg'
  const html = renderMarkdown('![Example](' + path + ' "Image title") ![Relative](dir/my file.png \'Relative title\')', { sessionId: 'sess-1' })
  assert.ok(html.includes('src="/api/sessions/sess-1/workspace/image?path=' + encodeURIComponent(path) + '"'))
  assert.ok(html.includes('data-image-original="' + path + '"'))
  assert.match(html, /src="\/api\/sessions\/sess-1\/workspace\/image\?path=dir%2Fmy%20file\.png"/)
  assert.match(html, /title="Image title"/)
  assert.match(html, /title="Relative title"/)
})

test('renderMarkdown skips auto-highlight on unlabeled fences during streaming and highlights once settled', () => {
  const source = '```\nfunction add(a, b) { return a + b }\n```'
  const streamingHtml = renderMarkdown(source, { streaming: true })
  const settledHtml = renderMarkdown(source, { streaming: false })

  assert.match(streamingHtml, /<span class="hljs">function add\(a, b\) \{ return a \+ b \}\n<\/span>/)
  assert.doesNotMatch(streamingHtml, /class="hljs-[a-z-]+/)
  assert.match(settledHtml, /class="hljs-[a-z-]+/)
})
