import assert from 'node:assert/strict'
import test from 'node:test'
import { JSDOM } from 'jsdom'
import { highlightComposerMarkdown } from '../src/utils/composerMarkdownHighlight'
import { renderFileReferencesToComposer, serializeComposerNodes } from '../src/utils/composerRichInput'

test('highlights headings, inline styles, links, quotes, lists and fenced code blocks without overlapping spans', () => {
  const value = [
    '# Title',
    '> Quote with **bold**, *italic*, ~~strike~~, `code` and [link](https://example.com)',
    '- [x] Task item',
    '```ts',
    'const x = **not bold**',
    '```',
  ].join('\n')

  const spans = highlightComposerMarkdown(value)
  assert.ok(spans.length > 0)
  for (let i = 1; i < spans.length; i += 1) {
    assert.ok(spans[i]!.start >= spans[i - 1]!.end, 'spans must be disjoint and ordered')
  }
  const hasClass = (cls: string) => spans.some(span => span.className.split(' ').includes(cls))
  for (const cls of [
    'composer-md-heading',
    'composer-md-h1',
    'composer-md-quote',
    'composer-md-bold',
    'composer-md-italic',
    'composer-md-strike',
    'composer-md-code',
    'composer-md-link',
    'composer-md-list-marker',
    'composer-md-codeblock',
    'composer-md-syntax',
  ]) {
    assert.ok(hasClass(cls), `expected class ${cls}`)
  }
  const codeLineStart = value.indexOf('const x = **not bold**')
  const insideCode = spans.filter(span => span.start >= codeLineStart && span.end <= codeLineStart + 'const x = **not bold**'.length)
  assert.ok(insideCode.every(span => !span.className.includes('composer-md-bold')))
})

test('live Markdown decoration preserves exact 1:1 serialization alongside atomic @file chips', () => {
  const { window } = new JSDOM('<div contenteditable="true"></div>')
  const root = window.document.querySelector('div')!
  const draft = '## Review **@src/main.go** and `config.json`\n- check [docs](https://example.com)'
  renderFileReferencesToComposer(root, draft)
  assert.equal(serializeComposerNodes(root), draft)
  assert.equal(root.querySelectorAll('[data-file-ref-path]').length, 1)
  assert.ok(root.querySelectorAll('[data-composer-markdown]').length > 0)
  window.close()
})
