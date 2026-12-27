const STORAGE_KEY = 'slimebot.imageDimensions.v1'
const MAX_ENTRIES = 500

export interface ImageDimensions {
  w: number
  h: number
}

let cache: Map<string, ImageDimensions> | null = null
let saveTimer: ReturnType<typeof setTimeout> | undefined

function loadCache(): Map<string, ImageDimensions> {
  if (cache) return cache
  cache = new Map()
  if (typeof window === 'undefined') return cache
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY)
    if (!raw) return cache
    const parsed = JSON.parse(raw) as unknown
    if (!Array.isArray(parsed)) return cache
    for (const entry of parsed) {
      if (
        Array.isArray(entry)
        && typeof entry[0] === 'string'
        && typeof entry[1] === 'number'
        && typeof entry[2] === 'number'
        && entry[1] > 0
        && entry[2] > 0
      ) {
        cache.set(entry[0], { w: entry[1], h: entry[2] })
      }
    }
  } catch {
    // Ignore storage errors (private mode, quota, corrupt data).
  }
  return cache
}

function scheduleSave() {
  if (typeof window === 'undefined') return
  if (saveTimer !== undefined) return
  saveTimer = setTimeout(() => {
    saveTimer = undefined
    if (!cache) return
    try {
      const serialized = Array.from(cache.entries()).map(([k, v]) => [k, v.w, v.h])
      window.localStorage.setItem(STORAGE_KEY, JSON.stringify(serialized))
    } catch {
      // Ignore storage quota errors.
    }
  }, 400)
}

export function normalizeImageDimensionKey(src: string): string {
  if (!src) return ''
  // Strip preview width query so thumbnail and original share one cache entry.
  return src.replace(/([?&])w=\d+(&?)/, (_, prefix: string, trailing: string) => {
    if (prefix === '?' && trailing) return '?'
    if (prefix === '&' && trailing) return '&'
    return ''
  })
}

export function getCachedImageDimensions(src: string): ImageDimensions | null {
  const key = normalizeImageDimensionKey(src)
  if (!key) return null
  return loadCache().get(key) ?? null
}

export function recordImageDimensions(src: string, width: number, height: number): void {
  const key = normalizeImageDimensionKey(src)
  if (!key || !Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) return
  const w = Math.round(width)
  const h = Math.round(height)
  const map = loadCache()
  const existing = map.get(key)
  if (existing && existing.w === w && existing.h === h) return
  if (existing) map.delete(key)
  map.set(key, { w, h })
  while (map.size > MAX_ENTRIES) {
    const oldest = map.keys().next().value
    if (oldest === undefined) break
    map.delete(oldest)
  }
  scheduleSave()
}

export function computeFittedImageSize(
  naturalWidth: number,
  naturalHeight: number,
  maxWidth: number,
  maxHeight: number,
): { width: number; height: number } {
  const scale = Math.min(1, maxWidth / naturalWidth, maxHeight / naturalHeight)
  return {
    width: Math.max(1, Math.round(naturalWidth * scale)),
    height: Math.max(1, Math.round(naturalHeight * scale)),
  }
}
