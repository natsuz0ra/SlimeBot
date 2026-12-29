<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertTriangle, Keyboard, RotateCcw, Search, X } from 'lucide-vue-next'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import { useToast } from '@/composables/useToast'
import { useShortcutSettings } from '@/composables/useShortcutSettings'
import {
  CUSTOMIZABLE_SHORTCUTS,
  defaultShortcutForAction,
  detectMacPlatform,
  effectiveShortcutForAction,
  findShortcutConflict,
  formatShortcutChord,
  formatShortcutChordParts,
  isShortcutCustomized,
  shortcutFromKeyboardEvent,
  type CustomizableShortcutAction,
  type ShortcutCategory,
  type ShortcutDefinition,
} from '@/utils/shortcuts'

const { t } = useI18n()
const toast = useToast()
const isMac = detectMacPlatform()
const isDesktop = typeof window !== 'undefined' && Boolean(window.slimebotDesktop)
const { shortcutOverrides, loadShortcutSettings, saveShortcutOverrides, setShortcutOverride, resetAllShortcuts } = useShortcutSettings()

const searchQuery = ref('')
const recordingAction = ref<CustomizableShortcutAction | null>(null)
const pendingConflict = ref<{
  action: CustomizableShortcutAction
  conflictAction: CustomizableShortcutAction
  chord: string
} | null>(null)
const saving = ref(false)

const customizedCount = computed(() =>
  CUSTOMIZABLE_SHORTCUTS.filter(item => isShortcutCustomized(item.action, isDesktop, shortcutOverrides.value)).length,
)

const categories: Array<{ key: ShortcutCategory; titleKey: string }> = [
  { key: 'navigation', titleKey: 'shortcutsGroupNavigation' },
  { key: 'chat', titleKey: 'shortcutsGroupChat' },
]

const filteredGroups = computed(() => {
  const term = searchQuery.value.trim().toLowerCase()
  return categories
    .map(cat => {
      const items = CUSTOMIZABLE_SHORTCUTS.filter(item => {
        if (item.category !== cat.key) return false
        if (!term) return true
        const title = t(item.labelKey).toLowerCase()
        const desc = t(item.descriptionKey).toLowerCase()
        const chord = formatShortcutChord(effectiveShortcutForAction(item.action, isDesktop, shortcutOverrides.value), isMac).toLowerCase()
        return title.includes(term) || desc.includes(term) || chord.includes(term)
      })
      return { ...cat, items }
    })
    .filter(group => group.items.length > 0)
})

function keycapParts(action: CustomizableShortcutAction): string[] {
  const chord = effectiveShortcutForAction(action, isDesktop, shortcutOverrides.value)
  return chord ? formatShortcutChordParts(chord, isMac) : []
}

function isCustomized(action: CustomizableShortcutAction): boolean {
  return isShortcutCustomized(action, isDesktop, shortcutOverrides.value)
}

function startRecording(action: CustomizableShortcutAction) {
  pendingConflict.value = null
  recordingAction.value = recordingAction.value === action ? null : action
}

function stopRecording() {
  recordingAction.value = null
}

async function applyChord(action: CustomizableShortcutAction, chord: string, clearConflictAction?: CustomizableShortcutAction) {
  if (saving.value) return
  saving.value = true
  try {
    const next = { ...shortcutOverrides.value }
    if (clearConflictAction) {
      next[clearConflictAction] = ''
    }
    const defChord = defaultShortcutForAction(action, isDesktop)
    if (chord === defChord) {
      delete next[action]
    } else {
      next[action] = chord
    }
    await saveShortcutOverrides(next)
    pendingConflict.value = null
    recordingAction.value = null
  } catch {
    toast.error(t('shortcutsSaveFailed'))
  } finally {
    saving.value = false
  }
}

async function resetOne(action: CustomizableShortcutAction) {
  if (saving.value) return
  saving.value = true
  try {
    await setShortcutOverride(action, undefined)
    if (pendingConflict.value?.action === action) pendingConflict.value = null
  } catch {
    toast.error(t('shortcutsSaveFailed'))
  } finally {
    saving.value = false
  }
}

async function clearOne(action: CustomizableShortcutAction) {
  if (saving.value) return
  saving.value = true
  try {
    await setShortcutOverride(action, '')
    recordingAction.value = null
    if (pendingConflict.value?.action === action) pendingConflict.value = null
  } catch {
    toast.error(t('shortcutsSaveFailed'))
  } finally {
    saving.value = false
  }
}

async function resetAll() {
  if (saving.value || customizedCount.value === 0) return
  saving.value = true
  try {
    await resetAllShortcuts()
    pendingConflict.value = null
    recordingAction.value = null
    toast.success(t('shortcutsResetSuccess'))
  } catch {
    toast.error(t('shortcutsSaveFailed'))
  } finally {
    saving.value = false
  }
}

function onWindowKeydown(event: KeyboardEvent) {
  const targetAction = recordingAction.value
  if (!targetAction) return
  if (event.isComposing || event.keyCode === 229) return

  event.preventDefault()
  event.stopPropagation()

  const hasModifier = event.ctrlKey || event.metaKey || event.altKey || event.shiftKey
  if (event.key === 'Escape' && !hasModifier) {
    // Allow binding bare Escape for stop-stream; otherwise cancel recording.
    if (targetAction !== 'stop-stream') {
      stopRecording()
      return
    }
  }
  if ((event.key === 'Backspace' || event.key === 'Delete') && !hasModifier) {
    void clearOne(targetAction)
    return
  }

  const captured = shortcutFromKeyboardEvent(event, isMac)
  if (!captured) return

  const conflict = findShortcutConflict(shortcutOverrides.value, targetAction, captured, isDesktop)
  if (conflict) {
    pendingConflict.value = { action: targetAction, conflictAction: conflict, chord: captured }
    recordingAction.value = null
    return
  }
  void applyChord(targetAction, captured)
}

function conflictLabel(action: CustomizableShortcutAction): string {
  const def = CUSTOMIZABLE_SHORTCUTS.find((item: ShortcutDefinition) => item.action === action)
  return def ? t(def.labelKey) : action
}

onMounted(() => {
  void loadShortcutSettings()
  window.addEventListener('keydown', onWindowKeydown, true)
})

onUnmounted(() => {
  window.removeEventListener('keydown', onWindowKeydown, true)
})
</script>

<template>
  <div class="shortcuts-page">
    <div class="shortcuts-toolbar">
      <div class="shortcuts-search-wrap">
        <Search :size="14" class="shortcuts-search-icon" aria-hidden="true" />
        <AppTextInput
          v-model="searchQuery"
          class="shortcuts-search-input"
          :placeholder="t('shortcutsSearchPlaceholder')"
          :aria-label="t('shortcutsSearchPlaceholder')"
        />
        <button
          v-if="searchQuery"
          type="button"
          class="shortcuts-search-clear"
          :aria-label="t('clear')"
          @click="searchQuery = ''"
        >
          <X :size="13" aria-hidden="true" />
        </button>
      </div>

      <div class="shortcuts-toolbar-actions">
        <span v-if="customizedCount > 0" class="shortcuts-modified-pill">
          {{ t('shortcutsModifiedCount', { count: customizedCount }) }}
        </span>
        <button
          type="button"
          class="shortcuts-reset-all"
          :disabled="customizedCount === 0 || saving"
          @click="resetAll"
        >
          <RotateCcw :size="13" aria-hidden="true" />
          <span class="control-label">{{ t('shortcutsResetAll') }}</span>
        </button>
      </div>
    </div>

    <p class="shortcuts-tip">
      <Keyboard :size="14" aria-hidden="true" />
      <span>{{ t('shortcutsRecorderTip', { clearKey: isMac ? 'Delete' : 'Backspace' }) }}</span>
    </p>

    <div v-if="pendingConflict" class="shortcuts-conflict-banner" role="alert">
      <AlertTriangle :size="15" class="shortcuts-conflict-icon" aria-hidden="true" />
      <div class="shortcuts-conflict-text">
        {{ t('shortcutsConflictMessage', {
          chord: formatShortcutChord(pendingConflict.chord, isMac),
          other: conflictLabel(pendingConflict.conflictAction),
        }) }}
      </div>
      <div class="shortcuts-conflict-actions">
        <button type="button" class="shortcuts-conflict-btn" @click="pendingConflict = null">
          <span class="control-label">{{ t('cancel') }}</span>
        </button>
        <button
          type="button"
          class="shortcuts-conflict-btn shortcuts-conflict-btn--primary"
          :disabled="saving"
          @click="applyChord(pendingConflict.action, pendingConflict.chord, pendingConflict.conflictAction)"
        >
          <span class="control-label">{{ t('shortcutsConflictReplace') }}</span>
        </button>
      </div>
    </div>

    <div v-if="filteredGroups.length === 0" class="shortcuts-empty">
      {{ t('shortcutsNoMatch') }}
    </div>

    <section
      v-for="group in filteredGroups"
      :key="group.key"
      class="shortcuts-section"
      :aria-labelledby="`shortcuts-group-${group.key}`"
    >
      <h3 :id="`shortcuts-group-${group.key}`" class="shortcuts-group-title">
        {{ t(group.titleKey) }}
      </h3>
      <div class="settings-card shortcuts-card">
        <div
          v-for="item in group.items"
          :key="item.action"
          class="shortcut-item"
          :class="{
            'shortcut-item--recording': recordingAction === item.action,
            'shortcut-item--conflict': pendingConflict?.conflictAction === item.action,
          }"
        >
          <div class="shortcut-item-meta">
            <div class="shortcut-item-title">
              <span>{{ t(item.labelKey) }}</span>
              <span v-if="isCustomized(item.action)" class="shortcut-modified-dot" v-tooltip="t('shortcutsCustomizedTag')" />
            </div>
            <p class="shortcut-item-desc">{{ t(item.descriptionKey) }}</p>
          </div>

          <div class="shortcut-item-controls">
            <button
              v-if="isCustomized(item.action)"
              type="button"
              class="shortcut-row-reset"
              :disabled="saving"
              v-tooltip="t('shortcutsResetSingle')"
              :aria-label="t('shortcutsResetSingle')"
              @click="resetOne(item.action)"
            >
              <RotateCcw :size="13" aria-hidden="true" />
            </button>

            <button
              type="button"
              class="shortcut-recorder-btn"
              :class="{ 'shortcut-recorder-btn--recording': recordingAction === item.action }"
              :aria-pressed="recordingAction === item.action"
              :aria-label="`${t(item.labelKey)}: ${recordingAction === item.action ? t('shortcutsPressKeys') : (formatShortcutChord(effectiveShortcutForAction(item.action, isDesktop, shortcutOverrides), isMac) || t('shortcutsUnbound'))}`"
              @click="startRecording(item.action)"
            >
              <span v-if="recordingAction === item.action" class="shortcut-recording-label">
                <span class="shortcut-recording-pulse" aria-hidden="true" />
                {{ t('shortcutsPressKeys') }}
              </span>
              <span v-else-if="keycapParts(item.action).length > 0" class="shortcut-keycaps">
                <kbd v-for="(part, idx) in keycapParts(item.action)" :key="`${item.action}-${idx}`" class="shortcut-keycap">
                  {{ part }}
                </kbd>
              </span>
              <span v-else class="shortcut-unbound">{{ t('shortcutsUnbound') }}</span>
            </button>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.shortcuts-page {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.shortcuts-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.shortcuts-search-wrap {
  position: relative;
  flex: 1;
  min-width: 190px;
  max-width: 300px;
}

.shortcuts-search-icon {
  position: absolute;
  left: 10px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--text-muted);
  pointer-events: none;
  z-index: 1;
}

.shortcuts-search-wrap :deep(.app-input) {
  padding-left: 32px;
  padding-right: 28px;
  height: 34px;
  font-size: 13px;
  border-radius: 9px;
}

.shortcuts-search-clear {
  position: absolute;
  right: 6px;
  top: 50%;
  transform: translateY(-50%);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}

.shortcuts-search-clear:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.shortcuts-toolbar-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.shortcuts-modified-pill {
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
  color: var(--text-secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.shortcuts-reset-all {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  height: 30px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--border-default, var(--border-subtle));
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  line-height: 1.25;
  cursor: pointer;
  transition: background-color 130ms ease, color 130ms ease, opacity 130ms ease;
}

.shortcuts-reset-all:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.shortcuts-reset-all:disabled {
  opacity: 0.42;
  cursor: default;
}

.shortcuts-tip {
  display: flex;
  align-items: center;
  gap: 7px;
  margin: 0;
  padding: 8px 11px;
  border-radius: 8px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1.45;
}

.shortcuts-conflict-banner {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding: 9px 12px;
  border-radius: 9px;
  border: 1px solid rgba(217, 119, 6, 0.32);
  background: rgba(245, 158, 11, 0.08);
  color: var(--text-primary);
  font-size: 12px;
}

.shortcuts-conflict-icon {
  color: #d97706;
  flex-shrink: 0;
}

.shortcuts-conflict-text {
  flex: 1;
  min-width: 180px;
  line-height: 1.45;
}

.shortcuts-conflict-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.shortcuts-conflict-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 28px;
  padding: 0 10px;
  border-radius: 6px;
  border: 1px solid var(--border-default, var(--border-subtle));
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  line-height: 1.25;
  cursor: pointer;
}

.shortcuts-conflict-btn:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.shortcuts-conflict-btn--primary {
  background: var(--text-primary);
  border-color: var(--text-primary);
  color: var(--bg-main);
}

.shortcuts-conflict-btn--primary:hover {
  opacity: 0.88;
}

.shortcuts-section {
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.shortcuts-group-title {
  margin: 0 0 0 2px;
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.02em;
  color: var(--text-muted);
}

.shortcuts-card {
  border-radius: 11px;
  padding: 0;
  overflow: hidden;
}

.shortcut-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 11px 14px;
  transition: background-color 140ms ease;
}

.shortcut-item + .shortcut-item {
  border-top: 1px solid var(--border-subtle);
}

.shortcut-item:hover {
  background: var(--bg-subtle);
}

.shortcut-item--recording {
  background: var(--primary-alpha-05, rgba(99, 102, 241, 0.05));
}

.shortcut-item--conflict {
  background: rgba(245, 158, 11, 0.06);
}

.shortcut-item-meta {
  min-width: 0;
  flex: 1;
}

.shortcut-item-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 550;
  color: var(--text-primary);
  line-height: 1.35;
}

.shortcut-modified-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--sb-brand);
  flex-shrink: 0;
}

.shortcut-item-desc {
  margin: 2px 0 0;
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.4;
}

.shortcut-item-controls {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.shortcut-row-reset {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  transition: background-color 120ms ease, color 120ms ease;
}

.shortcut-row-reset:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.shortcut-recorder-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 84px;
  min-height: 30px;
  padding: 4px 9px;
  border-radius: 8px;
  border: 1px solid var(--border-default, var(--border-subtle));
  background: var(--bg-main);
  color: var(--text-primary);
  cursor: pointer;
  transition: border-color 140ms ease, box-shadow 140ms ease, background-color 140ms ease;
}

.shortcut-recorder-btn:hover {
  border-color: var(--border-strong, var(--border-default, var(--border-subtle)));
  background: var(--bg-subtle);
}

.shortcut-recorder-btn--recording {
  border-color: var(--sb-brand);
  box-shadow: 0 0 0 2px var(--primary-alpha-18, rgba(99, 102, 241, 0.2));
  background: var(--bg-main);
}

.shortcut-recording-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 500;
  color: var(--sb-brand);
  white-space: nowrap;
}

.shortcut-recording-pulse {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--sb-brand);
  animation: shortcut-pulse 1.1s ease-in-out infinite;
}

@keyframes shortcut-pulse {
  0%, 100% { opacity: 1; transform: scale(1); }
  50% { opacity: 0.4; transform: scale(0.8); }
}

.shortcut-keycaps {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.shortcut-keycap {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 22px;
  height: 22px;
  padding: 0 6px;
  border-radius: 5px;
  border: 1px solid var(--border-default, var(--border-subtle));
  border-bottom-width: 2px;
  background: var(--bg-subtle);
  color: var(--text-primary);
  font-family: var(--font-mono);
  font-size: 12px;
  font-weight: 600;
  line-height: 1;
}

.shortcut-unbound {
  font-size: 12px;
  color: var(--text-muted);
}

.shortcuts-empty {
  padding: 28px 16px;
  text-align: center;
  font-size: 13px;
  color: var(--text-muted);
}
</style>
