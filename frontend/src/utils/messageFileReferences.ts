export type MessageFileReferenceSegment =
  | { kind: 'text'; text: string }
  | { kind: 'reference'; path: string; name: string; raw: string }

const FILE_MENTION_PATTERN = /(?<![a-zA-Z0-9_.+/@-])@(?:"((?:\\.|[^"\r\n])*)"|([^\s@"()[\]{},，。；]+))/g

/** Split persisted message text without changing its wire representation. */
export function splitMessageFileReferences(value: string): MessageFileReferenceSegment[] {
  const segments: MessageFileReferenceSegment[] = []
  let cursor = 0
  const pushText = (text: string) => {
    if (!text) return
    const previous = segments[segments.length - 1]
    if (previous?.kind === 'text') previous.text += text
    else segments.push({ kind: 'text', text })
  }

  for (const match of value.matchAll(FILE_MENTION_PATTERN)) {
    const start = match.index
    const raw = match[0]
    let path = match[2] ?? ''
    if (match[1] !== undefined) {
      // A literal drive path may contain sequences such as \t or \n.
      if (/^[a-z]:\\(?!\\)/i.test(match[1])) {
        path = match[1]
      } else {
        try {
          path = JSON.parse(raw.slice(1)) as string
        } catch {
          path = ''
        }
      }
    }
    pushText(value.slice(cursor, start))
    cursor = start + raw.length
    if (!path) {
      pushText(raw)
      continue
    }
    const parts = path.split(/[\\/]/).filter(Boolean)
    segments.push({ kind: 'reference', path, name: parts[parts.length - 1] || path, raw })
  }
  pushText(value.slice(cursor))
  return segments
}
