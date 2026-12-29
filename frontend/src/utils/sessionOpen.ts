import { nextTick } from 'vue'

// Only retain the last sample in DevTools. Never attach session IDs or content.
function record(phase: string, start: number, end = performance.now()) {
  const name = 'slimebot.session.' + phase
  performance.clearMeasures(name)
  performance.measure(name, { start, end })
}

export function measureSessionOpen() {
  const start = performance.now()
  let received = start
  return {
    received() { received = performance.now() },
    render(signal: AbortSignal, afterPaint: () => void) {
      if (typeof requestAnimationFrame !== 'function') return afterPaint()
      const built = performance.now()
      void nextTick(() => {
        if (signal.aborted) return
        const patched = performance.now()
        // The second frame is a proxy for a paint opportunity, not GPU presentation.
        requestAnimationFrame(() => {
          if (signal.aborted) return
          requestAnimationFrame(() => {
            if (signal.aborted) return
            record('open-to-frame', start)
            record('request', start, received)
            record('build', received, built)
            record('vue', built, patched)
            afterPaint()
          })
        })
      })
    },
  }
}

// Give scrolling and user-initiated pagination priority between small batches.
export function scheduleHistoryFill(
  signal: AbortSignal,
  remaining: () => number,
  load: (limit: number) => Promise<boolean>,
  done: () => void,
) {
  if (signal.aborted || remaining() <= 0) return done()
  const run = () => {
    signal.removeEventListener('abort', cancel)
    if (signal.aborted) return
    const count = remaining()
    if (count <= 0) return done()
    void load(Math.min(count, 7)).then(added => {
      if (added) scheduleHistoryFill(signal, remaining, load, done)
      else done()
    }).catch(() => {
      // Keep the existing cursor available to viewport fill or manual pagination.
      done()
    })
  }
  const idle = typeof window.requestIdleCallback === 'function'
  const handle = idle ? window.requestIdleCallback(run, { timeout: 800 }) : window.setTimeout(run, 80)
  const cancel = () => idle ? window.cancelIdleCallback(handle) : window.clearTimeout(handle)
  signal.addEventListener('abort', cancel, { once: true })
}
