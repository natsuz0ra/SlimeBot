export interface LocalFileTarget {
  path: string
  lineStart?: number
  lineEnd?: number
}

export function decodeFileUrlToPath(rawUrl: string): string | undefined {
  try {
    const url = new URL(rawUrl)
    if (url.protocol !== 'file:') return
    const pathname = decodeURIComponent(url.pathname)
    if (url.hostname) return `//${url.hostname}${pathname}`
    return pathname.replace(/^\/(?=[a-z]:\/)/i, '')
  } catch {
    return undefined
  }
}

export function parseLocalFileLink(href: string, allowDirectory = false): LocalFileTarget | undefined {
  const target = href.trim()
  if (!target || /^(?:#|\/\/|(?:https?|mailto|tel|javascript|vbscript|data):)/i.test(target)) return

  const fileUrl = /^file:\/\//i.test(target)
  const fragmentStart = target.indexOf('#')
  const destination = fragmentStart < 0 ? target : target.slice(0, fragmentStart)
  const lines = fragmentStart >= 0
    ? /^#L(\d+)(?:-L?(\d+))?$/i.exec(target.slice(fragmentStart))
    : !fileUrl ? /:(\d+)(?:-(\d+))?$/.exec(target) : null
  if (fragmentStart >= 0 && !lines) return

  const rawPath = lines && fragmentStart < 0 ? destination.slice(0, lines.index) : destination
  if (!rawPath || rawPath.includes('?')) return
  let path: string | undefined
  try {
    path = fileUrl ? decodeFileUrlToPath(rawPath) : decodeURIComponent(rawPath)
  } catch {
    return undefined
  }
  if (!path || /[\x00-\x1f\x7f]/.test(path)) return
  path = path.replace(/\\/g, '/')
  const checkedPath = allowDirectory && !lines ? path.replace(/\/+$/, '') : path
  const pathWithoutDrive = checkedPath.replace(/^[a-z]:\//i, '/')
  if (!pathWithoutDrive) return
  if (pathWithoutDrive.includes(':') || (!fileUrl && path.startsWith('//')) || /(?:^|\/)\.{0,2}$/.test(checkedPath)) return

  if (!lines) return { path }
  const lineStart = Number(lines[1])
  const lineEnd = lines[2] === undefined ? undefined : Number(lines[2])
  if (!Number.isSafeInteger(lineStart) || lineStart < 1) return
  if (lineEnd !== undefined && (!Number.isSafeInteger(lineEnd) || lineEnd < lineStart)) return
  return lineEnd === undefined ? { path, lineStart } : { path, lineStart, lineEnd }
}
