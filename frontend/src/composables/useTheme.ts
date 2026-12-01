import { ref } from 'vue'

const STORAGE_KEY = 'slimebot:theme'
const THEME_SWITCHING_CLASS = 'theme-switching'
const THEME_TRANSITION_DURATION_MS = 220

export type ThemePreference = 'system' | 'light' | 'dark'
type ResolvedTheme = 'dark' | 'light'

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

const themePreference = ref<ThemePreference>('system')
const isDark = ref<boolean>(false)
const isThemeTransitioning = ref<boolean>(false)
let themeTransitionTimer: number | null = null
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
  isThemeTransitioning.value = false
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

function applyResolvedTheme(theme: ResolvedTheme, options?: { animate?: boolean }) {
  if (options?.animate) {
    startThemeTransition()
  }
  isDark.value = theme === 'dark'
  applyTheme(theme)
  void window.slimebotDesktop?.setTitleBarTheme(theme).catch(() => {})
}

function setThemePreference(preference: ThemePreference, options?: { persist?: boolean; animate?: boolean }) {
  themePreference.value = preference
  applyResolvedTheme(resolveTheme(preference), { animate: options?.animate })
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
    setThemePreference(preference)
  }

  function toggleTheme() {
    const nextPreference: ThemePreference = isDark.value ? 'light' : 'dark'
    setThemePreference(nextPreference, { persist: true, animate: true })
  }

  return {
    themePreference,
    isDark,
    isThemeTransitioning,
    setThemePreference: (preference: ThemePreference) => setThemePreference(preference, { persist: true, animate: true }),
    toggleTheme,
    init,
    THEME_TRANSITION_DURATION_MS,
  }
}
