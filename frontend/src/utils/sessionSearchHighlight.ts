export interface SessionSearchTarget {
  messageId: string
  query: string
  occurrence: number
}

// The repository lowercases one rune at a time. Keep UTF-16 offsets for DOM ranges.
function fold(text: string) {
  return [...text].map(char => char === '\u0130' ? 'i' : char.toLowerCase()).join('')
}

function blockRanges(block: Element, query: string): Range[] {
  const walker = document.createTreeWalker(block, NodeFilter.SHOW_TEXT)
  const nodes: { node: Text; start: number }[] = []
  let text = ''
  for (let node = walker.nextNode() as Text | null; node; node = walker.nextNode() as Text | null) {
    if (!node.data || node.parentElement?.closest('button, [aria-hidden="true"], script, style')) continue
    nodes.push({ node, start: text.length })
    text += node.data
  }
  const ranges: Range[] = []
  const folded = fold(text)
  let firstNode = 0
  let lastNode = 0
  for (let index = folded.indexOf(query); index >= 0; index = folded.indexOf(query, index + query.length)) {
    const end = index + query.length
    while (nodes[firstNode + 1] && nodes[firstNode + 1]!.start <= index) firstNode++
    while (nodes[lastNode + 1] && nodes[lastNode + 1]!.start < end) lastNode++
    const first = nodes[firstNode]!
    const last = nodes[lastNode]!
    const range = document.createRange()
    range.setStart(first.node, index - first.start)
    range.setEnd(last.node, end - last.start)
    ranges.push(range)
  }
  return ranges
}

export function findMessageSearchRanges(message: HTMLElement, needle: string) {
  const query = fold(needle.trim())
  if (!query) return []
  return [...message.querySelectorAll('.user-message-content, .assistant-reply-segment--text .bubble-markdown, .plan-block-body')]
    .filter(block => block.closest('[data-message-id]') === message)
    .flatMap(block => blockRanges(block, query))
}

export function clearSessionSearchHighlights() {
  if (typeof CSS === 'undefined' || !CSS.highlights) return
  CSS.highlights.delete('session-search')
  CSS.highlights.delete('session-search-active')
}

export function highlightSessionSearch(message: HTMLElement, target: SessionSearchTarget) {
  if (typeof Highlight === 'undefined' || !CSS.highlights) return undefined
  const ranges = findMessageSearchRanges(message, target.query)
  const active = ranges[Math.min(target.occurrence, ranges.length - 1)]
  const others = new Highlight()
  for (const range of ranges) {
    if (range !== active) others.add(range)
  }
  CSS.highlights.set('session-search', others)
  CSS.highlights.set('session-search-active', new Highlight(...(active ? [active] : [])))
  return active
}
