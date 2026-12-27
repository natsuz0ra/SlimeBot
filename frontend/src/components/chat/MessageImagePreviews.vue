<script setup lang="ts">
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { ImageOff, ZoomIn } from 'lucide-vue-next'
import { openImageLightbox } from '@/composables/useImageLightbox'
import { computeFittedImageSize, getCachedImageDimensions, recordImageDimensions } from '@/utils/imageDimensions'
import { withWorkspaceImagePreviewWidth, type ResolvedMarkdownImage } from '@/utils/markdown'

const props = defineProps<{ images: ResolvedMarkdownImage[] }>()

const { t } = useI18n()
const failed = reactive(new Set<string>())
const loaded = reactive(new Set<string>())
const visibleImages = computed(() => props.images.filter(image => !image.inferred || !failed.has(image.src)))

function singleImageBoxStyle(src: string) {
  if (visibleImages.value.length > 1) return undefined
  const dims = getCachedImageDimensions(src)
  if (!dims) return undefined
  const box = computeFittedImageSize(dims.w, dims.h, 520, 400)
  return { width: `${box.width}px`, aspectRatio: `${dims.w} / ${dims.h}` }
}

function onImageLoad(src: string, event: Event) {
  const img = event.target instanceof HTMLImageElement ? event.target : null
  if (img && img.naturalWidth > 0 && img.naturalHeight > 0) {
    recordImageDimensions(src, img.naturalWidth, img.naturalHeight)
  }
  loaded.add(src)
}

function imageLabel(originalSrc: string): string {
  const clean = originalSrc.split(/[?#]/, 1)[0] ?? originalSrc
  const segments = clean.split(/[\\/]/)
  return segments[segments.length - 1] || originalSrc
}
</script>

<template>
  <div v-if="visibleImages.length" class="message-image-grid" :class="{ 'message-image-grid--multi': visibleImages.length > 1 }">
    <template v-for="image in visibleImages" :key="image.src">
      <button
        v-if="!failed.has(image.src)"
        type="button"
        class="message-image-preview"
        :class="{ 'message-image-preview--loaded': loaded.has(image.src) }"
        :style="singleImageBoxStyle(image.src)"
        :data-file-menu="image.isLocal ? 'true' : undefined"
        :data-file-path="image.isLocal ? image.originalSrc : undefined"
        :data-file-name="imageLabel(image.originalSrc)"
        :data-file-preview-url="image.src"
        v-tooltip="image.isLocal ? image.originalSrc : undefined"
        :aria-label="imageLabel(image.originalSrc)"
        @click="openImageLightbox({ ...image, alt: image.originalSrc })"
      >
        <img
          :src="withWorkspaceImagePreviewWidth(image.src)"
          :alt="image.originalSrc"
          loading="lazy"
          decoding="async"
          referrerpolicy="no-referrer"
          @load="onImageLoad(image.src, $event)"
          @error="failed.add(image.src)"
        />
        <span class="message-image-zoom" aria-hidden="true">
          <ZoomIn :size="14" />
        </span>
      </button>
      <div v-else class="message-image-fallback" role="status">
        <ImageOff :size="15" class="shrink-0" aria-hidden="true" />
        <span class="truncate">{{ t('messageImageUnavailable', { name: imageLabel(image.originalSrc) }) }}</span>
      </div>
    </template>
  </div>
</template>

<style scoped>
.message-image-grid {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  margin-top: 8px;
  max-width: 100%;
}

.message-image-grid--multi {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(220px, 100%), 1fr));
  align-items: start;
}

.message-image-preview {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  min-width: 160px;
  min-height: 120px;
  max-width: min(520px, 100%);
  overflow: hidden;
  border: 1px solid var(--border-subtle);
  border-radius: 12px;
  background: linear-gradient(
    90deg,
    var(--bg-subtle) 25%,
    var(--bg-hover) 50%,
    var(--bg-subtle) 75%
  );
  background-size: 200% 100%;
  animation: message-image-shimmer 1.6s ease-in-out infinite;
  contain: layout paint;
  cursor: zoom-in;
  transition: border-color 150ms ease, box-shadow 150ms ease;
}

.message-image-preview--loaded {
  min-width: 0;
  min-height: 0;
  background: var(--bg-subtle);
  animation: none;
}

@keyframes message-image-shimmer {
  0% { background-position: 200% 0; }
  100% { background-position: -200% 0; }
}

.message-image-grid--multi .message-image-preview {
  width: 100%;
  min-width: 0;
  height: 200px;
  max-width: 100%;
}

.message-image-preview:hover,
.message-image-preview:focus-visible {
  border-color: var(--input-border, var(--border-subtle));
  box-shadow: 0 4px 14px rgba(15, 23, 42, 0.08);
}

.message-image-preview img {
  display: block;
  max-width: 100%;
  max-height: 400px;
  width: auto;
  height: auto;
  object-fit: contain;
}

.message-image-grid--multi .message-image-preview img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.message-image-zoom {
  position: absolute;
  top: 8px;
  right: 8px;
  display: grid;
  width: 28px;
  height: 28px;
  place-items: center;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--bg-elevated);
  color: var(--text-primary);
  opacity: 0;
  pointer-events: none;
  box-shadow: 0 2px 8px rgba(15, 23, 42, 0.12);
  transition: opacity 150ms ease;
}

.message-image-preview:hover .message-image-zoom,
.message-image-preview:focus-visible .message-image-zoom {
  opacity: 0.94;
}

.message-image-fallback {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 8px 12px;
  border: 1px dashed var(--border-subtle);
  border-radius: 10px;
  background: var(--bg-subtle);
  color: var(--text-muted);
  font-size: 12px;
}

@media (prefers-reduced-motion: reduce) {
  .message-image-preview,
  .message-image-zoom {
    transition: none;
    animation: none;
  }
  .message-image-preview {
    background: var(--bg-subtle);
  }
}
</style>
