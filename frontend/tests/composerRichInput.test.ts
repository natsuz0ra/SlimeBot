import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { JSDOM } from 'jsdom'

import { formatFileMention } from '../../shared/chat-protocol/fileMentions.js'
import {
  findAdjacentFileToken,
  getSerializedCaretOffset,
  insertTextAtSelection,
  placeComposerCaretAtEnd,
  renderPlainTextToComposer,
  setSerializedSelection,
  isComposerVisuallyEmpty,
  renderFileReferencesToComposer,
  serializeComposerNodes,
} from '../src/utils/composerRichInput'
import { formatFileReferenceTooltip } from '../src/utils/droppedFiles'

class MockNode {
  nodeType = 0
  parentNode: MockNode | null = null
  childNodes: MockNode[] = []

  get previousSibling(): MockNode | null {
    if (!this.parentNode) return null
    const index = this.parentNode.childNodes.indexOf(this)
    return this.parentNode.childNodes[index - 1] ?? null
  }

  get nextSibling(): MockNode | null {
    if (!this.parentNode) return null
    const index = this.parentNode.childNodes.indexOf(this)
    return this.parentNode.childNodes[index + 1] ?? null
  }

  contains(target: MockNode): boolean {
    return this === target || this.childNodes.some(child => child.contains(target))
  }
}

class MockText extends MockNode {
  nodeType = 3
  constructor(public textContent: string) {
    super()
  }
}

class MockElement extends MockNode {
  nodeType = 1
  className = ''
  type = ''
  ownerDocument = mockDocument
  dataset: Record<string, string> = {}
  private attributes = new Map<string, string>()

  constructor(public tagName: string) {
    super()
  }

  hasAttribute(name: string): boolean {
    return this.attributes.has(name)
  }

  setAttribute(name: string, value: string) {
    this.attributes.set(name, value)
    if (name === 'data-file-ref-path') this.dataset.fileRefPath = value
  }

  appendChild(node: MockNode) {
    append(this, node)
  }

  replaceChildren() {
    for (const child of this.childNodes) child.parentNode = null
    this.childNodes = []
  }
}

const mockDocument = {
  createElement: (tagName: string) => new MockElement(tagName.toUpperCase()),
  createElementNS: (_namespace: string, tagName: string) => new MockElement(tagName),
  createTextNode: (value: string) => new MockText(value),
}

function append<T extends MockNode>(parent: T, ...children: MockNode[]): T {
  for (const child of children) {
    child.parentNode = parent
    parent.childNodes.push(child)
  }
  return parent
}

function text(value: string): Text {
  return new MockText(value) as unknown as Text
}

function element(tagName: string, ...children: Node[]): HTMLElement {
  const node = new MockElement(tagName)
  append(node, ...children as unknown as MockNode[])
  return node as unknown as HTMLElement
}

function token(path: string): HTMLElement {
  const node = new MockElement('SPAN')
  node.dataset.fileRefPath = path
  node.setAttribute('data-file-ref-path', path)
  return node as unknown as HTMLElement
}

function collapsedCaret(node: Node, offset: number): Selection {
  const range = {
    startContainer: node,
    endContainer: node,
    startOffset: offset,
    endOffset: offset,
  }
  return {
    isCollapsed: true,
    rangeCount: 1,
    anchorNode: node,
    anchorOffset: offset,
    getRangeAt: () => range,
  } as unknown as Selection
}

test('serializes mixed text, quoted paths, folders and newline scaffolding', () => {
  const root = element('DIV',
    text('Review '),
    token('docs/a.txt'),
    text(' and '),
    token('outside file.zip'),
    element('BR'),
    token('assets'),
    text('\nDone'),
    element('BR'),
  )
  assert.equal(serializeComposerNodes(root),
    'Review @docs/a.txt and @"outside file.zip"\n@assets\nDone')
  assert.equal(formatFileMention('path with spaces.cfg'), '@"path with spaces.cfg"')
})

test('serializes browser block elements with newline boundaries and ignores filler breaks', () => {
  const root = element('DIV',
    element('DIV', text('first'), element('BR')),
    element('P', text('second'), element('BR')),
  )
  assert.equal(serializeComposerNodes(root), 'first\nsecond')
  assert.equal(serializeComposerNodes(element('DIV', element('BR'))), '')
})

test('restores persisted file mentions as atomic tokens and preserves the original wire text', () => {
  const root = element('DIV', text('previous draft'))
  const windowsPath = 'C:\\dir\\meeting notes.md'
  const value = 'Review @docs/a.txt and ' + '@"' + windowsPath + '"'
  renderFileReferencesToComposer(root, value)
  const tokens = Array.from(root.childNodes).filter((node): node is HTMLElement =>
    node.nodeType === 1 && (node as HTMLElement).className === 'composer-file-token',
  )
  assert.deepEqual(tokens.map(node => node.dataset.fileRefPath), ['docs/a.txt', windowsPath])
  assert.ok(tokens.every(node => node.contentEditable === 'false' && node.tagName === 'BUTTON' && (node as HTMLButtonElement).type === 'button'))
  assert.equal(serializeComposerNodes(root), value)
  const caret = collapsedCaret(root, root.childNodes.length)
  assert.equal(getSerializedCaretOffset(root, caret), value.length)
  assert.equal(findAdjacentFileToken(root, caret, 'backward'), tokens[1])

  const withTrailingNewline = '@"docs/a.txt" ' + formatFileMention(windowsPath) + '\n'
  renderFileReferencesToComposer(root, withTrailingNewline)
  assert.equal((root.childNodes[root.childNodes.length - 1] as HTMLElement).tagName, 'BR')
  assert.equal(serializeComposerNodes(root), withTrailingNewline)

  renderFileReferencesToComposer(root, '')
  assert.equal(isComposerVisuallyEmpty(root), true)
})

test('restoring a formatted draft keeps its file chips and Markdown delimiters intact', () => {
  const value = '**Read @docs/a.md** and ~~@old.md~~'
  const root = element('DIV')
  renderFileReferencesToComposer(root, value)
  const tokens = Array.from(root.childNodes).filter((node): node is HTMLElement =>
    node.nodeType === 1 && (node as HTMLElement).className === 'composer-file-token',
  )
  assert.deepEqual(tokens.map(node => node.dataset.fileRefPath), ['docs/a.md', 'old.md'])
  assert.equal(serializeComposerNodes(root), value)
})

test('maps caret offsets before and after atomic tokens and inside text', () => {
  const tail = text('cd')
  const root = element('DIV', text('ab'), token('docs/a.txt'), tail)
  const mentionLength = formatFileMention('docs/a.txt').length

  assert.equal(getSerializedCaretOffset(root, collapsedCaret(root, 0)), 0)
  assert.equal(getSerializedCaretOffset(root, collapsedCaret(root, 1)), 2)
  assert.equal(getSerializedCaretOffset(root, collapsedCaret(root, 2)), 2 + mentionLength)
  assert.equal(getSerializedCaretOffset(root, collapsedCaret(tail, 1)), 2 + mentionLength + 1)
  assert.equal(getSerializedCaretOffset(root, collapsedCaret(root, 3)), 2 + mentionLength + 2)
  assert.equal(getSerializedCaretOffset(root, null), -1)
})

test('finds tokens for Backspace and Delete across zero-length text nodes', () => {
  const file = token('docs/a.txt')
  const before = text('before')
  const empty = text('')
  const after = text('after')
  const root = element('DIV', before, file, empty, after)

  assert.equal(findAdjacentFileToken(root, collapsedCaret(root, 2), 'backward'), file)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(root, 1), 'forward'), file)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(before, 6), 'forward'), file)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(after, 0), 'backward'), file)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(empty, 0), 'backward'), file)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(before, 2), 'backward'), null)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(after, 2), 'forward'), null)
})

test('Backspace treats the inserted trailing separator as part of the atomic token', () => {
  const file = token('user.cfg')
  const spacer = text(' ')
  const root = element('DIV', file, text(''), spacer)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(spacer, 1), 'backward'), file)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(root, 3), 'backward'), file)
})

test('Backspace and Delete recognize carets Chromium places inside a non-editable token', () => {
  const file = token('user.cfg')
  const label = text('user.cfg')
  append(file as unknown as MockNode, label as unknown as MockNode)
  const root = element('DIV', file)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(label, 3), 'backward'), file)
  assert.equal(findAdjacentFileToken(root, collapsedCaret(label, 3), 'forward'), file)
})

test('visual emptiness ignores a sole filler break but not tokens or newlines', () => {
  assert.equal(isComposerVisuallyEmpty(element('DIV', element('BR'))), true)
  assert.equal(isComposerVisuallyEmpty(element('DIV', token('a.txt'))), false)
  assert.equal(isComposerVisuallyEmpty(element('DIV', text('\n'))), false)
})

test('formats rich reference tooltip lines for files, workspace roots and folders', () => {
  assert.equal(formatFileReferenceTooltip({
    name: 'user.cfg', size: 2048, path: 'user.cfg', fullPath: 'G:/work/user.cfg', isDirectory: false,
  }), 'user.cfg\n2.0KB\nG:/work/user.cfg')
  assert.equal(formatFileReferenceTooltip({
    name: 'user.cfg', size: 10, path: 'user.cfg', fullPath: 'user.cfg', isDirectory: false,
  }), 'user.cfg\n10B')
  assert.equal(formatFileReferenceTooltip({
    name: 'docs', path: 'docs', fullPath: '/work/docs', isDirectory: true,
  }), 'docs\n/work/docs')
})

test('Shift+Enter inserts exactly one newline at the selection and keeps the next keystroke on the new line', () => {
  const { window } = new JSDOM('<div contenteditable="true"></div>')
  const root = window.document.querySelector('div')!
  for (const [value, start, end] of [
    ['', 0, 0], ['abcd', 0, 0], ['abcd', 2, 2], ['abcd', 4, 4], ['abcd', 1, 4],
    ['- item', 6, 6], ['~~~go\n  a', 9, 9], ['abc\n', 4, 4],
  ] as const) {
    renderPlainTextToComposer(root, value)
    setSerializedSelection(root, start, end)
    insertTextAtSelection(root, '\n')
    const before = value.slice(0, start) + '\n'
    const after = value.slice(end)
    assert.equal(serializeComposerNodes(root), before + after)
    assert.equal(getSerializedCaretOffset(root, window.getSelection()), before.length)
    if (!after) {
      assert.equal(root.lastChild?.nodeName, 'BR')
      assert.equal(root.querySelectorAll('br').length, 1)
    }
    insertTextAtSelection(root, 'x')
    assert.equal(serializeComposerNodes(root), before + 'x' + after)
  }
  renderFileReferencesToComposer(root, '@src/main.go\n')
  placeComposerCaretAtEnd(root)
  insertTextAtSelection(root, '\n')
  insertTextAtSelection(root, '\n')
  assert.equal(serializeComposerNodes(root), '@src/main.go\n\n\n')
  assert.equal(root.querySelectorAll('br').length, 1)
  window.close()
})

test('composer source keeps rich tokens, atomic deletion and shared picked-file classification wired', () => {
  const composer = readFileSync(new URL('../src/components/chat/ChatComposer.vue', import.meta.url), 'utf8')
  const richInput = readFileSync(new URL('../src/utils/composerRichInput.ts', import.meta.url), 'utf8')
  const i18n = readFileSync(new URL('../src/i18n.ts', import.meta.url), 'utf8')

  assert.match(composer, /contenteditable="true"/)
  assert.match(composer, /markdownPreview/)
  assert.match(composer, /<UserMarkdown :content="modelValue" :session-id="sessionId" \/>/)
  assert.match(i18n, /composerMarkdownPreview:/)
  assert.match(i18n, /composerMarkdownEdit:/)
  assert.match(composer, /if \(e\.key === 'Enter'\) \{\s*e\.preventDefault\(\)\s*if \(e\.shiftKey\)[^]*?insertTextAtSelection\(editor, '\\n'\)[^]*?else \{\s*requestSend\(\)/)
  assert.doesNotMatch(composer, /<textarea\b/)
  assert.match(composer, /findAdjacentFileToken/)
  assert.match(composer, /replaceSerializedRangeWithFileTokens\(editor, activeMention\.start, activeMention\.end/)
  assert.match(composer, /e\.key === 'Backspace' \|\| e\.key === 'Delete'/)
  assert.match(composer, /extractPickedFiles\(/)
  assert.match(composer, /classifyDroppedFiles\(candidates/)
  assert.match(composer, /:disabled="isStreaming"/)
  assert.doesNotMatch(composer, /MAX_CHAT_UPLOAD_FILES|skippedOverflow/)
  assert.match(composer, /@beforeinput="onEditorBeforeInput"/)
  assert.match(composer, /if \(composing\.value \|\| value === lastEmittedValue\.value\) return\s+restoreEditorValue\(value\)/)
  assert.match(composer, /renderFileReferencesToComposer\(editor, value\)/)
  assert.match(composer, /uploadAttachLabel/)
  assert.match(i18n, /uploadAttachLabel: '添加附件'/)
  assert.match(i18n, /uploadAttachLabel: 'Add attachment'/)
  assert.match(richInput, /className = 'composer-file-token'/)
  assert.match(richInput, /contenteditable', 'false'/)
  assert.match(richInput, /data-sb-tooltip/)
  assert.doesNotMatch(composer, /\stitle\s*=/)
})
