<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { Quote } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { getAssistantSelection, quotePopoverPosition } from '@/utils/messageSelection'

const props = defineProps<{ root: HTMLElement | null; disabled?: boolean; sessionId?: string }>()
const emit = defineEmits<{ quote: [messageId: string, text: string] }>()
const { t } = useI18n()
const selected = shallowRef<ReturnType<typeof getAssistantSelection>>(null)
const popover = ref<HTMLElement | null>(null)
const position = ref<{ x: number; y: number } | null>(null)
let pointerDown = false

function dismiss() {
  selected.value = null
  position.value = null
}

async function updateSelection() {
  const root = props.root
  if (pointerDown || props.disabled || !root) return
  const selection = getAssistantSelection(root, document.getSelection())
  const rect = selection?.range.getBoundingClientRect()
  if (!selection || !rect || (!rect.width && !rect.height)) {
    dismiss()
    return
  }
  const bounds = root.getBoundingClientRect()
  const top = Math.max(0, bounds.top)
  const bottom = Math.min(window.innerHeight, bounds.bottom)
  if (rect.bottom <= top || rect.top >= bottom) {
    dismiss()
    return
  }
  selected.value = selection
  await nextTick()
  if (selected.value !== selection || !popover.value) return
  position.value = quotePopoverPosition(rect, popover.value.getBoundingClientRect(), {
    width: window.innerWidth, height: window.innerHeight, top, bottom,
  })
}

function onPointerDown(event: PointerEvent) {
  if (event.target instanceof Node && popover.value?.contains(event.target)) return
  pointerDown = event.button === 0
  dismiss()
}

function onPointerUp(event: PointerEvent) {
  pointerDown = false
  if (event.button === 0 && event.target instanceof Node && props.root?.contains(event.target)) void updateSelection()
}

function onPointerCancel() {
  pointerDown = false
  dismiss()
}

function onKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || !selected.value) return
  event.preventDefault()
  event.stopPropagation()
  dismiss()
}

function quote() {
  const value = selected.value
  if (!value) return
  document.getSelection()?.removeAllRanges()
  dismiss()
  emit('quote', value.messageId, value.text)
}

watch([() => props.disabled, () => props.sessionId], dismiss)
onMounted(() => {
  document.addEventListener('selectionchange', updateSelection)
  document.addEventListener('pointerdown', onPointerDown, true)
  document.addEventListener('pointerup', onPointerUp, true)
  document.addEventListener('pointercancel', onPointerCancel, true)
  window.addEventListener('keydown', onKeydown, true)
  window.addEventListener('scroll', dismiss, true)
  window.addEventListener('resize', dismiss)
})
onUnmounted(() => {
  document.removeEventListener('selectionchange', updateSelection)
  document.removeEventListener('pointerdown', onPointerDown, true)
  document.removeEventListener('pointerup', onPointerUp, true)
  document.removeEventListener('pointercancel', onPointerCancel, true)
  window.removeEventListener('keydown', onKeydown, true)
  window.removeEventListener('scroll', dismiss, true)
  window.removeEventListener('resize', dismiss)
})
</script>

<template>
  <Teleport to="body">
    <button
      v-if="selected" ref="popover" type="button" class="message-selection-popover fixed z-[84] inline-flex items-center gap-1.5 rounded-full px-3 py-1.5 text-sm"
      :style="position ? { left: `${position.x}px`, top: `${position.y}px` } : { visibility: 'hidden' }"
      @mousedown.prevent @click="quote"
    >
      <Quote :size="14" aria-hidden="true" />
      {{ t('quoteSelection') }}
    </button>
  </Teleport>
</template>

<style scoped>
.message-selection-popover {
  border: 1px solid var(--border-subtle);
  background: var(--bg-elevated);
  color: var(--text-primary);
  box-shadow: var(--floating-elevation-shadow);
  cursor: pointer;
}
.message-selection-popover:is(:hover, :focus-visible) { background: var(--bg-hover); }
</style>
