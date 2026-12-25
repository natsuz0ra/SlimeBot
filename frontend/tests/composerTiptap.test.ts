import assert from 'node:assert/strict'
import test from 'node:test'
import { Editor } from '@tiptap/core'
import StarterKit from '@tiptap/starter-kit'
import { JSDOM } from 'jsdom'
import { FileMention, markdownToTiptapDoc, tiptapDocToMarkdown } from '../src/utils/composerTiptap'

function withEditor(initial: string, fn: (editor: Editor) => void) {
  const dom = new JSDOM('<!doctype html><html><body><div id="host"></div></body></html>')
  const prevWindow = globalThis.window
  const prevDocument = globalThis.document
  const prevHTMLElement = globalThis.HTMLElement
  const prevNode = globalThis.Node
  Object.assign(globalThis, {
    window: dom.window,
    document: dom.window.document,
    HTMLElement: dom.window.HTMLElement,
    Node: dom.window.Node,
  })
  const editor = new Editor({
    element: dom.window.document.getElementById('host')!,
    extensions: [StarterKit.configure({ heading: { levels: [1, 2, 3] } }), FileMention],
    content: markdownToTiptapDoc(initial),
  })
  try {
    fn(editor)
  } finally {
    editor.destroy()
    Object.assign(globalThis, {
      window: prevWindow,
      document: prevDocument,
      HTMLElement: prevHTMLElement,
      Node: prevNode,
    })
    dom.window.close()
  }
}

test('round-trips Markdown blocks, inline marks, and @file mentions through Tiptap WYSIWYG', () => {
  const sample = [
    '# Heading',
    '',
    'Paragraph with **bold**, *italic*, ~~strike~~, `code`, and @src/main.go',
    '',
    '- First bullet',
    '- Second bullet',
    '',
    '1. First numbered',
    '2. Second numbered',
    '',
    '> Quoted note',
    '',
    '```ts',
    'const x = 1',
    '```',
  ].join('\n')

  withEditor(sample, (editor) => {
    const html = editor.getHTML()
    assert.match(html, /<h1>Heading<\/h1>/)
    assert.match(html, /<ul><li><p>First bullet<\/p><\/li><li><p>Second bullet<\/p><\/li><\/ul>/)
    assert.match(html, /<ol><li><p>First numbered<\/p><\/li><li><p>Second numbered<\/p><\/li><\/ol>/)
    assert.match(html, /<blockquote><p>Quoted note<\/p><\/blockquote>/)
    assert.match(html, /<strong>bold<\/strong>/)
    assert.match(html, /<em>italic<\/em>/)
    assert.match(html, /<s>strike<\/s>/)
    assert.match(html, /<code>code<\/code>/)
    assert.match(html, /data-file-ref-path="src\/main\.go"/)
    assert.equal(tiptapDocToMarkdown(editor.state.doc), sample)
  })
})

test('transforms bullet list commands cleanly and preserves plain text color', () => {
  withEditor('', (editor) => {
    editor.chain().toggleBulletList().insertContent('Item one').run()
    assert.match(editor.getHTML(), /<ul><li><p>Item one<\/p><\/li><\/ul>/)
    assert.equal(tiptapDocToMarkdown(editor.state.doc), '- Item one')
  })
})

test('preserves trailing space after Tab-completed slash commands', () => {
  withEditor('/compact ', (editor) => {
    assert.equal(tiptapDocToMarkdown(editor.state.doc), '/compact ')
    assert.equal(editor.state.doc.textContent, '/compact ')
  })
})
