<script setup lang="ts">
import { LoaderCircle } from 'lucide-vue-next'

withDefaults(
  defineProps<{
    sizeClass?: string
    tone?: 'accent' | 'current'
  }>(),
  { sizeClass: 'w-5 h-5', tone: 'accent' },
)
</script>

<template>
  <LoaderCircle
    :class="['animate-spin', sizeClass, { 'loading-spinner-accent': tone === 'accent' }]"
    :stroke-width="1.75"
    aria-hidden="true"
  />
</template>

<style scoped>
.loading-spinner-accent {
  color: var(--sb-brand);
}
</style>
