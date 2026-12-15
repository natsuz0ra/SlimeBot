import { formatFileMention } from '../../../shared/chat-protocol/fileMentions.js'
import { formatSize } from './format'
import { formatFileReferenceTooltip, type DroppedFileReference } from './droppedFiles'
import { splitMessageFileReferences } from './messageFileReferences'
import { highlightComposerMarkdown } from './composerMarkdownHighlight'

const ELEMENT_NODE = 1
const TEXT_NODE = 3
const SVG_NAMESPACE = 'http://www.w3.org/2000/svg'

type DomPosition = { node: Node; offset: number }

function isElement(node: Node): node is HTMLElement {
  return node.nodeType === ELEMENT_NODE
}

function isFileToken(node: Node): node is HTMLElement {
  return isElement(node) && node.hasAttribute('data-file-ref-path')
}

function isMarkdownSpan(node: Node): node is HTMLElement {
  return isElement(node) && (node.hasAttribute?.('data-composer-markdown') || 'composerMarkdown' in (node.dataset ?? {}))
}

function collectFileTokens(root: Node, out: HTMLElement[] = []): HTMLElement[] {
  for (const child of Array.from(root.childNodes)) {
    if (isFileToken(child)) out.push(child)
    else if (isElement(child)) collectFileTokens(child, out)
  }
  return out
}

function hasMarkdownSpans(root: Node): boolean {
  for (const child of Array.from(root.childNodes)) {
    if (isMarkdownSpan(child)) return true
    if (isElement(child) && !isFileToken(child) && hasMarkdownSpans(child)) return true
  }
  return false
}

function nodesEqual(left: Node, right: Node | undefined): boolean {
  if (!right) return false
  if (left === right) return true
  if (typeof left.isEqualNode === 'function') return left.isEqualNode(right)
  if (left.nodeType !== right.nodeType) return false
  if (left.nodeType === TEXT_NODE) return left.textContent === right.textContent
  if (isElement(left) && isElement(right)) {
    return left.tagName === right.tagName
      && left.className === right.className
      && left.textContent === right.textContent
      && isFileToken(left) === isFileToken(right)
      && isMarkdownSpan(left) === isMarkdownSpan(right)
  }
  return false
}

function isLineBreak(node: Node): boolean {
  return isElement(node) && node.tagName === 'BR'
}

function isBlock(node: Node): boolean {
  return isElement(node) && (node.tagName === 'DIV' || node.tagName === 'P')
}

function tokenMention(node: HTMLElement): string {
  return node.dataset.fileRefMention ?? formatFileMention(node.dataset.fileRefPath ?? '')
}

function blockBoundary(value: string, node: Node, previous: Node | undefined): string {
  if (!previous || (!isBlock(node) && !isBlock(previous))) return ''
  return value && !value.endsWith('\n') ? '\n' : ''
}

function appendSerializedNode(value: string, node: Node, previous: Node | undefined, last: boolean): string {
  let result = value + blockBoundary(value, node, previous)
  if (node.nodeType === TEXT_NODE) return result + (node.textContent ?? '')
  if (isFileToken(node)) return result + tokenMention(node)
  if (isLineBreak(node)) return last ? result : `${result}\n`
  if (isElement(node)) return result + serializeSequence(Array.from(node.childNodes))
  return result
}

function serializeSequence(nodes: Node[], ignoreTrailingBreak = true): string {
  let value = ''
  for (let index = 0; index < nodes.length; index += 1) {
    const node = nodes[index]!
    const last = ignoreTrailingBreak && index === nodes.length - 1
    value = appendSerializedNode(value, node, nodes[index - 1], last)
  }
  return value
}

/** Serialize rich composer contents back to the existing file-mention wire format. */
export function serializeComposerNodes(root: Node): string {
  return serializeSequence(Array.from(root.childNodes))
}

function serializedOffsetWithin(node: Node, target: Node, targetOffset: number): number | null {
  if (node === target) {
    if (node.nodeType === TEXT_NODE) return Math.min(targetOffset, node.textContent?.length ?? 0)
    if (isFileToken(node)) return targetOffset > 0 ? tokenMention(node).length : 0
    const children = Array.from(node.childNodes)
    return targetOffset === children.length
      ? serializeSequence(children).length
      : serializeSequence(children.slice(0, Math.max(0, targetOffset)), false).length
  }
  if (isFileToken(node)) return null

  let value = ''
  const children = Array.from(node.childNodes)
  for (let index = 0; index < children.length; index += 1) {
    const child = children[index]!
    const previous = children[index - 1]
    const prefix = blockBoundary(value, child, previous)
    if (child === target || child.contains(target)) {
      const nested = serializedOffsetWithin(child, target, targetOffset)
      if (nested !== null) return value.length + prefix.length + nested
    }
    value = appendSerializedNode(value, child, previous, index === children.length - 1)
  }
  return null
}

function selectionOffsets(root: HTMLElement, selection: Selection | null): { start: number; end: number } | null {
  if (!selection || selection.rangeCount === 0) return null
  const range = selection.getRangeAt(0)
  if (!root.contains(range.startContainer) || !root.contains(range.endContainer)) return null
  const start = serializedOffsetWithin(root, range.startContainer, range.startOffset)
  const end = serializedOffsetWithin(root, range.endContainer, range.endOffset)
  return start === null || end === null ? null : { start, end }
}

export function getSerializedSelectionOffsets(
  root: HTMLElement,
  selection: Selection | null,
): { start: number; end: number } | null {
  return selectionOffsets(root, selection)
}

/** Map a DOM caret to its offset in the serialized model value. */
export function getSerializedCaretOffset(root: HTMLElement, selection: Selection | null): number {
  if (!selection?.isCollapsed) return -1
  return selectionOffsets(root, selection)?.start ?? -1
}

function containsFileToken(node: Node): boolean {
  if (isFileToken(node)) return true
  return Array.from(node.childNodes).some(containsFileToken)
}

export function isComposerVisuallyEmpty(root: HTMLElement): boolean {
  return !containsFileToken(root) && serializeComposerNodes(root) === ''
}

/** Find an atomic token touching the collapsed caret, ignoring empty text-node litter. */
export function findAdjacentFileToken(
  root: HTMLElement,
  selection: Selection | null,
  direction: 'backward' | 'forward',
): HTMLElement | null {
  if (!selection?.isCollapsed || selection.rangeCount === 0) return null
  const range = selection.getRangeAt(0)
  const container = range.startContainer
  if (!root.contains(container)) return null

  let ancestor: Node | null = container
  while (ancestor && ancestor !== root) {
    if (isFileToken(ancestor)) return ancestor
    ancestor = ancestor.parentNode
  }

  const offset = serializedOffsetWithin(root, container, range.startOffset)
  if (offset === null) return null
  for (const token of collectFileTokens(root)) {
    const start = serializedOffsetWithin(root, token, 0)
    if (start === null) continue
    if (direction === 'forward' && offset === start) return token
    if (direction === 'backward') {
      const end: number = start + tokenMention(token).length
      if (offset === end || (offset === end + 1 && serializeComposerNodes(root)[end] === ' ')) return token
    }
  }
  return null
}

function positionInNodes(parent: Node, nodes: Node[], offset: number): DomPosition | null {
  let value = ''
  for (let index = 0; index < nodes.length; index += 1) {
    const node = nodes[index]!
    const previous = nodes[index - 1]
    const prefix = blockBoundary(value, node, previous)
    if (prefix && offset === value.length) return { node: parent, offset: index }
    const start = value.length + prefix.length
    const next = appendSerializedNode(value, node, previous, index === nodes.length - 1)
    const end = next.length

    if (offset >= start && offset <= end) {
      if (node.nodeType === TEXT_NODE) return { node, offset: Math.max(0, offset - start) }
      if (isFileToken(node) || isLineBreak(node)) {
        return { node: parent, offset: offset === end && end > start ? index + 1 : index }
      }
      if (isElement(node)) {
        const children = Array.from(node.childNodes)
        if (children.length === 0) return { node, offset: 0 }
        return positionInNodes(node, children, offset - start)
          ?? { node, offset: offset === end ? children.length : 0 }
      }
    }
    value = next
  }
  return offset === value.length ? { node: parent, offset: nodes.length } : null
}

function applyCaret(document: Document, position: DomPosition) {
  const selection = document.defaultView?.getSelection()
  if (!selection) return
  const range = document.createRange()
  range.setStart(position.node, position.offset)
  range.collapse(true)
  selection.removeAllRanges()
  selection.addRange(range)
}

export function setSerializedSelection(root: HTMLElement, start: number, end: number) {
  const children = Array.from(root.childNodes)
  const from = positionInNodes(root, children, start)
  const to = positionInNodes(root, children, end)
  const document = root.ownerDocument
  const selection = document.defaultView?.getSelection()
  if (!from || !to || !selection) return
  const range = document.createRange()
  range.setStart(from.node, from.offset)
  range.setEnd(to.node, to.offset)
  selection.removeAllRanges()
  selection.addRange(range)
}

function isAtEndOfRoot(root: HTMLElement, node: Node): boolean {
  let current: Node | null = node
  while (current && current !== root) {
    if (current.nextSibling) return false
    current = current.parentNode
  }
  return current === root
}

function placeInsertionCaret(root: HTMLElement, node: Text, offset: number) {
  // Range.insertNode splits a text node even at its end. The empty suffix
  // must not hide the final newline from the contenteditable filler check.
  while (node.nextSibling?.nodeType === TEXT_NODE && !node.nextSibling.textContent) node.nextSibling.remove()
  const atEnd = isAtEndOfRoot(root, node)
  if (atEnd && node.data.endsWith('\n') && (!root.lastChild || !isLineBreak(root.lastChild))) {
    root.appendChild(root.ownerDocument.createElement('br'))
  }
  if (offset === node.length && node.data.endsWith('\n') && root.lastChild && isLineBreak(root.lastChild)
    && (node.nextSibling === root.lastChild || (node.parentNode !== root && !node.nextSibling && node.parentNode?.nextSibling === root.lastChild))) {
    applyCaret(root.ownerDocument, { node: root, offset: root.childNodes.length - 1 })
  } else {
    applyCaret(root.ownerDocument, { node, offset })
  }
}

/** Replace a serialized plain-text range without rebuilding unrelated file tokens. */
export function replaceSerializedRangeWithText(
  root: HTMLElement,
  startOffset: number,
  endOffset: number,
  replacement: string,
  caretOffset = replacement.length,
) {
  const length = serializeComposerNodes(root).length
  const start = Math.max(0, Math.min(startOffset, length))
  const end = Math.max(start, Math.min(endOffset, length))
  const children = Array.from(root.childNodes)
  const startPosition = positionInNodes(root, children, start)
  const endPosition = positionInNodes(root, children, end)
  if (!startPosition || !endPosition) return

  const document = root.ownerDocument
  const range = document.createRange()
  range.setStart(startPosition.node, startPosition.offset)
  range.setEnd(endPosition.node, endPosition.offset)
  range.deleteContents()
  if (!replacement) {
    applyCaret(document, { node: range.startContainer, offset: range.startOffset })
    return
  }
  const text = document.createTextNode(replacement)
  range.insertNode(text)
  placeInsertionCaret(root, text, caretOffset)
}

function insertionRange(root: HTMLElement): Range {
  const document = root.ownerDocument
  const selection = document.defaultView?.getSelection()
  if (selection && selection.rangeCount > 0) {
    const current = selection.getRangeAt(0)
    if (root.contains(current.startContainer) && root.contains(current.endContainer)) {
      if (!current.collapsed || current.startContainer !== root || current.startOffset < root.childNodes.length) {
        return current.cloneRange()
      }
    }
  }
  const range = document.createRange()
  range.selectNodeContents(root)
  if (root.lastChild && isLineBreak(root.lastChild)) range.setEndBefore(root.lastChild)
  range.collapse(false)
  return range
}

export function insertTextAtSelection(root: HTMLElement, text: string) {
  if (!text) return
  const range = insertionRange(root)
  range.deleteContents()
  const node = root.ownerDocument.createTextNode(text)
  range.insertNode(node)
  placeInsertionCaret(root, node, text.length)
}

function appendSvgIcon(token: HTMLElement, isDirectory: boolean) {
  const document = token.ownerDocument
  const svg = document.createElementNS(SVG_NAMESPACE, 'svg')
  svg.setAttribute('class', 'composer-file-token-icon')
  svg.setAttribute('width', '13')
  svg.setAttribute('height', '13')
  svg.setAttribute('viewBox', '0 0 24 24')
  svg.setAttribute('fill', 'none')
  svg.setAttribute('stroke', 'currentColor')
  svg.setAttribute('stroke-width', '1.8')
  svg.setAttribute('stroke-linecap', 'round')
  svg.setAttribute('stroke-linejoin', 'round')
  svg.setAttribute('aria-hidden', 'true')
  const path = document.createElementNS(SVG_NAMESPACE, 'path')
  path.setAttribute('d', isDirectory
    ? 'M3 7.5V6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z'
    : 'M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z M14 2v6h6')
  svg.appendChild(path)
  token.appendChild(svg)
}

export function createComposerFileToken(ref: DroppedFileReference, ownerDocument?: Document): HTMLElement {
  const document = ownerDocument ?? window.document
  const token = document.createElement('button')
  token.type = 'button'
  token.className = 'composer-file-token'
  token.contentEditable = 'false'
  token.setAttribute('contenteditable', 'false')
  token.setAttribute('data-file-ref-path', ref.path)
  token.setAttribute('data-file-ref-full-path', ref.fullPath)
  token.setAttribute('data-file-ref-name', ref.name)
  if (typeof ref.size === 'number') token.setAttribute('data-file-ref-size', String(ref.size))
  token.setAttribute('data-file-ref-dir', ref.isDirectory ? '1' : '0')
  token.setAttribute('data-sb-tooltip', formatFileReferenceTooltip(ref))

  appendSvgIcon(token, ref.isDirectory)
  const link = document.createElement('span')
  link.className = 'composer-file-token-link'
  const name = document.createElement('span')
  name.className = 'composer-file-token-name'
  name.textContent = ref.name
  link.appendChild(name)
  if (!ref.isDirectory && typeof ref.size === 'number') {
    const size = document.createElement('span')
    size.className = 'composer-file-token-size'
    size.textContent = formatSize(ref.size)
    link.appendChild(size)
  }
  token.appendChild(link)
  return token
}

function insertFileTokensAtRange(root: HTMLElement, range: Range, refs: DroppedFileReference[]) {
  const references = refs.filter(ref => ref.path.length > 0)
  if (references.length === 0) return
  const document = root.ownerDocument
  const beforeRange = range.cloneRange()
  beforeRange.selectNodeContents(root)
  beforeRange.setEnd(range.startContainer, range.startOffset)
  const before = serializeComposerNodes(beforeRange.cloneContents())
  range.deleteContents()

  const fragment = document.createDocumentFragment()
  if (before && !/\s$/.test(before)) fragment.appendChild(document.createTextNode(' '))
  let trailingSpace: Text | undefined
  for (const ref of references) {
    const token = createComposerFileToken(ref, document)
    fragment.appendChild(token)
    trailingSpace = document.createTextNode(' ')
    fragment.appendChild(trailingSpace)
  }
  if (!trailingSpace) return
  range.insertNode(fragment)
  applyCaret(document, { node: trailingSpace, offset: 1 })
}

export function insertFileTokensAtSelection(root: HTMLElement, refs: DroppedFileReference[]) {
  insertFileTokensAtRange(root, insertionRange(root), refs)
}

export function replaceSerializedRangeWithFileTokens(
  root: HTMLElement,
  startOffset: number,
  endOffset: number,
  refs: DroppedFileReference[],
) {
  const length = serializeComposerNodes(root).length
  const start = Math.max(0, Math.min(startOffset, length))
  const end = Math.max(start, Math.min(endOffset, length))
  const children = Array.from(root.childNodes)
  const startPosition = positionInNodes(root, children, start)
  const endPosition = positionInNodes(root, children, end)
  if (!startPosition || !endPosition) return
  const range = root.ownerDocument.createRange()
  range.setStart(startPosition.node, startPosition.offset)
  range.setEnd(endPosition.node, endPosition.offset)
  insertFileTokensAtRange(root, range, refs)
}

export function renderPlainTextToComposer(root: HTMLElement, value: string) {
  root.replaceChildren()
  if (value) root.appendChild(root.ownerDocument.createTextNode(value))
  if (!value || value.endsWith('\n')) root.appendChild(root.ownerDocument.createElement('br'))
  decorateComposerMarkdown(root, value)
}

/** Style the current text while retaining the existing atomic file nodes and selection. */
export function decorateComposerMarkdown(root: HTMLElement, value = serializeComposerNodes(root)) {
  const spans = highlightComposerMarkdown(value)
  if (!spans.length && !hasMarkdownSpans(root)) return
  const document = root.ownerDocument
  const nodes: Node[] = []
  let offset = 0
  let spanIndex = 0

  function appendText(end: number) {
    while (offset < end) {
      const span = spans[spanIndex]
      if (!span || offset < span.start) {
        const next = Math.min(end, span?.start ?? end)
        nodes.push(document.createTextNode(value.slice(offset, next)))
        offset = next
      } else if (offset >= span.end) {
        spanIndex += 1
      } else {
        const next = Math.min(end, span.end)
        const element = document.createElement('span')
        element.className = span.className
        element.dataset.composerMarkdown = ''
        element.appendChild(document.createTextNode(value.slice(offset, next)))
        nodes.push(element)
        offset = next
      }
    }
  }

  for (const token of collectFileTokens(root)) {
    const start = serializedOffsetWithin(root, token, 0)
    if (start === null) continue
    appendText(start)
    nodes.push(token)
    offset = start + tokenMention(token).length
  }
  appendText(value.length)
  if (!value || value.endsWith('\n')) nodes.push(document.createElement('br'))

  // The browser can edit an existing span in place. Keep it and its native edit
  // history when its new text still has the same decoration.
  if (root.childNodes.length === nodes.length && nodes.every((node, i) => nodesEqual(node, root.childNodes[i]))) return
  const selection = getSerializedSelectionOffsets(root, document.defaultView?.getSelection?.() ?? null)
  root.replaceChildren()
  for (const node of nodes) root.appendChild(node)
  if (selection) setSerializedSelection(root, selection.start, selection.end)
}

export function renderFileReferencesToComposer(root: HTMLElement, value: string) {
  const document = root.ownerDocument
  let offset = 0
  root.replaceChildren()
  for (const segment of splitMessageFileReferences(value)) {
    if (segment.kind === 'text') {
      root.appendChild(document.createTextNode(segment.text))
      offset += segment.text.length
    } else {
      // Formatting can put a closing Markdown delimiter directly after an atomic chip.
      // Keep that delimiter in a text node so restored drafts retain the original file path.
      const marker = segment.raw.startsWith('@"') ? '' : /(?:\*{1,3}|_{1,3}|~~|\x60+)$/.exec(segment.raw)?.[0] ?? ''
      const opener = marker ? value.lastIndexOf(marker, offset - 1) : -1
      const wrapped = opener >= 0 && opener + marker.length <= offset
        && !/\s/.test(value[opener + marker.length] ?? '') && !value.slice(opener, offset).includes('\n')
      const reference = wrapped ? splitMessageFileReferences(segment.raw.slice(0, -marker.length))[0] : segment
      if (reference?.kind !== 'reference') {
        root.appendChild(document.createTextNode(segment.raw))
        offset += segment.raw.length
        continue
      }
      const token = createComposerFileToken({
        path: reference.path,
        fullPath: reference.path,
        name: reference.name,
        isDirectory: false,
      }, document)
      token.dataset.fileRefMention = reference.raw
      root.appendChild(token)
      if (wrapped) root.appendChild(document.createTextNode(marker))
      offset += segment.raw.length
    }
  }
  if (!value || value.endsWith('\n')) root.appendChild(document.createElement('br'))
  decorateComposerMarkdown(root, value)
}

export function placeComposerCaretAtEnd(root: HTMLElement) {
  const document = root.ownerDocument
  const range = document.createRange()
  range.selectNodeContents(root)
  if (root.lastChild && isLineBreak(root.lastChild)) range.setEndBefore(root.lastChild)
  range.collapse(false)
  const selection = document.defaultView?.getSelection()
  selection?.removeAllRanges()
  selection?.addRange(range)
}
