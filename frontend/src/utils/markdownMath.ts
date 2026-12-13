import type MarkdownIt from 'markdown-it'
import type Token from 'markdown-it/lib/token.mjs'

function closingDelimiter(source: string, start: number, limit: number, close: string) {
  for (let i = start; i < limit; i++) {
    if (source.startsWith(close, i) && i + close.length <= limit) return i
    if (source[i] === '\n' || source[i] === '\x60') break
    if (source[i] === '\\') i++
  }
  return -1
}

export function matchMath(source: string, pos: number, limit = source.length) {
  const pair = source.slice(pos, pos + 2)
  const close = pair === '\\(' ? '\\)' : pair === '\\[' ? '\\]' : pair === '$$' ? '$$'
    : source[pos] === '$' && source[pos - 1] !== '$' ? '$' : ''
  if (!close) return
  const start = pos + close.length
  const stop = closingDelimiter(source, start, limit, close)
  if (stop < 0) return
  const raw = source.slice(start, stop)
  const tex = raw.trim()
  if (!tex) return
  const end = stop + close.length
  if (close === '$') {
    // Do not pair a price or shell expansion with the start of the next
    // amount, variable, or formula. Allow symmetric padding in "$ x + y $".
    if (/[\d$]/.test(source[end] ?? '') || /^\s/.test(raw) !== /\s$/.test(raw)) return
    if (/^\{[A-Za-z_]\w*\}/.test(tex)) return
    if (/^[A-Z_][A-Z_0-9]+(?:[,:/]|$)/.test(tex) && /[A-Za-z_{]/.test(source[end] ?? '')) return
    if (/^\s/.test(raw) && /[A-Za-z_]/.test(source[end] ?? '')) return
  }
  return { tex, end, display: close === '$$' || close === '\\]' }
}

export function mathSyntax(md: MarkdownIt) {
  md.inline.ruler.before('escape', 'math', (state, silent) => {
    if (state.src[state.pos] !== '$' && state.src[state.pos] !== '\\') return false
    const match = matchMath(state.src, state.pos, state.posMax)
    if (!match) return false
    if (!silent) {
      const token = state.push(match.display ? 'math_display' : 'math_inline', '', 0)
      token.content = match.tex
    }
    state.pos = match.end
    return true
  })

  // A block rule keeps blank lines, leading operators and alignment rows
  // inside the formula, including in lists and blockquotes.
  md.block.ruler.before('fence', 'math_display', (state, line, endLine, silent) => {
    if (state.sCount[line]! - state.blkIndent >= 4) return false
    const start = state.bMarks[line]! + state.tShift[line]!
    const open = state.src.slice(start, start + 2)
    const close = open === '$$' ? '$$' : open === '\\[' ? '\\]' : ''
    if (!close) return false
    for (let i = line; i < endLine; i++) {
      const from = i === line ? start + 2 : state.bMarks[i]! + state.tShift[i]!
      const to = state.eMarks[i]!
      if (from < to && state.sCount[i]! < state.blkIndent) return false
      if (i > line && /^(?:\x60{3}|~~~)/.test(state.src.slice(from, from + 3))) return false
      const stop = closingDelimiter(state.src, from, to, close)
      if (stop < 0) continue
      if (state.src.slice(stop + 2, to).trim()) return false
      const tex = state.getLines(line, i + 1, state.blkIndent, false).trim().slice(2, -2).trim()
      if (!tex) return false
      if (silent) return true
      const token = state.push('math_display', '', 0)
      token.content = tex
      token.map = [line, i + 1]
      state.line = i + 1
      return true
    }
    return false
  }, { alt: ['paragraph', 'reference', 'blockquote', 'list'] })
}

export function isClosedMathFence(token: Token): boolean {
  if (!token.map || !/^(math|latex|tex)$/i.test(token.info.trim()) || !token.content.trim()) return false
  // markdown-it also emits a fence at EOF. Only a real closing line adds a
  // second source line beyond the content, even for quoted or nested fences.
  return token.content.endsWith('\n') && token.map[1] - token.map[0] === token.content.split('\n').length + 1
}
