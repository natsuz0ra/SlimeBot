<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, Copy, Maximize2 } from 'lucide-vue-next'
import { sessionAPI } from '@/api/chat'
import AppDialog from '@/components/ui/AppDialog.vue'
import { deferUntilThemeTransitionReady, useTheme } from '@/composables/useTheme'
import { useToast } from '@/composables/useToast'
import { openImageLightbox } from '@/composables/useImageLightbox'
import { copyTextToClipboard } from '@/utils/clipboard'
import {
  HTML_RENDER_SANDBOX, htmlRenderThemeCSS, readHtmlRenderHeight, readHtmlRenderImageClick, rememberHtmlRenderHeight,
  rememberedHtmlRenderHeight, loadHtmlRenderSource, rememberedHtmlRenderSource, wrapHtmlRender, type HtmlRender,
} from '@/utils/htmlRender'

const props = defineProps<{
  streaming?: boolean
  sessionId: string
  render: Pick<HtmlRender, 'id' | 'title' | 'height'>
}>()
const { t } = useI18n()
const { isDark } = useTheme()
const toast = useToast()

const cardRef = ref<HTMLElement | null>(null)
const viewport = ref<HTMLElement | null>(null)
const inlineFrame = ref<HTMLIFrameElement | null>(null)
const expandedFrame = ref<HTMLIFrameElement | null>(null)
const inlineHeight = ref(rememberedHtmlRenderHeight(props.render))
const expandedHeight = ref(inlineHeight.value)
const html = ref<string>()
const inlineDocument = ref('')
const preparing = ref(false)
const liveInsert = ref(false)
const expandedDocument = ref('')
const expanded = ref(false)
const frameHovered = ref(false)
const failed = ref(false)
const copied = ref(false)
let copyTimer: ReturnType<typeof setTimeout> | undefined
let loadFallback: ReturnType<typeof setTimeout> | undefined
let inlineToken = ''
let expandedToken = ''

function currentTheme() {
  const root = document.documentElement
  return htmlRenderThemeCSS(getComputedStyle(root), root.classList.contains('dark'))
}

function sendTheme(frame: HTMLIFrameElement | null, token: string) {
  const post = () => {
    const target = frame?.contentWindow
    if (!target) return
    target.postMessage({ type: 'sb-html-render-theme', token, css: currentTheme() }, '*')
  }
  if (deferUntilThemeTransitionReady(post)) return
  post()
}

watch(isDark, () => {
  sendTheme(inlineFrame.value, inlineToken)
  sendTheme(expandedFrame.value, expandedToken)
}, { flush: 'post' })

// A cross-process frame may miss pointerleave. Re-arm the frame when the pointer returns to the host.
watch(frameHovered, (hovered, _, onCleanup) => {
  if (!hovered) return
  function clearHover() {
    frameHovered.value = false
    inlineFrame.value?.contentWindow?.postMessage({ type: 'sb-html-render-hover-reset', token: inlineToken }, '*')
  }
  window.addEventListener('pointermove', clearHover, { capture: true, once: true })
  onCleanup(() => window.removeEventListener('pointermove', clearHover, true))
})

watch([() => props.sessionId, () => props.render.id] as const, async ([sessionId, renderId], _, onCleanup) => {
  let current = true
  onCleanup(() => {
    current = false
    clearTimeout(loadFallback)
  })
  expanded.value = false
  frameHovered.value = false
  failed.value = false
  copied.value = false
  inlineHeight.value = rememberedHtmlRenderHeight(props.render)
  const cached = rememberedHtmlRenderSource(sessionId, renderId)
  // Growing a history card pushes the whole bottom-anchored timeline upward.
  // Only animate new inserts, even if streaming ends before the frame is ready.
  liveInsert.value = !!props.streaming && cached === undefined
  preparing.value = true
  html.value = undefined
  inlineDocument.value = ''
  try {
    const source = cached ?? await loadHtmlRenderSource(sessionId, renderId, sessionAPI.getHtmlRender)
    if (!current) return
    html.value = source
    inlineToken = crypto.randomUUID()
    inlineDocument.value = wrapHtmlRender(source, inlineToken, currentTheme())
  } catch {
    if (current) {
      preparing.value = false
      failed.value = true
    }
  }
}, { immediate: true })

function onInlineLoad() {
  sendTheme(inlineFrame.value, inlineToken)
  // load can precede the bridge's first animation-frame measurement.
  if (preparing.value) {
    clearTimeout(loadFallback)
    loadFallback = setTimeout(() => { preparing.value = false }, 200)
  }
}

function onFrameMessage(event: MessageEvent) {
  if (event.source && event.source === inlineFrame.value?.contentWindow) {
    if (event.data?.type === 'sb-html-render-hover' && event.data.token === inlineToken) {
      frameHovered.value = event.data.hovered === true
      return
    }
    const clickedImage = readHtmlRenderImageClick(event.data, inlineToken)
    if (clickedImage) {
      openImageLightbox({ src: clickedImage.src, alt: clickedImage.alt || props.render.title })
      return
    }
    const height = readHtmlRenderHeight(event.data, inlineToken)
    if (height === undefined) return
    clearTimeout(loadFallback)
    const previousHeight = preparing.value && liveInsert.value ? 40 : inlineHeight.value
    preparing.value = false
    const delta = height - previousHeight
    if (delta !== 0) {
      const card = cardRef.value
      const scroller = card?.closest<HTMLElement>('.messages-section, .coop-agent-conversation')
      const compensateScroll = Boolean(
        scroller
        && !scroller.classList.contains('is-following-bottom')
        && card
        && card.getBoundingClientRect().bottom <= scroller.getBoundingClientRect().top,
      )
      if (compensateScroll && viewport.value && scroller) {
        viewport.value.style.transition = 'none'
        viewport.value.style.height = `${height}px`
        scroller.scrollTop = Math.max(0, scroller.scrollTop + delta)
        requestAnimationFrame(() => {
          if (viewport.value) viewport.value.style.transition = ''
        })
      }
      inlineHeight.value = height
    }
    rememberHtmlRenderHeight(props.render.id, height)
  } else if (expanded.value && event.source && event.source === expandedFrame.value?.contentWindow) {
    if (event.data?.type === 'sb-html-render-escape' && event.data.token === expandedToken) {
      expanded.value = false
      return
    }
    const clickedImage = readHtmlRenderImageClick(event.data, expandedToken)
    if (clickedImage) {
      openImageLightbox({ src: clickedImage.src, alt: clickedImage.alt || props.render.title })
      return
    }
    const height = readHtmlRenderHeight(event.data, expandedToken, true)
    if (height !== undefined) expandedHeight.value = height
  }
}

function expand() {
  if (html.value === undefined) return
  expandedHeight.value = inlineHeight.value
  expandedToken = crypto.randomUUID()
  expandedDocument.value = wrapHtmlRender(html.value, expandedToken, currentTheme())
  expanded.value = true
}

async function copyHtml() {
  if (html.value === undefined) return
  if (!await copyTextToClipboard(html.value)) {
    toast.error(t('messageCopyFailed'))
    return
  }
  clearTimeout(copyTimer)
  copied.value = true
  copyTimer = setTimeout(() => { copied.value = false }, 1500)
}

onMounted(() => window.addEventListener('message', onFrameMessage))
onUnmounted(() => {
  window.removeEventListener('message', onFrameMessage)
  clearTimeout(copyTimer)
})
</script>

<template>
  <div ref="cardRef" class="html-render-card relative max-w-full" :class="{ 'frame-hovered': frameHovered }">
    <div v-if="inlineDocument && !preparing" class="html-render-actions">
      <button
        type="button"
        :aria-label="t('htmlRenderExpand')"
        v-tooltip="t('htmlRenderExpand')"
        @click="expand"
      ><Maximize2 :size="14" aria-hidden="true" /></button>
      <button
        type="button"
        :aria-label="t(copied ? 'htmlRenderCopied' : 'htmlRenderCopy')"
        v-tooltip="t(copied ? 'htmlRenderCopied' : 'htmlRenderCopy')"
        @click="copyHtml"
      >
        <Check v-if="copied" :size="14" aria-hidden="true" />
        <Copy v-else :size="14" aria-hidden="true" />
      </button>
    </div>
    <div
      v-if="!failed"
      ref="viewport"
      class="html-render-viewport"
      :class="{ live: liveInsert }"
      :style="{ height: (preparing && liveInsert ? 40 : inlineHeight) + 'px' }"
    >
      <iframe
        v-if="inlineDocument"
        :key="inlineToken"
        ref="inlineFrame"
        :inert="preparing"
        :class="{ preparing }"
        class="html-render-frame html-render-frame--inline"
        :title="render.title"
        :sandbox="HTML_RENDER_SANDBOX"
        :srcdoc="inlineDocument"
        :style="{ height: inlineHeight + 'px' }"
        referrerpolicy="no-referrer"
        @load="onInlineLoad"
      />
    </div>
    <div
      v-if="failed || preparing"
      class="html-render-status"
      :class="{ preparing, compact: preparing && liveInsert }"
      role="status"
    >
      {{ t(failed ? 'htmlRenderLoadFailed' : 'htmlRenderLoading', { title: render.title }) }}
    </div>
    <AppDialog v-model:visible="expanded" :title="render.title" width="min(92vw, 1100px)" hide-footer>
      <iframe
        v-if="expandedDocument"
        ref="expandedFrame"
        class="html-render-frame rounded-xl"
        :title="render.title"
        :sandbox="HTML_RENDER_SANDBOX"
        :srcdoc="expandedDocument"
        :style="{ height: expandedHeight + 'px' }"
        tabindex="0"
        referrerpolicy="no-referrer"
        @load="sendTheme(expandedFrame, expandedToken)"
      />
    </AppDialog>
  </div>
</template>

<style scoped>
.html-render-card,
.html-render-frame {
  background: transparent;
}
.html-render-frame {
  display: block;
  width: 100%;
  border: 0;
}
.html-render-frame--inline {
  transition: opacity 90ms ease-out;
}
.html-render-viewport {
  overflow: clip;
}
.html-render-viewport.live {
  transition: height 220ms ease-out;
}
.html-render-frame--inline.preparing {
  opacity: 0;
}
.html-render-status.preparing {
  position: absolute;
  inset: 0;
  min-height: 0;
  padding: 0;
  border: none;
  background: var(--bg-subtle);
  overflow: hidden;
}
.html-render-status.compact {
  background: transparent;
  place-items: center start;
}
.html-render-status {
  display: grid;
  min-height: 80px;
  place-items: center;
  padding: 12px;
  border: 1px dashed var(--border-default);
  border-radius: 10px;
  background: var(--bg-subtle);
  overflow-wrap: anywhere;
  font-size: 12px;
  color: var(--text-secondary);
}
.html-render-actions {
  position: absolute;
  top: 4px;
  right: 4px;
  z-index: 1;
  display: flex;
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--border-subtle);
  border-radius: 999px;
  background: var(--bg-elevated);
  box-shadow: var(--floating-elevation-shadow);
  color: var(--text-secondary);
  opacity: 0;
  pointer-events: none;
  transition: opacity 140ms ease;
}
.html-render-card:is(:hover, :focus-within, .frame-hovered) .html-render-actions {
  opacity: 1;
  pointer-events: auto;
}
.html-render-actions button {
  display: grid;
  width: 26px;
  height: 26px;
  place-items: center;
  border-radius: 50%;
  cursor: pointer;
  transition: background-color 140ms ease, color 140ms ease;
}
.html-render-actions button:hover,
.html-render-actions button:focus-visible {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.html-render-actions button:focus-visible {
  outline: 2px solid var(--focus-ring);
}
@media (prefers-reduced-motion: reduce) {
  .html-render-viewport,
  .html-render-frame--inline,
  .html-render-actions,
  .html-render-actions button { transition: none; }
}
</style>
