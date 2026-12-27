<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'

const props = withDefaults(defineProps<{
  open: boolean
  animate?: boolean
}>(), { animate: true })

const emit = defineEmits<{ settled: [] }>()
const initiallyOpen = props.open
const hasOpened = ref(props.open)
const visible = ref(props.open)

function supportsMotion() {
  return typeof window !== 'undefined'
    && window.CSS?.supports('interpolate-size', 'allow-keywords')
    && !window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
}

watch([() => props.open, () => props.animate], async ([open, animate], [wasOpen], onCleanup) => {
  if (!open) {
    if (visible.value) visible.value = false
    else if (wasOpen && hasOpened.value) emit('settled')
    return
  }

  if (hasOpened.value || !animate || !supportsMotion()) {
    hasOpened.value = true
    visible.value = true
    return
  }

  // Mount the slot before starting the first enter transition.
  let cancelled = false
  let frame: number | undefined
  onCleanup(() => {
    cancelled = true
    if (frame !== undefined) cancelAnimationFrame(frame)
  })
  hasOpened.value = true
  await nextTick()
  if (cancelled) return
  frame = requestAnimationFrame(() => {
    frame = requestAnimationFrame(() => { visible.value = true })
  })
})
</script>

<template>
  <div class="chat-collapse" :inert="open && visible ? undefined : true">
    <Transition
      v-if="hasOpened"
      name="chat-collapse"
      :appear="!initiallyOpen"
      :css="animate && supportsMotion()"
      @after-enter="open && emit('settled')"
      @after-leave="!open && emit('settled')"
    >
      <div v-show="visible" class="chat-collapse-clip">
        <div class="chat-collapse-content">
          <slot />
        </div>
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
  contain: layout style;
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
