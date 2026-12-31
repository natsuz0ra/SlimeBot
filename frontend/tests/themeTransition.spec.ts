import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  computeThemeRevealGeometry,
  computeThemeRevealRadius,
  deferUntilThemeTransitionReady,
  resolveThemeTransitionOrigin,
  useTheme,
} from '../src/composables/useTheme'
import { enableTerminalWebGL } from '../src/utils/terminalRenderer'
import type { Terminal } from '@xterm/xterm'

function readRevealCSS(): string {
  const styleEl = document.getElementById('slimebot-theme-reveal-style')
  if (styleEl?.textContent) return styleEl.textContent
  const sheets = document.adoptedStyleSheets ?? []
  return sheets
    .map(sheet => Array.from(sheet.cssRules, rule => rule.cssText).join('\n'))
    .join('\n')
}

describe('maximized terminal renderer', () => {
  afterEach(() => vi.doUnmock('@xterm/addon-webgl'))

  it('ignores stale tabs and releases the renderer on context loss', async () => {
    const dispose = vi.fn()
    let loseContext!: () => void
    vi.doMock('@xterm/addon-webgl', () => ({
      WebglAddon: class {
        dispose = dispose
        onContextLoss(listener: () => void) { loseContext = listener }
      },
    }))
    const loadAddon = vi.fn()
    const terminal = { loadAddon } as unknown as Terminal
    await enableTerminalWebGL(terminal, () => false)
    expect(loadAddon).not.toHaveBeenCalled()
    await enableTerminalWebGL(terminal, () => true)
    expect(loadAddon).toHaveBeenCalledOnce()
    loseContext()
    expect(dispose).toHaveBeenCalledOnce()
  })

  it('cleans up a partially activated addon when WebGL is unavailable', async () => {
    const dispose = vi.fn()
    vi.doMock('@xterm/addon-webgl', () => ({
      WebglAddon: class {
        dispose = dispose
        onContextLoss() {}
      },
    }))
    const terminal = { loadAddon() { throw new Error('WebGL unavailable') } } as unknown as Terminal
    await enableTerminalWebGL(terminal, () => true)
    expect(dispose).toHaveBeenCalledOnce()
  })
})

interface Deferred<T = void> {
  promise: Promise<T>
  resolve: (value: T | PromiseLike<T>) => void
  reject: (reason?: unknown) => void
}

function deferred<T = void>(): Deferred<T> {
  let resolve!: (value: T | PromiseLike<T>) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function mockMatchMedia(opts: { dark?: boolean; reducedMotion?: boolean } = {}) {
  const listeners = new Map<string, Set<() => void>>()
  const stub = vi.fn((query: string) => ({
    matches: query.includes('prefers-reduced-motion')
      ? Boolean(opts.reducedMotion)
      : query.includes('prefers-color-scheme: dark')
        ? Boolean(opts.dark)
        : false,
    media: query,
    onchange: null,
    addEventListener: (_event: string, cb: () => void) => {
      if (!listeners.has(query)) listeners.set(query, new Set())
      listeners.get(query)!.add(cb)
    },
    removeEventListener: (_event: string, cb: () => void) => {
      listeners.get(query)?.delete(cb)
    },
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }))
  vi.stubGlobal('matchMedia', stub)
  return stub
}

function createFakeButton(rect: { left: number; top: number; width: number; height: number }) {
  const button = document.createElement('button')
  button.getBoundingClientRect = () => ({
    ...rect,
    right: rect.left + rect.width,
    bottom: rect.top + rect.height,
    x: rect.left,
    y: rect.top,
    toJSON: () => ({}),
  })
  return button
}

describe('useTheme circular reveal transition', () => {
  const originalStartViewTransition = document.startViewTransition

  beforeEach(() => {
    localStorage.clear()
    document.documentElement.className = ''
    Object.defineProperty(window, 'innerWidth', { value: 1200, configurable: true })
    Object.defineProperty(window, 'innerHeight', { value: 800, configurable: true })
    mockMatchMedia({ dark: false, reducedMotion: false })
  })

  afterEach(() => {
    document.startViewTransition = originalStartViewTransition
    document.documentElement.className = ''
    document.documentElement.style.removeProperty('background-color')
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('resolves origin from element center (even for MouseEvent with x/y=0) and computes percentage reveal geometry', () => {
    const button = createFakeButton({ left: 10, top: 750, width: 36, height: 36 })
    const origin = resolveThemeTransitionOrigin(button)
    expect(origin).toEqual({ x: 28, y: 768 })
    expect(resolveThemeTransitionOrigin({ currentTarget: button, x: 0, y: 0, clientX: 0, clientY: 0 } as unknown as MouseEvent)).toEqual({
      x: 28,
      y: 768,
    })
    const radius = computeThemeRevealRadius(origin!, 1200, 800)
    expect(radius).toBeCloseTo(Math.hypot(1200 - 28, 768), 5)
    const geom = computeThemeRevealGeometry(origin!, 1200, 800)
    expect(geom.originXPercent).toBeCloseTo((28 / 1200) * 100, 5)
    expect(geom.originYPercent).toBeCloseTo((768 / 800) * 100, 5)
    expect(geom.radiusPercent).toBeCloseTo(((radius + 1) / (Math.hypot(1200, 800) / Math.SQRT2)) * 100, 5)
  })

  it('runs a circular view transition centered on the clicked sidebar button and clears capture class before animation', async () => {
    const ready = deferred<void>()
    const finished = deferred<void>()
    let updateDone!: Promise<void>
    const startViewTransition = vi.fn((cb: () => void | Promise<void>) => {
      updateDone = Promise.resolve(cb())
      return {
        ready: ready.promise,
        finished: finished.promise,
        updateCallbackDone: updateDone,
        skipTransition: vi.fn(),
      } as unknown as ViewTransition
    })
    document.startViewTransition = startViewTransition

    const { init, toggleTheme, isDark, isThemeTransitioning } = useTheme()
    localStorage.setItem('slimebot:theme', 'light')
    init()
    expect(isDark.value).toBe(false)

    const button = createFakeButton({ left: 20, top: 740, width: 36, height: 36 })
    const event = { currentTarget: button, clientX: 25, clientY: 745 } as unknown as MouseEvent
    toggleTheme(event)

    expect(startViewTransition).toHaveBeenCalledTimes(1)
    expect(document.documentElement.classList.contains('theme-circle-transition')).toBe(true)
    expect(document.documentElement.classList.contains('theme-circle-capturing')).toBe(true)
    expect(document.documentElement.classList.contains('theme-switching')).toBe(false)
    expect(isThemeTransitioning.value).toBe(true)

    await updateDone
    expect(isDark.value).toBe(true)
    expect(document.documentElement.classList.contains('dark')).toBe(true)
    expect(document.documentElement.classList.contains('theme-circle-capturing')).toBe(false)

    ready.resolve()
    await ready.promise
    await Promise.resolve()

    const geom = computeThemeRevealGeometry({ x: 38, y: 758 }, 1200, 800)
    const expectedOrigin = `${geom.originXPercent.toFixed(4)}% ${geom.originYPercent.toFixed(4)}%`
    const css = readRevealCSS()
    expect(css).toContain(`circle(0% at ${expectedOrigin})`)
    expect(css).toContain(`circle(${geom.radiusPercent.toFixed(4)}% at ${expectedOrigin})`)
    expect(css).toContain('animation-duration: 400ms')
    expect(document.documentElement.style.getPropertyValue('--theme-reveal-origin')).toBe('')
    expect(document.documentElement.style.getPropertyValue('--theme-reveal-radius')).toBe('')
    expect(document.documentElement.style.getPropertyValue('--theme-reveal-duration')).toBe('')
    expect(document.documentElement.style.getPropertyValue('--theme-previous-bg')).toBe('')

    finished.resolve()
    await finished.promise
    await Promise.resolve()
    expect(document.documentElement.classList.contains('theme-circle-transition')).toBe(false)
    expect(document.documentElement.classList.contains('theme-circle-capturing')).toBe(false)
    expect(isThemeTransitioning.value).toBe(false)
  })

  it('runs a circular transition from the settings theme selector and skips when resolved theme is unchanged', async () => {
    const ready = deferred<void>()
    const finished = deferred<void>()
    const startViewTransition = vi.fn((cb: () => void | Promise<void>) => {
      void Promise.resolve(cb())
      return {
        ready: ready.promise,
        finished: finished.promise,
        updateCallbackDone: Promise.resolve(),
        skipTransition: vi.fn(),
      } as unknown as ViewTransition
    })
    document.startViewTransition = startViewTransition

    const { init, setThemePreference, themePreference } = useTheme()
    localStorage.setItem('slimebot:theme', 'system')
    init()

    const selectEl = createFakeButton({ left: 600, top: 200, width: 200, height: 40 })

    // System is light, switching to explicit light does not visually change theme.
    setThemePreference('light', { origin: selectEl })
    expect(themePreference.value).toBe('light')
    expect(localStorage.getItem('slimebot:theme')).toBe('light')
    expect(startViewTransition).not.toHaveBeenCalled()

    // Switching from light to dark animates from the settings select center (700, 220).
    setThemePreference('dark', { origin: selectEl })
    expect(startViewTransition).toHaveBeenCalledTimes(1)

    ready.resolve()
    await ready.promise
    await Promise.resolve()
    const geom = computeThemeRevealGeometry({ x: 700, y: 220 }, 1200, 800)
    const expectedOrigin = `${geom.originXPercent.toFixed(4)}% ${geom.originYPercent.toFixed(4)}%`
    const css = readRevealCSS()
    expect(css).toContain(`circle(0% at ${expectedOrigin})`)
    expect(css).toContain(`circle(${geom.radiusPercent.toFixed(4)}% at ${expectedOrigin})`)

    finished.resolve()
    await finished.promise
  })

  it('respects prefers-reduced-motion and skips circular animation', () => {
    mockMatchMedia({ dark: false, reducedMotion: true })
    const startViewTransition = vi.fn()
    document.startViewTransition = startViewTransition

    const { init, toggleTheme, isDark } = useTheme()
    localStorage.setItem('slimebot:theme', 'light')
    init()

    toggleTheme({ x: 30, y: 760 })
    expect(startViewTransition).not.toHaveBeenCalled()
    expect(isDark.value).toBe(true)
    expect(document.documentElement.classList.contains('dark')).toBe(true)
    expect(document.documentElement.classList.contains('theme-circle-transition')).toBe(false)
    expect(document.documentElement.classList.contains('theme-switching')).toBe(false)
  })

  it('keeps the circular reveal in a streaming chat and defers sandbox theme updates until ready', async () => {
    const live = document.createElement('section')
    live.className = 'messages-section'
    live.dataset.streaming = 'true'
    live.innerHTML = '<iframe class="html-render-frame"></iframe>'
    document.body.appendChild(live)
    const ready = deferred<void>()
    const finished = deferred<void>()
    const applySandboxTheme = vi.fn()
    let done!: Promise<void>
    document.startViewTransition = vi.fn((update: () => Promise<void>) => {
      done = update()
      return { ready: ready.promise, updateCallbackDone: done, finished: finished.promise, skipTransition: vi.fn() }
    }) as unknown as typeof document.startViewTransition
    const { init, toggleTheme } = useTheme()
    try {
      init()
      toggleTheme({ x: 30, y: 760 })
      expect(document.startViewTransition).toHaveBeenCalledOnce()
      expect(deferUntilThemeTransitionReady(applySandboxTheme)).toBe(true)
      await done
      expect(document.documentElement.classList.contains('theme-circle-capturing')).toBe(false)
      expect(applySandboxTheme).not.toHaveBeenCalled()
      ready.resolve()
      await ready.promise
      await Promise.resolve()
      expect(applySandboxTheme).toHaveBeenCalledOnce()
      expect(deferUntilThemeTransitionReady(applySandboxTheme)).toBe(false)
      finished.resolve()
      await finished.promise
    } finally {
      live.remove()
      init()
    }
  })

  it('falls back to theme-switching class when startViewTransition is unavailable', () => {
    vi.useFakeTimers()
    document.startViewTransition = undefined as unknown as typeof document.startViewTransition

    const { init, toggleTheme, isDark, THEME_TRANSITION_DURATION_MS } = useTheme()
    localStorage.setItem('slimebot:theme', 'light')
    init()

    toggleTheme({ x: 30, y: 760 })
    expect(isDark.value).toBe(true)
    expect(document.documentElement.classList.contains('theme-switching')).toBe(true)

    vi.advanceTimersByTime(THEME_TRANSITION_DURATION_MS)
    expect(document.documentElement.classList.contains('theme-switching')).toBe(false)
    vi.useRealTimers()
  })

  it('keeps the previous background and caption until the reveal finishes without mutating root custom properties', async () => {
    const setTitleBarTheme = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('slimebotDesktop', { platform: 'win32', setTitleBarTheme })
    const finished = deferred<void>()
    document.startViewTransition = vi.fn((update: () => Promise<void>) => {
      const ready = update()
      return { ready, finished: finished.promise, updateCallbackDone: ready, skipTransition: vi.fn() }
    }) as unknown as typeof document.startViewTransition
    const { init, toggleTheme } = useTheme()
    localStorage.setItem('slimebot:theme', 'dark')
    init()
    setTitleBarTheme.mockClear()
    const root = document.documentElement
    root.style.backgroundColor = 'rgb(19, 19, 22)'
    toggleTheme({ x: 30, y: 760 })
    expect(readRevealCSS()).toContain('background-color: rgb(19, 19, 22)')
    expect(root.style.getPropertyValue('--theme-previous-bg')).toBe('')
    await Promise.resolve()
    expect(setTitleBarTheme).not.toHaveBeenCalled()
    finished.resolve()
    await finished.promise
    expect(setTitleBarTheme).toHaveBeenCalledOnce()
    expect(setTitleBarTheme).toHaveBeenCalledWith('light')
    expect(root.classList.contains('theme-circle-transition')).toBe(false)
    expect(root.classList.contains('theme-circle-capturing')).toBe(false)
  })

  it('skips an in-flight view transition when toggled again rapidly', async () => {
    const firstReady = deferred<void>()
    const firstFinished = deferred<void>()
    const secondReady = deferred<void>()
    const secondFinished = deferred<void>()
    const skipFirst = vi.fn()

    let call = 0
    document.startViewTransition = vi.fn((cb: () => void | Promise<void>) => {
      void Promise.resolve(cb())
      call++
      if (call === 1) {
        return {
          ready: firstReady.promise,
          finished: firstFinished.promise,
          updateCallbackDone: Promise.resolve(),
          skipTransition: skipFirst,
        } as unknown as ViewTransition
      }
      return {
        ready: secondReady.promise,
        finished: secondFinished.promise,
        updateCallbackDone: Promise.resolve(),
        skipTransition: vi.fn(),
      } as unknown as ViewTransition
    })

    const { init, toggleTheme, isThemeTransitioning } = useTheme()
    localStorage.setItem('slimebot:theme', 'light')
    init()

    toggleTheme({ x: 30, y: 760 })
    await Promise.resolve()
    toggleTheme({ x: 30, y: 760 })
    await Promise.resolve()

    expect(skipFirst).toHaveBeenCalledTimes(1)

    // Resolving the stale first transition must not clear the active second transition.
    firstReady.resolve()
    firstFinished.resolve()
    await firstFinished.promise
    await Promise.resolve()
    expect(document.documentElement.classList.contains('theme-circle-transition')).toBe(true)
    expect(isThemeTransitioning.value).toBe(true)
    expect(readRevealCSS()).toContain('circle(0% at 2.5000% 95.0000%)')

    secondReady.resolve()
    await secondReady.promise
    await Promise.resolve()
    expect(document.startViewTransition).toHaveBeenCalledTimes(2)

    secondFinished.resolve()
    await secondFinished.promise
    await Promise.resolve()
    expect(document.documentElement.classList.contains('theme-circle-transition')).toBe(false)
    expect(document.documentElement.classList.contains('theme-circle-capturing')).toBe(false)
    expect(isThemeTransitioning.value).toBe(false)
  })

  it('starts a fresh reveal on every switch without leaving maximized terminal mode', async () => {
    const terminal = document.createElement('div')
    terminal.className = 'terminal-slot maximized'
    document.body.appendChild(terminal)
    const root = document.documentElement
    try {
      const { init, toggleTheme, isDark, isThemeTransitioning } = useTheme()
      localStorage.setItem('slimebot:theme', 'light')
      init()
      for (let i = 0; i < 6; i++) {
        const finished = deferred<void>()
        let updateDone!: Promise<void>
        document.startViewTransition = vi.fn((update: () => Promise<void>) => {
          // The browser must see the animation when it creates the pseudo-element.
          const css = readRevealCSS()
          expect(css).toContain('circle(0% at 2.5000% 95.0000%)')
          expect(css).toContain('animation-duration: 400ms')
          updateDone = update()
          return { ready: updateDone, finished: finished.promise, updateCallbackDone: updateDone, skipTransition: vi.fn() }
        }) as unknown as typeof document.startViewTransition
        toggleTheme({ x: 30, y: 760 })
        expect(document.startViewTransition).toHaveBeenCalledOnce()
        expect(root.classList.contains('theme-circle-transition')).toBe(true)
        expect(isDark.value).toBe(i % 2 === 0)
        await updateDone
        expect(root.classList.contains('theme-circle-capturing')).toBe(false)
        finished.resolve()
        await finished.promise
        expect(root.classList.contains('theme-circle-transition')).toBe(false)
        expect(isThemeTransitioning.value).toBe(false)
      }
    } finally {
      terminal.remove()
    }
  })

  it('keeps compositor clip-path hint and smooth easing in base.css', () => {
    const baseCSS = readFileSync(resolve(__dirname, '../src/styles/base.css'), 'utf8')
    expect(baseCSS).toContain('will-change: clip-path;')
    expect(baseCSS).toContain('cubic-bezier(0.4, 0, 0.2, 1) both;')
    expect(baseCSS).toContain('background-color: var(--bg-main);')
  })
})
