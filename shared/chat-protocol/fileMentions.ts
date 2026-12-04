export interface FileMention {
  start: number
  end: number
  query: string
}

export function findFileMention(value: string, caret: number): FileMention | undefined {
  if (caret <= 0 || caret > value.length) return
  for (const match of value.matchAll(/(?<![a-zA-Z0-9_.+/@-])@(?:"((?:\\.|[^"\r\n])*)"?|[^\s@"()[\]{},，。；]*)/g)) {
    const start = match.index
    const quoted = match[1] !== undefined
    const queryStart = start + (quoted ? 2 : 1)
    const end = start + match[0].length
    const closed = match[1] !== undefined && end > queryStart + match[1].length
    if (caret < queryStart || caret > end || (closed && caret === end)) continue
    const raw = value.slice(queryStart, caret)
    return { start, end, query: quoted ? raw.replace(/\\(["\\])/g, '$1') : raw }
  }
}

export function formatFileMention(path: string): string {
  return `@${/[\s@"\\()[\]{},，。；]/.test(path) ? JSON.stringify(path) : path}`
}

export function insertFileMention(value: string, mention: FileMention, path: string): { value: string; caret: number } {
  const reference = formatFileMention(path)
  const before = value.slice(0, mention.start) + reference
  const after = value.slice(mention.end)
  return { value: `${before}${after.startsWith(' ') ? '' : ' '}${after}`, caret: before.length + 1 }
}
