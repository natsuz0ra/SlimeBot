<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowLeft, ArrowRight, Globe2, RotateCw, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { BrowserAction, BrowserState } from '@/types/desktopBrowser'

const props = defineProps<{ sessionId: string; obscured: boolean }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const browser = window.slimebotDesktop?.browser
const viewport = ref<HTMLElement>()
const address = ref('')
const state = ref<BrowserState>({ url: '', loading: false, error: '', canGoBack: false, canGoForward: false })
const errorMessages = {
  invalidAddress: 'browserInvalidAddress',
  blockedAddress: 'browserBlockedAddress',
  loadFailed: 'browserLoadFailed',
} as const

let frame = 0
let measureAgain = false
let inspector: Element | null | undefined
let revealTimer: number | undefined
let editing = false
let observer: ResizeObserver | undefined
let unsubscribe: (() => void) | undefined

function applyState(next: BrowserState) {
  state.value = next
  if (!editing) address.value = next.url
}

function updateBounds() {
  if (props.obscured || revealTimer !== undefined) return
  if (frame) {
    measureAgain = true
    return
  }
  frame = window.requestAnimationFrame(() => {
    frame = 0
    if (measureAgain) {
      measureAgain = false
      updateBounds()
    }
    const rect = viewport.value?.getBoundingClientRect()
    const bounds = props.obscured || !rect ? null : { x: rect.x, y: rect.y, width: rect.width, height: rect.height }
    void browser?.setBounds(props.sessionId, bounds).catch(() => {})
  })
}

function run(action: BrowserAction, value?: string) {
  editing = false
  void browser?.action(props.sessionId, action, value).catch(() => {
    applyState({ ...state.value, loading: false, error: 'loadFailed' })
  })
}

function editAddress() {
  editing = true
}

function resetAddress() {
  editing = false
  address.value = state.value.url
}

function hideBrowser() {
  window.cancelAnimationFrame(frame)
  frame = 0
  measureAgain = false
  void browser?.setBounds(props.sessionId, null).catch(() => {})
}

onMounted(() => {
  let receivedUpdate = false
  unsubscribe = browser?.onState((id, next) => {
    if (id !== props.sessionId) return
    receivedUpdate = true
    applyState(next)
    if (!next.url && !next.error) updateBounds()
  })
  void browser?.state(props.sessionId).then(next => {
    if (unsubscribe && !receivedUpdate) applyState(next)
  }).catch(() => {})
  observer = new ResizeObserver(updateBounds)
  if (viewport.value) observer.observe(viewport.value)
  inspector = viewport.value?.closest('.inspector')
  inspector?.addEventListener('transitionend', updateBounds)
  window.addEventListener('resize', updateBounds)
  updateBounds()
})

watch(() => props.obscured, (obscured) => {
  window.clearTimeout(revealTimer)
  revealTimer = undefined
  if (obscured) {
    hideBrowser()
  } else {
    revealTimer = window.setTimeout(() => {
      revealTimer = undefined
      updateBounds()
    }, 190)
  }
}, { flush: 'sync' })

onBeforeUnmount(() => {
  unsubscribe?.()
  unsubscribe = undefined
  observer?.disconnect()
  inspector?.removeEventListener('transitionend', updateBounds)
  window.removeEventListener('resize', updateBounds)
  window.clearTimeout(revealTimer)
  hideBrowser()
})
</script>

<template>
  <section class="workspace-browser" :aria-label="t('desktopBrowser')">
    <form class="browser-toolbar" @submit.prevent="run('navigate', address)">
      <button type="button" class="desktop-icon" :aria-label="t('browserBack')" v-tooltip="t('browserBack')"
        :disabled="!state.canGoBack" @click="run('back')"><ArrowLeft :size="15" aria-hidden="true" /></button>
      <button type="button" class="desktop-icon" :aria-label="t('browserForward')" v-tooltip="t('browserForward')"
        :disabled="!state.canGoForward" @click="run('forward')"><ArrowRight :size="15" aria-hidden="true" /></button>
      <button type="button" class="desktop-icon" :aria-label="t(state.loading ? 'browserStop' : 'browserRefresh')"
        v-tooltip="t(state.loading ? 'browserStop' : 'browserRefresh')" :disabled="!state.url"
        @click="run(state.loading ? 'stop' : 'reload')">
        <component :is="state.loading ? X : RotateCw" :size="15" aria-hidden="true" />
      </button>
      <input v-model="address" type="text" inputmode="url" autocomplete="off" spellcheck="false"
        class="browser-address" :placeholder="t('browserAddress')" :aria-label="t('browserAddress')"
        @input="editAddress" @blur="resetAddress" @keydown.escape.stop.prevent="resetAddress" />
      <button type="button" class="desktop-icon" :aria-label="t('browserClose')" v-tooltip="t('browserClose')"
        @click="emit('close')"><X :size="16" aria-hidden="true" /></button>
    </form>
    <div ref="viewport" class="browser-viewport" :aria-busy="state.loading">
      <p v-if="state.error" class="browser-message" role="status">{{ t(errorMessages[state.error]) }}</p>
      <div v-else-if="!state.url" class="browser-message" aria-hidden="true"><Globe2 :size="26" :stroke-width="1.4" /></div>
    </div>
  </section>
</template>

<style scoped>
.workspace-browser { display: flex; flex: 1; min-height: 0; flex-direction: column; }
.browser-toolbar { display: flex; align-items: center; gap: 3px; padding: 5px 7px; border-bottom: 1px solid var(--border-subtle); }
.browser-toolbar button { flex-shrink: 0; }
.browser-toolbar button:disabled { opacity: .38; pointer-events: none; }
.browser-address {
  width: 100%;
  min-width: 0;
  height: 28px;
  padding: 0 8px;
  border: 1px solid var(--border-subtle);
  border-radius: 7px;
  background: var(--bg-subtle);
  color: var(--text-primary);
  font-size: 12px;
}
.browser-address:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: -1px; }
.browser-viewport { display: grid; flex: 1; min-height: 0; place-items: center; margin-inline-start: 6px; }
.browser-message { margin: 16px; color: var(--text-muted); font-size: 13px; text-align: center; text-wrap: pretty; }
</style>
