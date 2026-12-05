<script setup lang="ts">
import { reactive } from 'vue'
import { openImageLightbox } from '@/composables/useImageLightbox'
import type { ResolvedMarkdownImage } from '@/utils/markdown'

defineProps<{ images: ResolvedMarkdownImage[] }>()

const failed = reactive(new Set<string>())
</script>

<template>
  <template v-for="image in images" :key="image.src">
    <button
      v-if="!failed.has(image.src)"
      type="button"
      class="message-image-preview"
      @click="openImageLightbox({ ...image, alt: image.originalSrc })"
    >
      <img
        :src="image.src"
        :alt="image.originalSrc"
        loading="lazy"
        decoding="async"
        referrerpolicy="no-referrer"
        @error="failed.add(image.src)"
      />
    </button>
  </template>
</template>

<style scoped>
.message-image-preview {
  display: block;
  max-width: 100%;
  margin-top: 6px;
  overflow: hidden;
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  cursor: zoom-in;
}

.message-image-preview img {
  display: block;
  max-width: 100%;
  max-height: 420px;
  object-fit: contain;
}
</style>
