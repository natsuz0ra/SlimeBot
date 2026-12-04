export interface FileBreadcrumbSegment {
  label: string
  folderPath?: string
  isCurrent: boolean
}

export interface FileBreadcrumbs {
  isExternal: boolean
  rootLabel: string
  segments: FileBreadcrumbSegment[]
  fullPath: string
}

function isAbsoluteFilePath(path: string) {
  return /^(?:[a-z]:[\\/]|\/)/i.test(path) || /^[\\/]{2}[^\\/]+[\\/][^\\/]+/.test(path)
}

function workspaceName(directory: string) {
  return directory.split(/[\\/]/).filter(Boolean).pop() || directory
}

export function resolveAbsoluteFilePath(directory: string, activePath: string, isWindows = false): string {
  const windows = isWindows || /^(?:[a-z]:[\\/]|[\\/]{2}[^\\/]+[\\/][^\\/]+)/i.test(directory)
    || /^(?:[a-z]:[\\/]|[\\/]{2}[^\\/]+[\\/][^\\/]+)/i.test(activePath)
  const normalize = (value: string) => windows ? value.replace(/\\/g, '/') : value
  const target = normalize(activePath)
  if (isAbsoluteFilePath(target)) return target.replace(/\/{2,}/g, target.startsWith('//') ? '//' : '/')
  const root = normalize(directory).replace(/\/+$/, '')
  if (!root) return `/${target.replace(/^\/+/, '')}`
  return `${root}/${target.replace(/^\/+/, '')}`
}

export function buildFileBreadcrumbs(directory: string, activePath: string): FileBreadcrumbs {
  const external = isAbsoluteFilePath(activePath)
  const fullPath = resolveAbsoluteFilePath(directory, activePath)
  if (external) {
    return {
      isExternal: true,
      rootLabel: '...',
      segments: [{ label: activePath.split(/[\\/]/).filter(Boolean).pop() || activePath, isCurrent: true }],
      fullPath,
    }
  }

  const parts = activePath.split('/').filter(Boolean)
  return {
    isExternal: false,
    rootLabel: workspaceName(directory),
    segments: parts.map((label, index) => index === parts.length - 1
      ? { label, isCurrent: true }
      : { label, folderPath: parts.slice(0, index + 1).join('/'), isCurrent: false }),
    fullPath,
  }
}

export function isMarkdownFile(path: string, language?: string): boolean {
  return language?.toLowerCase() === 'markdown' || /\.(?:md|markdown|mdx)$/i.test(path)
}

/**
 * Splits highlight.js markup into independent lines. A span left open at a
 * newline is closed there and reopened on the next line, preserving nested
 * highlighting without coupling line-number heights to wrapped code.
 */
export function splitHighlightedLines(html: string): string[] {
  const lines: string[] = []
  const openSpans: string[] = []
  let current = ''
  let cursor = 0

  while (cursor < html.length) {
    const newline = html.indexOf('\n', cursor)
    const tagStart = html.indexOf('<', cursor)
    if (newline >= 0 && (tagStart < 0 || newline < tagStart)) {
      current += html.slice(cursor, newline)
      current += '</span>'.repeat(openSpans.length)
      lines.push(current)
      current = openSpans.join('')
      cursor = newline + 1
      continue
    }
    if (tagStart < 0) {
      current += html.slice(cursor)
      break
    }

    current += html.slice(cursor, tagStart)
    const tagEnd = html.indexOf('>', tagStart + 1)
    if (tagEnd < 0) {
      current += html.slice(tagStart)
      cursor = html.length
      break
    }
    const tag = html.slice(tagStart, tagEnd + 1)
    current += tag
    if (/^<span\b/i.test(tag) && !/\/>$/.test(tag)) openSpans.push(tag)
    else if (/^<\/span\s*>$/i.test(tag)) openSpans.pop()
    cursor = tagEnd + 1
  }

  if (current || !lines.length || html.endsWith('\n')) lines.push(current)
  return lines
}
