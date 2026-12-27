<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(defineProps<{
  open: boolean
  animate?: boolean
}>(), { animate: true })

const emit = defineEmits<{ settled: [] }>()
const hasOpened = computed<boolean>(previous => previous || props.open)
const animateFirstOpen = !props.open

function supportsMotion() {
  return typeof window !== 'undefined'
    && window.CSS?.supports('interpolate-size', 'allow-keywords')
    && !window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
}
</script>

<template>
  <div class="chat-collapse" :inert="open ? undefined : true">
    <Transition
      v-if="hasOpened"
      name="chat-collapse"
      :appear="animateFirstOpen"
      :css="animate && supportsMotion()"
      @after-enter="open && emit('settled')"
      @after-leave="!open && emit('settled')"
    >
      <div v-if="open" class="chat-collapse-content">
        <slot />
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.chat-collapse {
  min-width: 0;
}

.chat-collapse-content {
  display: flow-root;
}

@supports (interpolate-size: allow-keywords) {
  @media (prefers-reduced-motion: no-preference) {
    .chat-collapse-enter-active,
    .chat-collapse-leave-active {
      interpolate-size: allow-keywords;
      height: auto;
      overflow: clip;
      transition: height 200ms var(--ease-out-expo);
    }

    .chat-collapse-enter-from,
    .chat-collapse-leave-to {
      height: 0;
    }
  }
}
</style>
