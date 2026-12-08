<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Download, ExternalLink, RotateCcw, X, ZoomIn, ZoomOut } from 'lucide-vue-next'
import { closeImageLightbox, imageLightboxState } from '@/composables/useImageLightbox'

const { t } = useI18n()

const scale = ref(1)
const translateX = ref(0)
const translateY = ref(0)
const dragging = ref(false)
let dragStartX = 0
let dragStartY = 0
let originX = 0
let originY = 0

const MIN_SCALE = 0.5
const MAX_SCALE = 5

const isExternalUrl = computed(() => /^https?:\/\//i.test(imageLightboxState.originalSrc))
const zoomPercent = computed(() => `${Math.round(scale.value * 100)}%`)
const imageStyle = computed(() => ({
  transform: `translate3d(${translateX.value}px, ${translateY.value}px, 0) scale(${scale.value})`,
  cursor: scale.value > 1 ? (dragging.value ? 'grabbing' : 'grab') : 'zoom-in',
}))

function resetTransform() {
  scale.value = 1
  translateX.value = 0
  translateY.value = 0
  dragging.value = false
}

function clampScale(next: number) {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, Math.round(next * 100) / 100))
}

function zoomBy(factor: number) {
  const next = clampScale(scale.value * factor)
  scale.value = next
  if (next <= 1) {
    translateX.value = 0
    translateY.value = 0
  }
}

function handleWheel(event: WheelEvent) {
  event.preventDefault()
  zoomBy(event.deltaY < 0 ? 1.16 : 1 / 1.16)
}

function handleDoubleClick() {
  if (scale.value > 1.05) {
    resetTransform()
  } else {
    scale.value = 2
  }
}

function handlePointerDown(event: PointerEvent) {
  if (event.button !== 0 || scale.value <= 1) return
  event.preventDefault()
  dragging.value = true
  dragStartX = event.clientX
  dragStartY = event.clientY
  originX = translateX.value
  originY = translateY.value
  ;(event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId)
}

function handlePointerMove(event: PointerEvent) {
  if (!dragging.value) return
  translateX.value = originX + (event.clientX - dragStartX)
  translateY.value = originY + (event.clientY - dragStartY)
}

function handlePointerUp() {
  dragging.value = false
}

function handleKeydown(event: KeyboardEvent) {
  if (!imageLightboxState.visible) return
  if (event.key === 'Escape') {
    event.preventDefault()
    closeImageLightbox()
  } else if (event.key === '+' || event.key === '=') {
    event.preventDefault()
    zoomBy(1.25)
  } else if (event.key === '-') {
    event.preventDefault()
    zoomBy(0.8)
  } else if (event.key === '0') {
    event.preventDefault()
    resetTransform()
  }
}

async function downloadImage() {
  const src = imageLightboxState.src
  if (!src) return
  const fallbackName = imageLightboxState.alt
    ? `${imageLightboxState.alt.replace(/[\\/:*?"<>|]+/g, '_').slice(0, 64)}.png`
    : 'image.png'
  try {
    const response = await fetch(src)
    const blob = await response.blob()
    const blobUrl = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = blobUrl
    anchor.download = fallbackName
    document.body.appendChild(anchor)
    anchor.click()
    anchor.remove()
    window.setTimeout(() => URL.revokeObjectURL(blobUrl), 1000)
  } catch {
    const anchor = document.createElement('a')
    anchor.href = src
    anchor.download = fallbackName
    anchor.target = '_blank'
    anchor.rel = 'noopener noreferrer'
    anchor.click()
  }
}

function openOriginal() {
  if (!isExternalUrl.value) return
  window.open(imageLightboxState.originalSrc, '_blank', 'noopener,noreferrer')
}

watch(
  () => imageLightboxState.visible,
  (visible) => {
    resetTransform()
    if (visible) {
      window.addEventListener('keydown', handleKeydown)
    } else {
      window.removeEventListener('keydown', handleKeydown)
    }
  },
)

onUnmounted(() => {
  window.removeEventListener('keydown', handleKeydown)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="lightbox-fade">
      <div
        v-if="imageLightboxState.visible"
        class="image-lightbox"
        role="dialog"
        aria-modal="true"
        :aria-label="imageLightboxState.alt || t('imagePreviewOpenOriginal')"
        @click.self="closeImageLightbox"
        @wheel.prevent="handleWheel"
      >
        <div class="image-lightbox-stage" @click.self="closeImageLightbox">
          <img
            :src="imageLightboxState.src"
            :alt="imageLightboxState.alt"
            class="image-lightbox-img"
            :style="imageStyle"
            draggable="false"
            referrerpolicy="no-referrer"
            @dblclick="handleDoubleClick"
            @pointerdown="handlePointerDown"
            @pointermove="handlePointerMove"
            @pointerup="handlePointerUp"
            @pointercancel="handlePointerUp"
          />
        </div>
        <div class="image-lightbox-toolbar" @click.stop>
          <span v-if="imageLightboxState.alt" class="image-lightbox-caption" v-tooltip.truncate="imageLightboxState.alt">
            {{ imageLightboxState.alt }}
          </span>
          <div class="image-lightbox-controls">
            <button type="button" class="image-lightbox-btn" v-tooltip="t('imagePreviewZoomOut')" :aria-label="t('imagePreviewZoomOut')" @click="zoomBy(0.8)">
              <ZoomOut :size="15" />
            </button>
            <button type="button" class="image-lightbox-zoom-label" v-tooltip="t('imagePreviewReset')" @click="resetTransform">
              {{ zoomPercent }}
            </button>
            <button type="button" class="image-lightbox-btn" v-tooltip="t('imagePreviewZoomIn')" :aria-label="t('imagePreviewZoomIn')" @click="zoomBy(1.25)">
              <ZoomIn :size="15" />
            </button>
            <button type="button" class="image-lightbox-btn" v-tooltip="t('imagePreviewReset')" :aria-label="t('imagePreviewReset')" @click="resetTransform">
              <RotateCcw :size="14" />
            </button>
            <span class="image-lightbox-divider" aria-hidden="true" />
            <button type="button" class="image-lightbox-btn" v-tooltip="t('imagePreviewDownload')" :aria-label="t('imagePreviewDownload')" @click="downloadImage">
              <Download :size="15" />
            </button>
            <button
              v-if="isExternalUrl"
              type="button"
              class="image-lightbox-btn"
              v-tooltip="t('imagePreviewOpenOriginal')"
              :aria-label="t('imagePreviewOpenOriginal')"
              @click="openOriginal"
            >
              <ExternalLink :size="15" />
            </button>
            <button type="button" class="image-lightbox-btn image-lightbox-btn--close" v-tooltip="t('imagePreviewClose')" :aria-label="t('imagePreviewClose')" @click="closeImageLightbox">
              <X :size="16" />
            </button>
          </div>
        </div>

      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.image-lightbox {
  position: fixed;
  inset: 0;
  z-index: 950;
  display: flex;
  flex-direction: column;
  background: rgba(9, 10, 14, 0.82);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
  user-select: none;
}

/* Controls sit below the image so they never collide with the desktop window buttons in the top-right corner. */
.image-lightbox-toolbar {
  position: relative;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 12px;
  padding: 0 18px 18px;
}

.image-lightbox-caption {
  margin-right: auto;
  min-width: 0;
  max-width: min(460px, 50vw);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: rgba(244, 244, 245, 0.9);
  font-size: 13px;
  font-weight: 500;
}

.image-lightbox-controls {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 6px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(20, 20, 25, 0.72);
  backdrop-filter: blur(10px);
}

.image-lightbox-btn,
.image-lightbox-zoom-label {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 28px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: rgba(244, 244, 245, 0.86);
  cursor: pointer;
  transition: background-color 140ms ease, color 140ms ease;
}

.image-lightbox-btn {
  width: 28px;
}

.image-lightbox-zoom-label {
  min-width: 46px;
  padding: 0 6px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.image-lightbox-btn:hover,
.image-lightbox-zoom-label:hover {
  background: rgba(255, 255, 255, 0.12);
  color: #fff;
}

.image-lightbox-divider {
  width: 1px;
  height: 16px;
  margin: 0 2px;
  background: rgba(255, 255, 255, 0.16);
}

.image-lightbox-stage {
  flex: 1 1 auto;
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 0;
  padding: 24px 24px 0;
  overflow: hidden;
}

.image-lightbox-img {
  max-width: min(92vw, 1360px);
  max-height: calc(100vh - 96px);
  object-fit: contain;
  border-radius: 10px;
  box-shadow: 0 20px 56px rgba(0, 0, 0, 0.5);
  transition: transform 90ms ease-out;
  touch-action: none;
}

.lightbox-fade-enter-active,
.lightbox-fade-leave-active {
  transition: opacity 160ms ease;
}

.lightbox-fade-enter-from,
.lightbox-fade-leave-to {
  opacity: 0;
}

@media (prefers-reduced-motion: reduce) {
  .image-lightbox-img,
  .lightbox-fade-enter-active,
  .lightbox-fade-leave-active {
    transition: none;
  }
}
</style>
