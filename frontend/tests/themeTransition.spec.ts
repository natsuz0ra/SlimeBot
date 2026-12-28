import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { computeThemeRevealRadius, resolveThemeTransitionOrigin, useTheme } from '../src/composables/useTheme'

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
  const originalAnimate = document.documentElement.animate

  beforeEach(() => {
    localStorage.clear()
    document.documentElement.className = ''
    Object.defineProperty(window, 'innerWidth', { value: 1200, configurable: true })
    Object.defineProperty(window, 'innerHeight', { value: 800, configurable: true })
    mockMatchMedia({ dark: false, reducedMotion: false })
  })

  afterEach(() => {
    document.startViewTransition = originalStartViewTransition
    document.documentElement.animate = originalAnimate
    document.documentElement.className = ''
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('resolves origin from element center and computes radius to farthest corner', () => {
    const button = createFakeButton({ left: 10, top: 750, width: 36, height: 36 })
    const origin = resolveThemeTransitionOrigin(button)
    expect(origin).toEqual({ x: 28, y: 768 })
    expect(computeThemeRevealRadius(origin!, 1200, 800)).toBeCloseTo(Math.hypot(1200 - 28, 768), 5)
  })

  it('runs a circular view transition centered on the clicked sidebar button', async () => {
    const ready = deferred<void>()
    const finished = deferred<void>()
    const animate = vi.fn()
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
    document.documentElement.animate = animate

    const { init, toggleTheme, isDark, isThemeTransitioning } = useTheme()
    localStorage.setItem('slimebot:theme', 'light')
    init()
    expect(isDark.value).toBe(false)

    const button = createFakeButton({ left: 20, top: 740, width: 36, height: 36 })
    const event = { currentTarget: button, clientX: 25, clientY: 745 } as unknown as MouseEvent
    toggleTheme(event)

    expect(startViewTransition).toHaveBeenCalledTimes(1)
    expect(document.documentElement.classList.contains('theme-circle-transition')).toBe(true)
    expect(document.documentElement.classList.contains('theme-switching')).toBe(false)
    expect(isThemeTransitioning.value).toBe(true)

    await Promise.resolve()
    expect(isDark.value).toBe(true)
    expect(document.documentElement.classList.contains('dark')).toBe(true)

    ready.resolve()
    await ready.promise
    await Promise.resolve()

    const expectedRadius = Math.hypot(1200 - 38, 758)
    expect(animate).toHaveBeenCalledWith(
      {
        clipPath: [
          'circle(0px at 38px 758px)',
          `circle(${expectedRadius}px at 38px 758px)`,
        ],
      },
      expect.objectContaining({
        pseudoElement: '::view-transition-new(root)',
        fill: 'both',
      }),
    )

    finished.resolve()
    await finished.promise
    await Promise.resolve()
    expect(document.documentElement.classList.contains('theme-circle-transition')).toBe(false)
    expect(isThemeTransitioning.value).toBe(false)
  })

  it('runs a circular transition from the settings theme selector and skips when resolved theme is unchanged', async () => {
    const ready = deferred<void>()
    const finished = deferred<void>()
    const animate = vi.fn()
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
    document.documentElement.animate = animate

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
    expect(animate).toHaveBeenCalledWith(
      {
        clipPath: [
          'circle(0px at 700px 220px)',
          `circle(${Math.hypot(700, 800 - 220)}px at 700px 220px)`,
        ],
      },
      expect.objectContaining({ pseudoElement: '::view-transition-new(root)' }),
    )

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

  it('skips an in-flight view transition when toggled again rapidly', async () => {
    const firstReady = deferred<void>()
    const firstFinished = deferred<void>()
    const secondReady = deferred<void>()
    const secondFinished = deferred<void>()
    const skipFirst = vi.fn()
    const animate = vi.fn()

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
    document.documentElement.animate = animate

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
    expect(animate).not.toHaveBeenCalled()

    secondReady.resolve()
    await secondReady.promise
    await Promise.resolve()
    expect(animate).toHaveBeenCalledTimes(1)

    secondFinished.resolve()
    await secondFinished.promise
    await Promise.resolve()
    expect(document.documentElement.classList.contains('theme-circle-transition')).toBe(false)
    expect(isThemeTransitioning.value).toBe(false)
  })

  it('falls back to lightweight theme-switching when a maximized terminal is open', () => {
    vi.useFakeTimers()
    const startViewTransition = vi.fn()
    document.startViewTransition = startViewTransition

    const terminal = document.createElement('div')
    terminal.className = 'terminal-slot maximized'
    document.body.appendChild(terminal)

    try {
      const { init, toggleTheme, isDark, THEME_TRANSITION_DURATION_MS } = useTheme()
      localStorage.setItem('slimebot:theme', 'light')
      init()

      toggleTheme({ x: 30, y: 760 })
      expect(startViewTransition).not.toHaveBeenCalled()
      expect(isDark.value).toBe(true)
      expect(document.documentElement.classList.contains('theme-switching')).toBe(true)

      vi.advanceTimersByTime(THEME_TRANSITION_DURATION_MS)
      expect(document.documentElement.classList.contains('theme-switching')).toBe(false)
    } finally {
      terminal.remove()
      vi.useRealTimers()
    }
  })
})
