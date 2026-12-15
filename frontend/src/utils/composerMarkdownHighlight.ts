interface MarkdownRange {
  start: number
  end: number
  className: string
}

const fencePattern = /^ {0,3}(\x60{3,}|~{3,})(.*)$/
const headingPattern = /^ {0,3}(#{1,6})(?:[ \t]+|$)/
const quotePattern = /^ {0,3}>[ \t]?/
const listPattern = /^([ \t]*)([-+*]|\d+[.)])(?:[ \t]+\[[ xX]\])?[ \t]+/
const inlinePattern = /(?<!\\)(?:(?<!\*)(\*{1,3})(?!\*)(?=\S)(.+?)(?<=\S)\1(?!\*)|(?<![\p{L}\p{N}_])(_{1,3})(?!_)(?=\S)(.+?)(?<=\S)\3(?![\p{L}\p{N}_])|(~~)(?=\S)(.+?)(?<=\S)\5|\[([^\[\]]+)\](\((?:[^\s()]|\([^\s()]*\))+\)))/gu
const syntax = 'composer-md-syntax'

function inlineRanges(text: string, base: number, ranges: MarkdownRange[]) {
  const add = (start: number, end: number, className: string) => {
    ranges.push({ start: base + start, end: base + end, className })
  }
  // Mask code spans while locating emphasis and links. The mask uses the same UTF-16 offsets.
  const codePattern = /(?<![\\\x60])(\x60+)(?!\x60)(.+?)(?<!\x60)\1(?!\x60)/g
  const masked = text.replace(codePattern, (raw: string, marker: string, code: string, start: number) => {
    const inner = start + marker.length
    add(start, inner, syntax)
    add(inner, inner + code.length, 'composer-md-code')
    add(inner + code.length, start + raw.length, syntax)
    return '\ufffc'.repeat(raw.length)
  })

  for (const match of masked.matchAll(inlinePattern)) {
    const [raw, stars, starText, underscores, underscoreText, tildes, strikeText, label] = match
    const start = match.index
    const end = start + raw.length
    const marker = stars ?? underscores ?? tildes
    if (marker) {
      const inner = start + marker.length
      const innerEnd = inner + (starText ?? underscoreText ?? strikeText)!.length
      add(start, inner, syntax)
      if (tildes) {
        add(inner, innerEnd, 'composer-md-strike')
      } else {
        if (marker.length >= 2) add(inner, innerEnd, 'composer-md-bold')
        if (marker.length % 2 === 1) add(inner, innerEnd, 'composer-md-italic')
      }
      add(innerEnd, end, syntax)
      inlineRanges(masked.slice(inner, innerEnd), base + inner, ranges)
    } else if (label) {
      const labelEnd = start + 1 + label.length
      add(start, start + 1, syntax)
      add(start + 1, labelEnd, 'composer-md-link')
      add(labelEnd, end, syntax)
      inlineRanges(masked.slice(start + 1, labelEnd), base + start + 1, ranges)
    }
  }
}

/** Return disjoint styling ranges without interpreting or changing the source text. */
export function highlightComposerMarkdown(value: string): MarkdownRange[] {
  const ranges: MarkdownRange[] = []
  let offset = 0
  let openFence: string | undefined
  for (const line of value.split('\n')) {
    const add = (start: number, end: number, className: string) => {
      if (start < end) ranges.push({ start: offset + start, end: offset + end, className })
    }
    const fence = fencePattern.exec(line)
    if (openFence) {
      add(0, line.length, 'composer-md-codeblock')
      if (fence && fence[1]![0] === openFence[0] && fence[1]!.length >= openFence.length && !fence[2]!.trim()) {
        add(0, line.length, syntax)
        openFence = undefined
      }
    } else if (fence) {
      openFence = fence[1]!
      add(0, line.length, 'composer-md-codeblock')
      add(0, line.length, syntax)
    } else {
      const heading = headingPattern.exec(line)
      const quote = quotePattern.exec(line)
      const list = listPattern.exec(line)
      const prefix = heading?.[0] ?? quote?.[0] ?? list?.[0] ?? ''
      if (heading) {
        add(0, line.length, 'composer-md-heading')
        add(0, line.length, 'composer-md-h' + Math.min(heading[1]!.length, 3))
        add(0, prefix.length, syntax)
      } else if (quote) {
        add(0, line.length, 'composer-md-quote')
        add(0, prefix.length, 'composer-md-quote-marker')
        add(0, prefix.length, syntax)
      } else if (list) {
        add(list[1]!.length, prefix.length, 'composer-md-list-marker')
      }
      inlineRanges(line.slice(prefix.length), offset + prefix.length, ranges)
    }
    offset += line.length + 1
  }

  const boundaries = ranges.flatMap(range => [
    { offset: range.start, range, start: true },
    { offset: range.end, range, start: false },
  ]).sort((left, right) => left.offset - right.offset)
  const active = new Set<MarkdownRange>()
  const spans: MarkdownRange[] = []
  let start = 0
  for (const boundary of boundaries) {
    if (boundary.offset > start && active.size) {
      const classes = new Set(Array.from(active, range => range.className))
      spans.push({ start, end: boundary.offset, className: [...classes].join(' ') })
    }
    start = boundary.offset
    if (boundary.start) active.add(boundary.range)
    else active.delete(boundary.range)
  }
  return spans
}
