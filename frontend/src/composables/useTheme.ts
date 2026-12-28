import { nextTick, ref } from 'vue'

const STORAGE_KEY = 'slimebot:theme'
const THEME_SWITCHING_CLASS = 'theme-switching'
const THEME_CIRCLE_TRANSITION_CLASS = 'theme-circle-transition'
const THEME_CIRCLE_CAPTURING_CLASS = 'theme-circle-capturing'
const THEME_TRANSITION_DURATION_MS = 220
const THEME_CIRCLE_TRANSITION_DURATION_MS = 400
const THEME_CIRCLE_TRANSITION_EASING = 'cubic-bezier(0.4, 0, 0.2, 1)'

export type ThemePreference = 'system' | 'light' | 'dark'
type ResolvedTheme = 'dark' | 'light'

export interface ThemeTransitionOrigin {
  x: number
  y: number
}

export type ThemeTransitionSource =
  | ThemeTransitionOrigin
  | HTMLElement
  | MouseEvent
  | null
  | undefined

export interface ThemeChangeOptions {
  origin?: ThemeTransitionSource
}

function getSystemTheme(): ResolvedTheme {
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

function getInitialThemePreference(): ThemePreference {
  const saved = localStorage.getItem(STORAGE_KEY)
  if (saved === 'dark' || saved === 'light' || saved === 'system') return saved
  return 'system'
}

function resolveTheme(preference: ThemePreference): ResolvedTheme {
  return preference === 'system' ? getSystemTheme() : preference
}

function applyTheme(theme: ResolvedTheme) {
  if (theme === 'dark') {
    document.documentElement.classList.add('dark')
  } else {
    document.documentElement.classList.remove('dark')
  }
}

export function resolveThemeTransitionOrigin(source?: ThemeTransitionSource): ThemeTransitionOrigin | null {
  if (!source) return null
  if ('x' in source && 'y' in source && typeof source.x === 'number' && typeof source.y === 'number') {
    if (Number.isFinite(source.x) && Number.isFinite(source.y)) {
      return { x: source.x, y: source.y }
    }
    return null
  }

  const isHtmlElement = (value: unknown): value is HTMLElement =>
    typeof HTMLElement !== 'undefined' && value instanceof HTMLElement

  const el = isHtmlElement(source)
    ? source
    : 'currentTarget' in source && isHtmlElement(source.currentTarget)
      ? source.currentTarget
      : 'target' in source && isHtmlElement(source.target)
        ? source.target
        : null

  if (el) {
    const rect = el.getBoundingClientRect()
    if (rect.width > 0 || rect.height > 0) {
      return {
        x: rect.left + rect.width / 2,
        y: rect.top + rect.height / 2,
      }
    }
  }

  if ('clientX' in source && 'clientY' in source && (source.clientX !== 0 || source.clientY !== 0)) {
    return { x: source.clientX, y: source.clientY }
  }

  return null
}

export function computeThemeRevealRadius(origin: ThemeTransitionOrigin, width: number, height: number): number {
  return Math.hypot(
    Math.max(origin.x, Math.max(0, width - origin.x)),
    Math.max(origin.y, Math.max(0, height - origin.y)),
  )
}

const themePreference = ref<ThemePreference>('system')
const isDark = ref<boolean>(false)
const isThemeTransitioning = ref<boolean>(false)
let themeTransitionTimer: number | null = null
let activeViewTransition: ViewTransition | null = null
let transitionSeq = 0
let warmupTimer: number | null = null
let viewTransitionWarmedUp = false
let systemThemeMedia: MediaQueryList | null = null
let systemThemeListenerRegistered = false

function prefersReducedMotion() {
  return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
}

function clearThemeTransitionTimer() {
  if (typeof themeTransitionTimer === 'number') {
    window.clearTimeout(themeTransitionTimer)
    themeTransitionTimer = null
  }
}

function setThemeSwitchingClass(active: boolean) {
  if (active) {
    document.documentElement.classList.add(THEME_SWITCHING_CLASS)
    isThemeTransitioning.value = true
    return
  }
  document.documentElement.classList.remove(THEME_SWITCHING_CLASS)
  if (!document.documentElement.classList.contains(THEME_CIRCLE_TRANSITION_CLASS)) {
    isThemeTransitioning.value = false
  }
}

function setThemeCircleClass(active: boolean) {
  if (active) {
    document.documentElement.classList.add(THEME_CIRCLE_TRANSITION_CLASS, THEME_CIRCLE_CAPTURING_CLASS)
    isThemeTransitioning.value = true
    return
  }
  document.documentElement.classList.remove(THEME_CIRCLE_TRANSITION_CLASS, THEME_CIRCLE_CAPTURING_CLASS)
  if (!document.documentElement.classList.contains(THEME_SWITCHING_CLASS)) {
    isThemeTransitioning.value = false
  }
}

function clearWarmupTimer() {
  if (typeof warmupTimer === 'number') {
    window.clearTimeout(warmupTimer)
    warmupTimer = null
  }
}

function scheduleViewTransitionWarmup() {
  if (viewTransitionWarmedUp || typeof window === 'undefined' || prefersReducedMotion()) return
  if (typeof document.startViewTransition !== 'function' || typeof document.documentElement.animate !== 'function') return
  clearWarmupTimer()
  warmupTimer = window.setTimeout(() => {
    warmupTimer = null
    if (viewTransitionWarmedUp || activeViewTransition || prefersReducedMotion()) return
    if (typeof document.startViewTransition !== 'function' || typeof document.documentElement.animate !== 'function') return
    viewTransitionWarmedUp = true
    const seq = ++transitionSeq
    document.documentElement.classList.add(THEME_CIRCLE_TRANSITION_CLASS)
    let transition: ViewTransition
    try {
      transition = document.startViewTransition(() => {})
    } catch {
      document.documentElement.classList.remove(THEME_CIRCLE_TRANSITION_CLASS)
      return
    }
    activeViewTransition = transition
    void transition.ready
      .then(() => {
        if (seq !== transitionSeq) return
        document.documentElement.animate(
          {
            clipPath: ['circle(0px at 0px 0px)', 'circle(1px at 0px 0px)'],
          },
          {
            duration: 1,
            fill: 'both',
            pseudoElement: '::view-transition-new(root)',
          },
        )
      })
      .catch(() => {})
    void transition.finished.finally(() => {
      if (seq !== transitionSeq) return
      activeViewTransition = null
      document.documentElement.classList.remove(THEME_CIRCLE_TRANSITION_CLASS)
    })
  }, 800)
}

function cancelActiveViewTransition() {
  clearWarmupTimer()
  transitionSeq++
  if (activeViewTransition) {
    const previous = activeViewTransition
    activeViewTransition = null
    try {
      previous.skipTransition?.()
    } catch {
      // Ignore already-finished view transitions.
    }
  }
  setThemeCircleClass(false)
}

function startThemeTransition() {
  clearThemeTransitionTimer()

  if (prefersReducedMotion()) {
    setThemeSwitchingClass(false)
    return
  }

  setThemeSwitchingClass(true)
  themeTransitionTimer = window.setTimeout(() => {
    setThemeSwitchingClass(false)
    themeTransitionTimer = null
  }, THEME_TRANSITION_DURATION_MS)
}

function applyResolvedTheme(
  theme: ResolvedTheme,
  options?: { animate?: boolean; force?: boolean; origin?: ThemeTransitionSource },
) {
  const currentTheme: ResolvedTheme = document.documentElement.classList.contains('dark') ? 'dark' : 'light'
  const nextIsDark = theme === 'dark'
  if (!options?.force && currentTheme === theme && isDark.value === nextIsDark) {
    return
  }

  const syncDesktopTitleBar = () => {
    void window.slimebotDesktop?.setTitleBarTheme(theme).catch(() => {})
  }

  const commitTheme = (syncTitleBar = true) => {
    isDark.value = nextIsDark
    applyTheme(theme)
    if (syncTitleBar) syncDesktopTitleBar()
  }

  if (!options?.animate || prefersReducedMotion()) {
    clearThemeTransitionTimer()
    setThemeSwitchingClass(false)
    cancelActiveViewTransition()
    commitTheme()
    return
  }

  const origin = resolveThemeTransitionOrigin(options.origin)
  const startViewTransition =
    typeof document.startViewTransition === 'function'
      ? document.startViewTransition.bind(document)
      : null
  const canAnimateClipPath = typeof document.documentElement.animate === 'function'

  if (origin && startViewTransition && canAnimateClipPath) {
    viewTransitionWarmedUp = true
    clearThemeTransitionTimer()
    setThemeSwitchingClass(false)
    cancelActiveViewTransition()
    const seq = ++transitionSeq
    setThemeCircleClass(true)

    let transition: ViewTransition
    try {
      transition = startViewTransition(async () => {
        commitTheme(false)
        await nextTick()
        // Flush styles while transitions are disabled so removing the capture class never triggers a mid- or end-animation recalc.
        void document.documentElement.offsetHeight
        document.documentElement.classList.remove(THEME_CIRCLE_CAPTURING_CLASS)
        // Let xterm finish its rAF theme redraw before the view-transition animation starts.
        if (document.querySelector('.terminal-slot:not([inert]) .xterm') && typeof requestAnimationFrame === 'function') {
          await new Promise<void>(resolve => requestAnimationFrame(() => resolve()))
        }
      })
    } catch {
      setThemeCircleClass(false)
      startThemeTransition()
      commitTheme()
      return
    }

    activeViewTransition = transition
    const endRadius = computeThemeRevealRadius(origin, window.innerWidth, window.innerHeight)

    void transition.ready
      .then(() => {
        if (seq !== transitionSeq) return
        document.documentElement.animate(
          {
            clipPath: [
              `circle(0px at ${origin.x}px ${origin.y}px)`,
              `circle(${endRadius}px at ${origin.x}px ${origin.y}px)`,
            ],
          },
          {
            duration: THEME_CIRCLE_TRANSITION_DURATION_MS,
            easing: THEME_CIRCLE_TRANSITION_EASING,
            fill: 'both',
            pseudoElement: '::view-transition-new(root)',
          },
        )
      })
      .catch(() => {})

    void transition.finished.finally(() => {
      if (seq !== transitionSeq) return
      activeViewTransition = null
      setThemeCircleClass(false)
      syncDesktopTitleBar()
    })
    return
  }

  cancelActiveViewTransition()
  startThemeTransition()
  commitTheme()
}

function setThemePreference(
  preference: ThemePreference,
  options?: { persist?: boolean; animate?: boolean; force?: boolean; origin?: ThemeTransitionSource },
) {
  themePreference.value = preference
  applyResolvedTheme(resolveTheme(preference), {
    animate: options?.animate,
    force: options?.force,
    origin: options?.origin,
  })
  if (options?.persist) {
    localStorage.setItem(STORAGE_KEY, preference)
  }
}

function ensureSystemThemeListener() {
  if (systemThemeListenerRegistered || typeof window === 'undefined' || !window.matchMedia) return
  systemThemeMedia = window.matchMedia('(prefers-color-scheme: dark)')
  systemThemeMedia.addEventListener('change', () => {
    if (themePreference.value === 'system') {
      applyResolvedTheme(getSystemTheme(), { animate: true })
    }
  })
  systemThemeListenerRegistered = true
}

export function useTheme() {
  function init() {
    ensureSystemThemeListener()
    const preference = getInitialThemePreference()
    setThemePreference(preference, { force: true })
    scheduleViewTransitionWarmup()
  }

  function toggleTheme(source?: ThemeTransitionSource) {
    const nextPreference: ThemePreference = isDark.value ? 'light' : 'dark'
    setThemePreference(nextPreference, { persist: true, animate: true, origin: source })
  }

  return {
    themePreference,
    isDark,
    isThemeTransitioning,
    setThemePreference: (preference: ThemePreference, options?: ThemeChangeOptions) =>
      setThemePreference(preference, { persist: true, animate: true, origin: options?.origin }),
    toggleTheme,
    init,
    THEME_TRANSITION_DURATION_MS,
    THEME_CIRCLE_TRANSITION_DURATION_MS,
  }
}
