import { ref } from 'vue'
import { settingAPI } from '@/api/settings'
import type { CustomizableShortcutAction, KeyboardShortcutOverrides } from '@/utils/shortcuts'

const STORAGE_KEY = 'slimebot_keyboard_shortcuts_v1'

function loadCachedShortcuts(): KeyboardShortcutOverrides {
  if (typeof window === 'undefined') return {}
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

function writeCachedShortcuts(overrides: KeyboardShortcutOverrides) {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(overrides))
  } catch {
    // Ignore storage quota / privacy mode failures.
  }
}

const shortcutOverrides = ref<KeyboardShortcutOverrides>(loadCachedShortcuts())
let loadedFromServer = false
let loadingPromise: Promise<void> | null = null

export function useShortcutSettings() {
  async function loadShortcutSettings(force = false) {
    if (loadedFromServer && !force) return
    if (loadingPromise && !force) return loadingPromise
    loadingPromise = settingAPI
      .get()
      .then((settings) => {
        const next = (settings.keyboardShortcuts ?? {}) as KeyboardShortcutOverrides
        shortcutOverrides.value = { ...next }
        writeCachedShortcuts(shortcutOverrides.value)
        loadedFromServer = true
      })
      .catch(() => {
        // Keep cached overrides if backend is temporarily unreachable.
      })
      .finally(() => {
        loadingPromise = null
      })
    return loadingPromise
  }

  async function saveShortcutOverrides(next: KeyboardShortcutOverrides) {
    const previous = { ...shortcutOverrides.value }
    shortcutOverrides.value = { ...next }
    writeCachedShortcuts(shortcutOverrides.value)
    try {
      await settingAPI.update({ keyboardShortcuts: next as Record<string, string> })
      loadedFromServer = true
    } catch (error) {
      shortcutOverrides.value = previous
      writeCachedShortcuts(previous)
      throw error
    }
  }

  async function setShortcutOverride(action: CustomizableShortcutAction, chord: string | undefined) {
    const next: KeyboardShortcutOverrides = { ...shortcutOverrides.value }
    if (chord === undefined) delete next[action]
    else next[action] = chord
    await saveShortcutOverrides(next)
  }

  async function resetAllShortcuts() {
    await saveShortcutOverrides({})
  }

  return {
    shortcutOverrides,
    loadShortcutSettings,
    saveShortcutOverrides,
    setShortcutOverride,
    resetAllShortcuts,
  }
}
