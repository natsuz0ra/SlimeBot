<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getThinkingPreviewLine, getThinkingPreviewLineIndex } from '@/utils/thinkingPreview'

const props = withDefaults(defineProps<{
  content: string
  done: boolean
  durationMs?: number
  variant?: 'default' | 'subagent'
}>(), {
  variant: 'default',
})

const { t } = useI18n()
const expanded = ref(false)

const durationText = computed(() => {
  if (!props.durationMs) return ''
  return (props.durationMs / 1000).toFixed(1) + 's'
})

const hasVisibleContent = computed(() => props.content.trim() !== '')
const previewLine = computed(() => getThinkingPreviewLine(props.content))
const previewLineKey = computed(() => getThinkingPreviewLineIndex(props.content))

const summaryText = computed(() => {
  if (props.variant === 'subagent') {
    if (!props.done) return t('subagentThinkingLabel')
    if (durationText.value) return t('subagentThoughtFor', { duration: durationText.value })
    return t('subagentThoughtLabel')
  }
  if (!props.done) return t('thinkingLabel')
  if (durationText.value) return t('thoughtFor', { duration: durationText.value })
  return t('thinkingLabel')
})

const canToggle = computed(() => props.done && hasVisibleContent.value)
</script>

<template>
  <div class="thinking-block">
    <button
      type="button"
      class="thinking-summary"
      :aria-expanded="canToggle ? expanded : undefined"
      @click="canToggle && (expanded = !expanded)"
    >
      <svg
        class="thinking-dot"
        :class="{ 'thinking-dot--pulsing': !done }"
        viewBox="0 0 8 8"
        width="8"
        height="8"
        aria-hidden="true"
      >
        <circle cx="4" cy="4" r="4" fill="currentColor" />
      </svg>

      <span class="thinking-summary-text">{{ summaryText }}</span>

      <span v-if="!done && previewLine" class="thinking-preview" aria-live="polite">
        <Transition name="thinking-preview-slide" mode="out-in">
          <span :key="previewLineKey" class="thinking-preview-line">{{ previewLine }}</span>
        </Transition>
      </span>

      <svg
        v-if="canToggle"
        class="thinking-chevron"
        :class="{ 'thinking-chevron--open': expanded }"
        viewBox="0 0 16 16"
        width="14"
        height="14"
        fill="none"
        stroke="currentColor"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="M4 6l4 4 4-4" />
      </svg>
    </button>

    <Transition name="thinking-expand">
      <div v-if="hasVisibleContent && done && expanded" class="thinking-content-shell">
        <div class="thinking-content-inner">
          <div class="thinking-content">
            <pre class="thinking-content-text sb-scrollbar">{{ content }}</pre>
          </div>
        </div>
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.thinking-block {
  display: flex;
  flex-direction: column;
  gap: 0;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
  overflow: hidden;
  transition: border-color 150ms ease, background-color 150ms ease;
}

.thinking-block:hover {
  border-color: var(--border-default);
}

.thinking-summary {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-height: 34px;
  padding: 7px 12px;
  background: none;
  border: none;
  cursor: default;
  color: var(--text-secondary);
  font-size: 13px;
  font-weight: 500;
  line-height: 1;
  text-align: left;
  transition: background-color 150ms ease;
}

.thinking-summary[aria-expanded] {
  cursor: pointer;
}

.thinking-summary[aria-expanded]:hover {
  background: var(--bg-hover);
}

.thinking-summary[aria-expanded]:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
  border-radius: 8px;
}

.thinking-dot {
  flex-shrink: 0;
  color: var(--text-muted);
}

.thinking-dot--pulsing {
  color: var(--sb-brand);
  animation: thinking-pulse 1.6s ease-in-out infinite;
  will-change: opacity;
}

@keyframes thinking-pulse {
  0%, 100% {
    opacity: 1;
  }
  50% {
    opacity: 0.35;
  }
}

.thinking-summary-text {
  flex: 0 0 auto;
  color: var(--text-secondary);
  font-weight: 550;
  white-space: nowrap;
}

.thinking-preview {
  position: relative;
  flex: 1 1 auto;
  min-width: 0;
  height: 1.2em;
  overflow: hidden;
  margin-left: 4px;
  margin-right: 8px;
  color: var(--text-muted);
  font-size: 12px;
  font-weight: 400;
  line-height: 1.2;
}

.thinking-preview-line {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.thinking-chevron {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  font-size: 0;
  flex-shrink: 0;
  margin-left: auto;
  color: var(--text-muted);
  transition: transform 150ms ease;
  transform: rotate(-90deg);
}

.thinking-chevron--open {
  transform: rotate(0deg);
}

.thinking-content {
  border-left: 2px solid var(--border-strong);
  margin: 0 12px 10px 12px;
  padding: 6px 10px;
  background: transparent;
}

.thinking-content-text {
  margin: 0;
  color: var(--text-secondary);
  font-size: 13px;
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 240px;
  overflow-y: auto;
  scrollbar-gutter: stable;
}

.thinking-content-shell {
  display: grid;
  grid-template-rows: 1fr;
  min-width: 0;
  overflow: hidden;
}

.thinking-content-inner {
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.thinking-expand-enter-active,
.thinking-expand-leave-active {
  transition: grid-template-rows 200ms var(--ease-out-expo);
}

.thinking-expand-enter-from,
.thinking-expand-leave-to {
  grid-template-rows: 0fr;
}

.thinking-expand-leave-active {
  pointer-events: none;
}

.thinking-preview-slide-enter-active,
.thinking-preview-slide-leave-active {
  transition: opacity 160ms ease, transform 160ms ease;
}

.thinking-preview-slide-enter-from {
  opacity: 0;
  transform: translateY(0.65em);
}

.thinking-preview-slide-leave-to {
  opacity: 0;
  transform: translateY(-0.65em);
}

@media (prefers-reduced-motion: reduce) {
  .thinking-dot--pulsing {
    animation: none;
  }

  .thinking-chevron {
    transition: none;
  }

  .thinking-preview-slide-enter-active,
  .thinking-preview-slide-leave-active,
  .thinking-expand-enter-active,
  .thinking-expand-leave-active {
    transition: none;
  }
}
</style>
