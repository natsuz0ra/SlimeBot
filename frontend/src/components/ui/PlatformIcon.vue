<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { MessageSquareText } from 'lucide-vue-next'
import { resolvePlatformIcon } from '@/utils/platformIcons'

const props = withDefaults(defineProps<{ platform?: string; size?: number }>(), { size: 16 })
const asset = computed(() => resolvePlatformIcon(props.platform))
const loaded = ref(false)
const failed = ref(false)

watch(() => asset.value?.path, () => {
  loaded.value = false
  failed.value = false
})
</script>

<template>
  <span class="platform-icon" :style="{ width: size + 'px', height: size + 'px' }" aria-hidden="true">
    <img
      v-if="asset && !failed"
      :key="asset.path"
      :src="asset.path"
      :class="{ 'platform-icon-probe': asset.maskColor }"
      alt=""
      draggable="false"
      @load="loaded = true"
      @error="failed = true"
    />
    <span
      v-if="asset?.maskColor && loaded && !failed"
      class="platform-icon-mask"
      :style="{ '--platform-icon-url': `url(${asset.path})`, backgroundColor: asset.maskColor }"
    />
    <MessageSquareText v-if="!asset || failed" :size="size" :stroke-width="1.75" />
  </span>
</template>

<style scoped>
.platform-icon { position: relative; display: inline-grid; place-items: center; flex: none; }
.platform-icon img { width: 100%; height: 100%; object-fit: contain; }
.platform-icon-probe { position: absolute; inset: 0; opacity: 0; }
.platform-icon-mask {
  width: 100%;
  height: 100%;
  mask: var(--platform-icon-url) center / contain no-repeat;
}
</style>
