const editorSelector = 'input, textarea, select, [contenteditable]:not([contenteditable="false"])'
const excludedSelector = `button, [role="button"], .markdown-code-actions, ${editorSelector}`

function nodeElement(node: Node): Element | null {
  return node.nodeType === 1 ? node as Element : node.parentElement
}

export function isTextEditingTarget(target: EventTarget | null): boolean {
  return target instanceof Element && Boolean(target.closest(editorSelector))
}

export function getMessageSelection(root: HTMLElement, selection: Selection | null) {
  if (!selection || selection.isCollapsed || selection.rangeCount === 0) return null
  const range = selection.getRangeAt(0)
  if (!root.contains(range.startContainer) || !root.contains(range.endContainer)) return null
  const text = selection.toString().trim()
  return text ? { range, text } : null
}

export function getAssistantSelection(root: HTMLElement, selection: Selection | null) {
  const selected = getMessageSelection(root, selection)
  if (!selected) return null
  const { range, text } = selected
  const start = nodeElement(range.startContainer)
  const end = nodeElement(range.endContainer)
  const startBody = start?.closest('.bubble-markdown')
  const endBody = end?.closest('.bubble-markdown')
  if (!startBody || !endBody || start?.closest(excludedSelector) || end?.closest(excludedSelector)) return null
  const messageSelector = '.assistant-message-item, .user-message-item'
  const message = startBody.closest(messageSelector)
  if (!message?.matches('.assistant-message-item') || endBody.closest(messageSelector) !== message) return null
  const owner = message.closest<HTMLElement>('[data-message-id]')
  const messageId = owner && root.contains(owner) ? owner.dataset.messageId : undefined
  if (!messageId) return null
  if (startBody === endBody && !range.cloneContents().querySelector(excludedSelector)) return { messageId, text, range }

  // Keep the selected prose when a range crosses separate reply segments or code controls.
  const parts: string[] = []
  for (const body of message.querySelectorAll('.bubble-markdown')) {
    if (body.closest(messageSelector) !== message || !range.intersectsNode(body)) continue
    const segment = range.cloneRange()
    if (body !== startBody) segment.setStart(body, 0)
    if (body !== endBody) segment.setEnd(body, body.childNodes.length)
    const fragment = segment.cloneContents()
    const controls = fragment.querySelectorAll(excludedSelector)
    controls.forEach(control => control.remove())
    parts.push((controls.length ? fragment.textContent : segment.toString())?.trim() ?? '')
  }
  const replyText = parts.filter(Boolean).join('\n\n')
  return replyText ? { messageId, text: replyText, range } : null
}

export function getMessageSelectionTarget(root: HTMLElement, target: EventTarget | null): HTMLElement {
  if (!(target instanceof Element)) return root
  const content = target.closest<HTMLElement>('.user-message-content, .bubble-markdown, [data-message-id]')
  return content && root.contains(content) ? content : root
}

export function selectElementContents(element: HTMLElement): void {
  const selection = element.ownerDocument.getSelection()
  const range = element.ownerDocument.createRange()
  range.selectNodeContents(element)
  selection?.removeAllRanges()
  selection?.addRange(range)
}

export function quotePopoverPosition(
  rect: Pick<DOMRect, 'left' | 'width' | 'top' | 'bottom'>,
  popover: { width: number; height: number },
  viewport: { width: number; height: number; top?: number; bottom?: number },
) {
  const gap = 8
  const left = rect.left + (rect.width - popover.width) / 2
  const minTop = (viewport.top ?? 0) + gap
  const maxTop = (viewport.bottom ?? viewport.height) - popover.height - gap
  const above = rect.top - popover.height - gap
  return {
    x: Math.max(gap, Math.min(left, viewport.width - popover.width - gap)),
    y: Math.max(minTop, Math.min(above >= minTop ? above : rect.bottom + gap, maxTop)),
  }
}
