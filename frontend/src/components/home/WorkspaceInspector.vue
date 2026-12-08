<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { FileDiff, Files, Globe2, History, Maximize2, Minimize2, Plus, TerminalSquare, Users, X } from 'lucide-vue-next'
import { resolveLauncherShortcut, type InspectorAction, type InspectorTab } from '@/utils/workspaceInspector'
import { useResizablePanel } from '@/composables/home/useResizablePanel'

const props = defineProps<{
  tab: InspectorTab | null
  wide: boolean
  changes?: number
  truncated?: boolean
  activeAgents: number
  pendingApprovals: number
  canCheckpoint: boolean
  browserAvailable: boolean
}>()
const emit = defineEmits<{ select: [tab: InspectorAction]; widen: []; close: []; customResize: [] }>()
const { t } = useI18n()
const panel = ref<HTMLElement>()
const {
  width: inspectorWidth,
  resizing: inspectorResizing,
  startResize: startInspectorResize,
  resetWidth: resetInspectorWidth,
} = useResizablePanel({
  storageKey: 'slimebot:inspector-width',
  defaultWidth: 360,
  minWidth: 280,
  maxWidth: () => (typeof window === 'undefined' ? 760 : Math.min(880, Math.round(window.innerWidth * 0.72))),
  edge: 'left',
  onResizeStart: () => {
    if (props.wide) emit('customResize')
  },
})

defineExpose({ inspectorResizing })

function onResizePointerDown(event: PointerEvent) {
  startInspectorResize(event, panel.value?.offsetWidth)
}

function onResizeDoubleClick() {
  resetInspectorWidth()
  if (props.wide) emit('customResize')
}
const tabs = computed(() => [
  { id: 'diff', text: t('desktopDiff') },
  { id: 'agents', text: t('desktopAgents') },
  { id: 'files', text: t('desktopFiles') },
  ...(props.browserAvailable ? [{ id: 'browser', text: t('desktopBrowser') }] as const : []),
  { id: 'launcher', text: t('desktopOpenPanel') },
] as const)
const launcher = computed(() => [
  { id: 'diff', key: 'D', icon: FileDiff, text: t('desktopReviewChanges') },
  { id: 'agents', key: 'A', icon: Users, text: t('desktopAgentDetails') },
  { id: 'files', key: 'F', icon: Files, text: t('workspaceFiles') },
  ...(props.browserAvailable ? [{ id: 'browser', key: 'B', icon: Globe2, text: t('desktopBrowser'), disabled: false }] as const : []),
  { id: 'terminal', key: 'T', icon: TerminalSquare, text: t('terminalTitle') },
  { id: 'checkpoints', key: 'C', icon: History, text: t('checkpoints.title'), disabled: !props.canCheckpoint },
] as const)

watch(() => props.tab, async (tab, previous) => {
  if (tab && !previous) {
    await nextTick()
    panel.value?.focus()
  }
})

function onKey(event: KeyboardEvent) {
  if (event.defaultPrevented || event.isComposing || event.metaKey || event.ctrlKey || event.altKey) return
  if (event.key === 'Escape') {
    event.preventDefault()
    emit('close')
  } else if (props.tab === 'launcher') {
    const action = resolveLauncherShortcut(event.key, props.browserAvailable, props.canCheckpoint)
    if (action) {
      event.preventDefault()
      emit('select', action)
    }
  }
}
</script>

<template>
  <aside
    ref="panel"
    tabindex="-1"
    class="inspector"
    :class="{
      'inspector-open': tab, 'inspector-wide': wide && tab,
      'inspector-resizing': inspectorResizing, 'inspector-browser': tab === 'browser',
    }"
    :style="tab && !wide ? { flexBasis: `${inspectorWidth}px` } : undefined"
    :inert="!tab"
    :aria-label="t('desktopOpenInspector')"
    @keydown="onKey"
  >
    <div
      v-if="tab"
      class="inspector-resize-handle"
      :class="{ 'is-resizing': inspectorResizing }"
      role="separator"
      aria-orientation="vertical"
      :aria-label="t('workspaceResize')"
      @pointerdown="onResizePointerDown"
      @dblclick="onResizeDoubleClick"
    />
    <header v-if="tab" class="inspector-header">
      <nav class="inspector-tabs" :aria-label="t('desktopOpenPanel')">
        <button v-for="item in tabs" :key="item.id" type="button" class="inspector-tab"
          :aria-pressed="tab === item.id" :aria-label="item.text" v-tooltip="item.id === 'launcher' ? item.text : undefined" @click="emit('select', item.id)">
          <Plus v-if="item.id === 'launcher'" :size="15" />
          <template v-else>{{ item.text }}</template>
          <code v-if="item.id === 'diff' && changes">{{ changes }}{{ truncated ? '+' : '' }}</code>
          <span v-if="item.id === 'agents' && (activeAgents || pendingApprovals)" class="inspector-live"
            :class="{ 'inspector-attention': pendingApprovals }"
            :aria-label="pendingApprovals ? t('desktopApprovalPending') : t('desktopAgentsActive')" role="img" />
        </button>
      </nav>
      <div class="flex items-center">
        <button type="button" class="desktop-icon" v-tooltip="t(wide ? 'desktopRestorePanel' : 'desktopWidenPanel')"
          :aria-label="t(wide ? 'desktopRestorePanel' : 'desktopWidenPanel')" :aria-pressed="wide" @click="emit('widen')">
          <component :is="wide ? Minimize2 : Maximize2" :size="14" />
        </button>
        <button type="button" class="desktop-icon" v-tooltip="t('close')" :aria-label="t('close')" @click="emit('close')"><X :size="16" /></button>
      </div>
    </header>

    <div v-if="tab === 'launcher'" class="inspector-launcher">
      <h2 class="motion-cascade">{{ t('desktopOpenPanel') }}</h2>
      <button v-for="(item, index) in launcher" :key="item.id" class="inspector-launcher-button motion-cascade" type="button"
        :style="{ '--reveal-index': index + 1 }" :disabled="'disabled' in item && item.disabled" @click="emit('select', item.id)">
        <component :is="item.icon" :size="15" /><span>{{ item.text }}</span><kbd>{{ item.key }}</kbd>
      </button>
    </div>
    <div v-else-if="tab === 'browser'" class="inspector-pane">
      <slot name="browser" />
    </div>
    <div v-else-if="tab && tab !== 'agents'" :key="tab" class="inspector-pane motion-cascade">
      <slot name="workspace" />
    </div>
    <slot name="agents" />
  </aside>
</template>

<style scoped>
.inspector { position: relative; display: flex; flex-direction: column; flex: 0 0 0; min-width: 0; overflow: hidden; opacity: 0; outline: none; background: var(--glass-inspector); backdrop-filter: var(--glass-blur-l1); box-shadow: var(--glass-rim); transition: flex-basis 220ms var(--ease-out-expo), opacity 170ms ease; }
.inspector-open { flex-basis: clamp(305px, 30vw, 385px); border-left: 1px solid var(--border-default); opacity: 1; }
.inspector-wide { flex-basis: min(55%, 680px); }
.inspector-browser { anchor-name: --workspace-browser; }
.inspector-resizing { transition: none !important; }
.inspector-resize-handle { position: absolute; top: 0; left: 0; bottom: 0; width: 6px; z-index: 30; cursor: col-resize; touch-action: none; }
.inspector-resize-handle::after { content: ''; position: absolute; top: 0; bottom: 0; left: 0; width: 2px; background: transparent; transition: background 140ms ease; }
.inspector-resize-handle:hover::after, .inspector-resize-handle.is-resizing::after { background: var(--primary-alpha-38); }
.inspector-header { height: 36px; padding: 0 7px; display: flex; justify-content: space-between; align-items: center; gap: 4px; border-bottom: 1px solid var(--border-subtle); flex-shrink: 0; }
.inspector-tabs { display: flex; align-items: center; gap: 2px; }
.inspector-tab { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; white-space: nowrap; padding: 3px 7px; min-height: 25px; border-radius: 6px; color: var(--text-secondary); }
.inspector-tab:hover { background: var(--bg-hover); }
.inspector-tab[aria-pressed="true"] { background: var(--bg-subtle); color: var(--text-primary); }
.inspector-tab code { color: var(--tool-success-text); font-size: 10px; }
.inspector-live { width: 6px; height: 6px; border-radius: 50%; background: var(--sb-brand); }
.inspector-attention { background: var(--color-warning); }
.inspector-pane { display: flex; flex-direction: column; flex: 1; min-height: 0; }
.inspector-launcher { display: grid; align-content: center; justify-content: center; flex: 1; gap: 4px; padding: 10px; overflow: auto; }
.inspector-launcher h2 { text-align: center; font-size: 14px; font-weight: 600; margin-bottom: 7px; }
.inspector-launcher-button { display: flex; align-items: center; gap: 8px; min-width: 188px; border-radius: 7px; padding: 6px 8px; color: var(--text-secondary); font-size: 12px; }
.inspector-launcher-button:not(:disabled):hover { background: var(--bg-hover); color: var(--text-primary); }
.inspector-launcher-button:disabled { opacity: .5; }
.inspector-launcher-button kbd { margin-left: auto; font: 10px var(--font-mono); padding: 2px 5px; border: 1px solid var(--border-subtle); border-radius: 4px; }
</style>
