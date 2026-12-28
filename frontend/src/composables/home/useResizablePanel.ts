import { onUnmounted, ref } from 'vue'

export interface ResizablePanelOptions {
  storageKey: string
  defaultWidth: number
  minWidth: number
  maxWidth: () => number
  edge: 'left' | 'right'
  onResizeStart?: () => void
}

function clampWidth(value: number, min: number, max: number) {
  const safeMax = Math.max(min, max)
  return Math.min(safeMax, Math.max(min, Math.round(value)))
}

function readStoredWidth(key: string): number | null {
  if (typeof window === 'undefined') return null
  try {
    const raw = window.localStorage.getItem(key)
    if (!raw) return null
    const parsed = Number(raw)
    return Number.isFinite(parsed) && parsed > 0 ? parsed : null
  } catch {
    return null
  }
}

function writeStoredWidth(key: string, value: number | null) {
  if (typeof window === 'undefined') return
  const normalized = value === null ? null : Math.round(value)
  void window.slimebotDesktop?.setPanelWidth?.(key, normalized).catch(() => {})
  try {
    if (normalized === null) window.localStorage.removeItem(key)
    else window.localStorage.setItem(key, String(normalized))
  } catch {
    // Ignore storage quota or private mode errors.
  }
}

export function useResizablePanel(options: ResizablePanelOptions) {
  let preferredWidth = readStoredWidth(options.storageKey) ?? options.defaultWidth
  let interacted = false
  const width = ref(clampWidth(preferredWidth, options.minWidth, options.maxWidth()))
  // Desktop loopback ports change across launches, so localStorage alone cannot restore the layout.
  if (typeof window !== 'undefined') {
    void window.slimebotDesktop?.getPanelWidth?.(options.storageKey).then(saved => {
      if (interacted || saved === null || !Number.isFinite(saved) || saved <= 0) return
      preferredWidth = saved
      clampToViewport()
    }).catch(() => {})
  }
  const resizing = ref(false)
  let cleanupListeners: (() => void) | null = null

  function stopResize() {
    const cleanup = cleanupListeners
    cleanupListeners = null
    cleanup?.()
  }

  function startResize(event: PointerEvent, currentRenderedWidth?: number) {
    if (event.button !== 0) return
    interacted = true
    event.preventDefault()
    stopResize()

    const handle = event.currentTarget instanceof Element ? event.currentTarget : null
    const pointerId = event.pointerId
    handle?.setPointerCapture(pointerId)
    const startX = event.clientX
    const baseWidth = typeof currentRenderedWidth === 'number' && currentRenderedWidth > 0
      ? currentRenderedWidth
      : width.value
    width.value = clampWidth(baseWidth, options.minWidth, options.maxWidth())
    options.onResizeStart?.()
    resizing.value = true

    const prevCursor = document.body.style.cursor
    const prevUserSelect = document.body.style.userSelect
    document.body.style.cursor = 'col-resize'
    document.body.style.userSelect = 'none'

    const onMove = (moveEvent: PointerEvent) => {
      if (moveEvent.pointerId !== pointerId) return
      const delta = options.edge === 'right'
        ? moveEvent.clientX - startX
        : startX - moveEvent.clientX
      width.value = clampWidth(baseWidth + delta, options.minWidth, options.maxWidth())
    }

    const endPointer = (endEvent: PointerEvent) => {
      if (endEvent.pointerId === pointerId) stopResize()
    }

    window.addEventListener('pointermove', onMove)
    window.addEventListener('pointerup', endPointer)
    window.addEventListener('pointercancel', endPointer)
    window.addEventListener('blur', stopResize)
    handle?.addEventListener('lostpointercapture', stopResize)
    cleanupListeners = () => {
      window.removeEventListener('pointermove', onMove)
      window.removeEventListener('pointerup', endPointer)
      window.removeEventListener('pointercancel', endPointer)
      window.removeEventListener('blur', stopResize)
      handle?.removeEventListener('lostpointercapture', stopResize)
      if (handle?.hasPointerCapture(pointerId)) handle.releasePointerCapture(pointerId)
      resizing.value = false
      document.body.style.cursor = prevCursor
      document.body.style.userSelect = prevUserSelect
      preferredWidth = width.value
      writeStoredWidth(options.storageKey, preferredWidth)
    }
  }

  function resetWidth() {
    interacted = true
    preferredWidth = options.defaultWidth
    clampToViewport()
    writeStoredWidth(options.storageKey, null)
  }

  function clampToViewport() {
    width.value = clampWidth(resizing.value ? width.value : preferredWidth, options.minWidth, options.maxWidth())
  }

  if (typeof window !== 'undefined') {
    window.addEventListener('resize', clampToViewport)
  }

  onUnmounted(() => {
    stopResize()
    if (typeof window !== 'undefined') {
      window.removeEventListener('resize', clampToViewport)
    }
  })

  return {
    width,
    resizing,
    startResize,
    resetWidth,
  }
}
