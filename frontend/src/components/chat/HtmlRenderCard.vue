<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AppWindow, Check, Copy, Maximize2 } from 'lucide-vue-next'
import { sessionAPI } from '@/api/chat'
import AppDialog from '@/components/ui/AppDialog.vue'
import { useTheme } from '@/composables/useTheme'
import { useToast } from '@/composables/useToast'
import { openImageLightbox } from '@/composables/useImageLightbox'
import { copyTextToClipboard } from '@/utils/clipboard'
import {
  HTML_RENDER_SANDBOX, htmlRenderThemeCSS, readHtmlRenderHeight, readHtmlRenderImageClick, rememberHtmlRenderHeight,
  rememberedHtmlRenderHeight, rememberHtmlRenderSource, rememberedHtmlRenderSource, wrapHtmlRender, type HtmlRender,
} from '@/utils/htmlRender'

const props = defineProps<{
  sessionId: string
  render: Pick<HtmlRender, 'id' | 'title' | 'height'>
}>()
const { t } = useI18n()
const { isDark } = useTheme()
const toast = useToast()

const cardRef = ref<HTMLElement | null>(null)
const inlineFrame = ref<HTMLIFrameElement | null>(null)
const expandedFrame = ref<HTMLIFrameElement | null>(null)
const inlineHeight = ref(rememberedHtmlRenderHeight(props.render))
const expandedHeight = ref(inlineHeight.value)
const html = ref<string>()
const inlineDocument = ref('')
const expandedDocument = ref('')
const expanded = ref(false)
const failed = ref(false)
const copied = ref(false)
let copyTimer: ReturnType<typeof setTimeout> | undefined
let inlineToken = ''
let expandedToken = ''

function currentTheme() {
  const root = document.documentElement
  return htmlRenderThemeCSS(getComputedStyle(root), root.classList.contains('dark'))
}

function sendTheme(frame: HTMLIFrameElement | null, token: string) {
  frame?.contentWindow?.postMessage({ type: 'sb-html-render-theme', token, css: currentTheme() }, '*')
}

watch(isDark, () => {
  sendTheme(inlineFrame.value, inlineToken)
  sendTheme(expandedFrame.value, expandedToken)
}, { flush: 'post' })

watch([() => props.sessionId, () => props.render.id] as const, async ([sessionId, renderId], _, onCleanup) => {
  let current = true
  onCleanup(() => { current = false })
  expanded.value = false
  failed.value = false
  copied.value = false
  inlineHeight.value = rememberedHtmlRenderHeight(props.render)
  const cached = rememberedHtmlRenderSource(sessionId, renderId)
  if (cached !== undefined) {
    html.value = cached
    inlineToken = crypto.randomUUID()
    inlineDocument.value = wrapHtmlRender(cached, inlineToken, currentTheme())
    return
  }
  html.value = undefined
  inlineDocument.value = ''
  try {
    const source = await sessionAPI.getHtmlRender(sessionId, renderId)
    if (!current) return
    rememberHtmlRenderSource(sessionId, renderId, source)
    html.value = source
    inlineToken = crypto.randomUUID()
    inlineDocument.value = wrapHtmlRender(source, inlineToken, currentTheme())
  } catch {
    if (current) failed.value = true
  }
}, { immediate: true })

function onFrameMessage(event: MessageEvent) {
  if (event.source && event.source === inlineFrame.value?.contentWindow) {
    const clickedImage = readHtmlRenderImageClick(event.data, inlineToken)
    if (clickedImage) {
      openImageLightbox({ src: clickedImage.src, alt: clickedImage.alt || props.render.title })
      return
    }
    const height = readHtmlRenderHeight(event.data, inlineToken)
    if (height === undefined) return
    const previousHeight = inlineHeight.value
    const delta = height - previousHeight
    if (delta !== 0) {
      const card = cardRef.value
      const scroller = card?.closest<HTMLElement>('.messages-section, .coop-agent-conversation')
      const compensateScroll = Boolean(
        scroller
        && !scroller.classList.contains('is-following-bottom')
        && card
        && card.getBoundingClientRect().top < scroller.getBoundingClientRect().top + 48,
      )
      if (compensateScroll && inlineFrame.value && scroller) {
        inlineFrame.value.style.transition = 'none'
        inlineFrame.value.style.height = `${height}px`
        scroller.scrollTop = Math.max(0, scroller.scrollTop + delta)
        requestAnimationFrame(() => {
          if (inlineFrame.value) inlineFrame.value.style.transition = ''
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
  <div ref="cardRef" class="html-render-card relative max-w-full overflow-hidden rounded-xl">
    <div class="html-render-header">
      <div class="html-render-title-wrap min-w-0">
        <AppWindow :size="14" class="html-render-title-icon shrink-0" aria-hidden="true" />
        <span class="html-render-title truncate" v-tooltip.truncate="render.title">{{ render.title }}</span>
      </div>
      <div v-if="inlineDocument" class="html-render-actions">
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
    </div>
    <iframe
      v-if="inlineDocument"
      ref="inlineFrame"
      class="html-render-frame html-render-frame--inline"
      :title="render.title"
      :sandbox="HTML_RENDER_SANDBOX"
      :srcdoc="inlineDocument"
      :style="{ height: inlineHeight + 'px' }"
      referrerpolicy="no-referrer"
      @load="sendTheme(inlineFrame, inlineToken)"
    />
    <div
      v-else
      class="html-render-status"
      :style="failed ? undefined : { height: inlineHeight + 'px' }"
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
.html-render-card {
  border: 1px solid var(--border-subtle);
  background: var(--bg-main);
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.04);
}
.html-render-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 36px;
  padding: 5px 8px 5px 12px;
  border-bottom: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
}
.html-render-title-wrap {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
}
.html-render-title-icon {
  color: var(--text-muted);
}
.html-render-title {
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  line-height: 1.4;
}
.html-render-frame {
  display: block;
  width: 100%;
  border: 0;
  background: var(--bg-main);
}
.html-render-frame--inline {
  transition: height 140ms ease-out;
}
.html-render-status {
  display: grid;
  min-height: 80px;
  place-items: center;
  padding: 12px;
  font-size: 12px;
  color: var(--text-secondary);
}
.html-render-actions {
  display: flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
  color: var(--text-muted);
}
.html-render-actions button {
  display: grid;
  width: 26px;
  height: 26px;
  place-items: center;
  border-radius: 6px;
  cursor: pointer;
  transition: background-color 140ms ease, color 140ms ease;
}
.html-render-actions button:hover,
.html-render-actions button:focus-visible {
  background: var(--bg-hover);
  color: var(--text-primary);
}
@media (prefers-reduced-motion: reduce) {
  .html-render-frame--inline,
  .html-render-actions button { transition: none; }
}
</style>
