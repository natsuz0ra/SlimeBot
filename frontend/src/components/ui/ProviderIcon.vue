<script lang="ts">
import { shallowRef } from 'vue'

const loadedIcons = shallowRef(new Set<string>())
</script>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { Server } from 'lucide-vue-next'
import { resolveProviderIcon } from '@/utils/providerIcons'
import type { ModelProvider } from '@/types/settings'

const props = withDefaults(defineProps<{ icon?: string; protocol?: ModelProvider; size?: number }>(), { size: 16 })
const failed = shallowRef(new Set<string>())
const asset = computed(() => resolveProviderIcon(props.icon, props.protocol, failed.value))
const maskReady = computed(() => !!asset.value?.mask && loadedIcons.value.has(asset.value.name))

watch(() => [props.icon, props.protocol], () => {
  failed.value = new Set()
})

function imageLoaded(event: Event) {
  const name = (event.currentTarget as HTMLImageElement).dataset.icon!
  if (!loadedIcons.value.has(name)) {
    loadedIcons.value = new Set([...loadedIcons.value, name])
  }
}

function imageFailed(event: Event) {
  const name = (event.currentTarget as HTMLImageElement).dataset.icon!
  failed.value = new Set([...failed.value, name])
}
</script>

<template>
  <span class="provider-icon" :style="{ width: size + 'px', height: size + 'px' }" aria-hidden="true">
    <span v-if="asset" class="provider-icon-art" :class="{ 'provider-icon-tile': asset.tile }">
      <img
        :key="asset.name"
        :src="asset.path"
        :data-icon="asset.name"
        :class="{ 'provider-icon-probe': asset.mask }"
        alt=""
        loading="lazy"
        draggable="false"
        @load="imageLoaded"
        @error="imageFailed"
      />
      <span
        v-if="maskReady"
        class="provider-icon-mask"
        :style="{ '--icon-url': `url(${asset.path})` }"
      />
    </span>
    <Server v-else :size="size" :stroke-width="1.75" />
  </span>
</template>

<style scoped>
.provider-icon { display: inline-grid; place-items: center; flex: none; }
.provider-icon-art { position: relative; width: 100%; height: 100%; display: grid; place-items: center; }
.provider-icon-art img { width: 100%; height: 100%; object-fit: contain; }
.provider-icon-tile { width: 82%; height: 82%; }
.provider-icon-probe { position: absolute; inset: 0; opacity: 0; pointer-events: none; }
.provider-icon-mask {
  width: 100%;
  height: 100%;
  background: currentColor;
  -webkit-mask: var(--icon-url) center / contain no-repeat;
  mask: var(--icon-url) center / contain no-repeat;
}
</style>
