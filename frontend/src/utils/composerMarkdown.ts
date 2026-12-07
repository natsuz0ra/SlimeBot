import MarkdownIt from 'markdown-it'

type Selection = { start: number; end: number }
type Replacement = Selection & { value: string }

export interface ComposerMarkdownEdit {
  replacements: Replacement[]
  selection: Selection
}

function currentLine(text: string, offset: number) {
  const start = offset === 0 ? 0 : text.lastIndexOf('\n', offset - 1) + 1
  const newline = text.indexOf('\n', offset)
  const end = newline < 0 ? text.length : newline
  return { start, end, value: text.slice(start, end) }
}

export function isInsideOpenCodeFence(text: string, offset: number): boolean {
  let fence = ''
  const lines = text.slice(0, offset).split('\n')
  const lastLine = lines.length - 1
  for (const [index, line] of lines.entries()) {
    const match = /^ {0,3}(\x60{3,}|~{3,})(.*)$/.exec(line)
    if (!match) continue
    const [, marker = '', tail = ''] = match
    if (!fence) {
      if (marker[0] === '~' || !tail.includes('\x60')) fence = marker
    } else if (marker[0] === fence[0] && marker.length >= fence.length && !tail.trim()) {
      // A closing marker must occupy its line, including any text beyond the caret.
      if (index < lastLine || !text.slice(offset, currentLine(text, offset).end).trim()) fence = ''
    }
  }
  return fence !== ''
}

function listMarker(line: string) {
  return /^([ \t]*)([-+*](?:[ \t]+\[[ xX]\])?|[0-9]{1,9}[.)]|>)([ \t]+|$)/.exec(line)
}

function replace(start: number, end: number, value: string): ComposerMarkdownEdit {
  const caret = start + value.length
  return { replacements: [{ start, end, value }], selection: { start: caret, end: caret } }
}

export function markdownNewline(text: string, start: number, end: number, shift: boolean): ComposerMarkdownEdit | undefined {
  const line = currentLine(text, start)
  if (isInsideOpenCodeFence(text, start)) {
    const indent = /^[ \t]*/.exec(line.value.slice(0, start - line.start))?.[0] ?? ''
    return replace(start, end, '\n' + indent)
  }
  if (!shift) return
  const match = listMarker(line.value)
  if (!match) return replace(start, end, '\n')
  const [prefix, indent = '', marker = '', spacing = ''] = match
  if (end <= line.end && !line.value.slice(prefix.length).trim()) return replace(line.start, line.end, '')
  if (start < line.start + prefix.length) return replace(start, end, '\n')

  const ordered = /^(\d+)([.)])$/.exec(marker)
  const next = ordered ? String(Number(ordered[1]) + 1) + ordered[2] : marker.replace(/\[[xX]\]$/, '[ ]')
  return replace(start, end, '\n' + indent + next + spacing)
}

export function markdownIndent(text: string, start: number, end: number, outdent: boolean): ComposerMarkdownEdit | undefined {
  const line = currentLine(text, start)
  if (!isInsideOpenCodeFence(text, start) && !listMarker(line.value)) return
  const remove = outdent ? /^ {0,2}/.exec(line.value)?.[0].length ?? 0 : 0
  const value = outdent ? '' : '  '
  const move = (offset: number) => Math.max(line.start, offset - remove + value.length)
  return {
    replacements: [{ start: line.start, end: line.start + remove, value }],
    selection: { start: move(start), end: move(end) },
  }
}

export function toggleMarkdownWrap(text: string, start: number, end: number, marker: string): ComposerMarkdownEdit {
  const fenced = marker === '\x60\x60\x60'
  const open = fenced ? marker + '\n' : marker
  const close = fenced ? '\n' + marker : marker
  const selected = text.slice(start, end)
  const unwrap = (left: number, right: number): ComposerMarkdownEdit => ({
    replacements: [
      { start: left, end: left + open.length, value: '' },
      { start: right, end: right + close.length, value: '' },
    ],
    selection: { start: left, end: right - open.length },
  })
  const boldSelection = marker === '*' && selected.startsWith('**') && selected.endsWith('**')
    && !(selected.startsWith('***') && selected.endsWith('***'))
  if (!boldSelection && selected.length >= open.length + close.length && selected.startsWith(open) && selected.endsWith(close)) {
    return unwrap(start, end - close.length)
  }
  const before = text.slice(0, start)
  const after = text.slice(end)
  // A single asterisk wraps italics. An even run around the selection is bold.
  const surroundedByBold = marker === '*' && /\*\*$/.test(before) && /^\*\*/.test(after)
    && !(/\*\*\*$/.test(before) && /^\*\*\*/.test(after))
  if (!surroundedByBold && before.endsWith(open) && after.startsWith(close)) {
    return unwrap(start - open.length, end)
  }

  const left = fenced && before && !before.endsWith('\n') ? '\n' + open : open
  const right = fenced && after && !after.startsWith('\n') ? close + '\n' : close
  return {
    replacements: start === end
      ? [{ start, end, value: left + right }]
      : [{ start, end: start, value: left }, { start: end, end, value: right }],
    selection: { start: start + left.length, end: end + left.length },
  }
}

const markdown = new MarkdownIt({ html: false })
const blockSyntax = new Set(['heading_open', 'fence', 'code_block', 'bullet_list_open', 'ordered_list_open', 'blockquote_open', 'table_open', 'hr'])
const inlineSyntax = new Set(['strong_open', 'em_open', 's_open', 'code_inline', 'link_open', 'image'])

export function hasMarkdownSyntax(text: string): boolean {
  if (!text.trim()) return false
  return markdown.parse(text, {}).some(token => blockSyntax.has(token.type)
    || token.children?.some(child => inlineSyntax.has(child.type)))
}
