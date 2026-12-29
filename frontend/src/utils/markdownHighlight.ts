import DOMPurify from 'dompurify'
import type { ObjectDirective } from 'vue'

// Keep only one job inside the worker so unmounted replies can drop their backlog.
const pending = new Set<HTMLElement>()
let worker: Worker | undefined
let active: HTMLElement | undefined

function stopWorker() {
  worker?.terminate()
  worker = undefined
  active = undefined
}

function runNext() {
  if (active || !pending.size) return
  const target = pending.values().next().value!
  pending.delete(target)
  active = target
  const code = target.textContent ?? ''
  try {
    const current = worker ??= new Worker(new URL('./markdownHighlight.worker.ts', import.meta.url), { type: 'module' })
    current.onmessage = ({ data }: MessageEvent<string | null>) => {
      if (current !== worker || target !== active) return
      active = undefined
      current.onmessage = null
      try {
        if (!data || !target.isConnected || target.textContent !== code) return
        const fragment = DOMPurify.sanitize(data, {
          ALLOWED_TAGS: ['span'], ALLOWED_ATTR: ['class'], ALLOW_DATA_ATTR: false,
          RETURN_DOM_FRAGMENT: true,
        })
        if (fragment.textContent === code) target.replaceChildren(fragment)
      } finally {
        runNext()
      }
    }
    current.onerror = current.onmessageerror = () => {
      if (current !== worker) return
      stopWorker()
      pending.clear()
    }
    current.postMessage({ code, language: target.dataset.highlightLang })
  } catch {
    stopWorker()
    pending.clear()
  }
}

const cleanups = new WeakMap<HTMLElement, () => void>()

function schedule(root: HTMLElement) {
  const targets = root.querySelectorAll<HTMLElement>('pre > code > span[data-highlight-lang]')
  if (!targets.length || typeof Worker === 'undefined') return
  // Prepending older pages must not queue all their offscreen code ahead of visible blocks.
  const observer = typeof IntersectionObserver === 'function' ? new IntersectionObserver(entries => {
    if (cleanups.get(root) !== cleanup) return
    for (const entry of entries) {
      if (!entry.isIntersecting) continue
      observer?.unobserve(entry.target)
      pending.add(entry.target as HTMLElement)
    }
    runNext()
  }, { rootMargin: '200px' }) : undefined
  targets.forEach(target => {
    if (observer) observer.observe(target)
    else pending.add(target)
  })
  const cleanup = () => {
    observer?.disconnect()
    cleanups.delete(root)
    targets.forEach(target => {
      pending.delete(target)
      if (active === target) stopWorker()
    })
    // Let Vue finish removing old rows before starting another expensive job.
    queueMicrotask(runNext)
  }
  cleanups.set(root, cleanup)
  if (!observer) queueMicrotask(runNext)
}

export const vMarkdownHighlight: ObjectDirective<HTMLElement, boolean> = {
  mounted(el, { value }) {
    if (value) schedule(el)
  },
  updated(el, { value, oldValue }, vnode, previous) {
    if (value === oldValue && vnode.props?.innerHTML === previous?.props?.innerHTML) return
    cleanups.get(el)?.()
    if (value) schedule(el)
  },
  beforeUnmount(el) {
    cleanups.get(el)?.()
  },
}
