<script setup lang="ts">
import { computed, ref, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    text: string
    contentClass?: string
    wrapperClass?: string
    inheritGroup?: boolean
  }>(),
  {
    contentClass: '',
    wrapperClass: '',
    inheritGroup: false,
  },
)

const lineRef = ref<HTMLElement | null>(null)
const overflow = ref(false)
const tooltipAnchor = computed(() => props.inheritGroup ? 'parent' : undefined)

function measure() {
  const line = lineRef.value
  overflow.value = Boolean(line && line.scrollWidth > line.clientWidth + 1)
}

watch(lineRef, (line, _, onCleanup) => {
  if (!line) return
  measure()
  const observer = new ResizeObserver(measure)
  observer.observe(line)
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })

watch(() => props.text, measure, { flush: 'post' })
</script>

<template>
  <span
    v-tooltip:[tooltipAnchor]="overflow ? text : undefined"
    class="relative inline-flex max-w-full min-w-0 align-bottom"
    :class="wrapperClass"
  >
    <span
      ref="lineRef"
      class="block min-w-0 truncate"
      :class="contentClass"
    >{{ text }}</span>
  </span>
</template>
