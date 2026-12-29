import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { Editor } from '@tiptap/core'
import StarterKit from '@tiptap/starter-kit'
import { JSDOM } from 'jsdom'
import {
  FileMention,
  getTiptapCaretContext,
  insertFileMentionsInEditor,
  markdownToTiptapDoc,
  tiptapDocToMarkdown,
} from '../src/utils/composerTiptap'

function withEditor(initial: string, fn: (editor: Editor) => void) {
  const dom = new JSDOM('<!doctype html><html><body><div id="host"></div></body></html>', { pretendToBeVisual: true })
  const prevWindow = globalThis.window
  const prevDocument = globalThis.document
  const prevHTMLElement = globalThis.HTMLElement
  const prevNode = globalThis.Node
  const prevAnimationFrame = globalThis.requestAnimationFrame
  Object.assign(globalThis, {
    window: dom.window,
    document: dom.window.document,
    HTMLElement: dom.window.HTMLElement,
    Node: dom.window.Node,
    requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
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
      requestAnimationFrame: prevAnimationFrame,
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

test('inserting files replaces the selection and keeps quoted paths and directories atomic', () => {
  withEditor('review oldnow', (editor) => {
    editor.commands.setTextSelection({ from: 8, to: 11 })
    insertFileMentionsInEditor(editor, [
      { path: 'docs/a file.txt', fullPath: '/work/docs/a file.txt', name: 'a file.txt', size: 10, isDirectory: false },
      { path: 'assets', fullPath: '/work/assets', name: 'assets', isDirectory: true },
    ])
    const beforeCaret = 'review @"docs/a file.txt" @assets '
    assert.equal(tiptapDocToMarkdown(editor.state.doc), beforeCaret + 'now')
    assert.deepEqual(getTiptapCaretContext(editor), {
      text: beforeCaret, caret: beforeCaret.length, isFirstBlock: true, inCodeBlock: false,
    })
    const [file, folder] = editor.view.dom.querySelectorAll('[data-file-ref-path]')
    assert.equal(file?.getAttribute('data-sb-tooltip'), 'a file.txt\n10B\n/work/docs/a file.txt')
    assert.equal(folder?.getAttribute('data-file-ref-dir'), 'true')
    assert.equal(folder?.textContent, 'assets/')
    editor.commands.setNodeSelection(8)
    editor.commands.deleteSelection()
    assert.equal(tiptapDocToMarkdown(editor.state.doc), 'review  @assets now')
  })
})

test('only parses mentions outside inline code and preserves surrounding Markdown', () => {
  const sample = '**Review** @"docs/a file.txt" and `@src/main.go`'
  withEditor(sample, (editor) => {
    assert.equal(editor.view.dom.querySelectorAll('[data-file-ref-path]').length, 1)
    assert.equal(editor.view.dom.querySelector('code')?.textContent, '@src/main.go')
    assert.equal(tiptapDocToMarkdown(editor.state.doc), sample)
  })
})

test('typing after a hard break replaces the selection with a single newline and text', () => {
  withEditor('abXXcd', (editor) => {
    editor.chain().setTextSelection({ from: 3, to: 5 }).setHardBreak().insertContent('x').run()
    assert.equal(tiptapDocToMarkdown(editor.state.doc), 'ab\nxcd')
  })
})

test('formatting and unformatting the selection preserves adjacent file mentions', () => {
  withEditor('review @src/main.go', (editor) => {
    editor.chain().setTextSelection({ from: 1, to: 7 }).toggleBold().run()
    assert.equal(tiptapDocToMarkdown(editor.state.doc), '**review** @src/main.go')
    editor.commands.toggleBold()
    assert.equal(tiptapDocToMarkdown(editor.state.doc), 'review @src/main.go')
  })
})

test('the caret inside a code block suppresses file completion', () => {
  withEditor('~~~ts\n@src/main.go\n~~~', (editor) => {
    assert.equal(getTiptapCaretContext(editor).inCodeBlock, true)
    assert.equal(editor.view.dom.querySelector('[data-file-ref-path]'), null)
  })
})

test('composer source keeps Tiptap WYSIWYG editor, FileMention tokens and shared picked-file classification wired', () => {
  const composer = readFileSync(new URL('../src/components/chat/ChatComposer.vue', import.meta.url), 'utf8')
  const tiptap = readFileSync(new URL('../src/utils/composerTiptap.ts', import.meta.url), 'utf8')
  const i18n = readFileSync(new URL('../src/i18n.ts', import.meta.url), 'utf8')

  assert.match(composer, /<EditorContent/)
  assert.match(composer, /useEditor\(/)
  assert.match(composer, /FileMention/)
  assert.doesNotMatch(composer, /markdownPreview|hasDraftMarkdown|UserMarkdown|markdownNewline/)
  assert.doesNotMatch(i18n, /composerMarkdown(?:Preview|Edit)/)
  assert.match(composer, /if \(e\.key === 'Enter'\)[\s\S]*?setHardBreak\(\)[\s\S]*?requestSend\(\)/)
  assert.doesNotMatch(composer, /<textarea\b/)
  assert.match(composer, /replaceBeforeCaretWithFileMention\(/)
  assert.match(composer, /extractPickedFiles\(/)
  assert.match(composer, /classifyDroppedFiles\(candidates/)
  assert.match(composer, /:disabled="isStreaming"/)
  assert.doesNotMatch(composer, /MAX_CHAT_UPLOAD_FILES|skippedOverflow/)
  assert.match(composer, /if \(composing\.value \|\| value === lastEmittedValue\.value\) return\s+restoreEditorValue\(value\)/)
  assert.match(composer, /uploadAttachLabel/)
  assert.match(i18n, /uploadAttachLabel: '添加附件'/)
  assert.match(i18n, /uploadAttachLabel: 'Add attachment'/)
  assert.match(tiptap, /composer-file-token/)
  assert.match(tiptap, /contenteditable: 'false'/)
  assert.match(tiptap, /'data-sb-tooltip'/)
  assert.doesNotMatch(composer, /\stitle\s*=/)
})
