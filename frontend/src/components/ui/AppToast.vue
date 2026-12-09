<script setup lang="ts">
import { Check, CircleX, Info, TriangleAlert, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { dismiss, pause, resume, toastState } from '@/composables/useToast'

const { t } = useI18n()
const icons = { success: Check, error: CircleX, warning: TriangleAlert, info: Info }

function onFocusOut(id: number, event: FocusEvent) {
  const next = event.relatedTarget
  if (next instanceof Node && (event.currentTarget as HTMLElement).contains(next)) return
  resume(id, 'focus')
}

function pinLeavingToast(element: Element) {
  // Keep the departing card in place while the remaining cards move into its space.
  const card = element as HTMLElement
  card.style.insetBlockStart = `${card.offsetTop}px`
  card.style.inlineSize = `${card.offsetWidth}px`
}
</script>

<template>
  <Teleport to="body">
    <div class="toast-stack flex flex-col gap-2" role="status">
      <TransitionGroup name="toast" @before-leave="pinLeavingToast">
        <div
          v-for="item in toastState.items"
          :key="item.id"
          class="toast-item"
          :class="[`toast-${item.type}`, { 'toast-paused': item.paused }]"
          :style="{ '--toast-duration': `${item.duration}ms` }"
          @mouseenter="pause(item.id, 'hover')"
          @mouseleave="resume(item.id, 'hover')"
          @focusin="pause(item.id, 'focus')"
          @focusout="onFocusOut(item.id, $event)"
        >
          <span class="toast-icon" aria-hidden="true">
            <component :is="icons[item.type]" :size="14" />
          </span>
          <span class="toast-message">{{ item.message }}</span>
          <button class="toast-close" type="button" :aria-label="t('close')" @click="dismiss(item.id)">
            <X :size="14" aria-hidden="true" />
          </button>
          <span class="toast-progress" aria-hidden="true" />
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>

<style scoped>
.toast-stack {
  position: fixed;
  inset-block-start: max(16px, calc(env(titlebar-area-y, 0px) + env(titlebar-area-height, 0px) + 8px));
  inset-inline-end: 16px;
  z-index: 100000;
  min-inline-size: min(280px, calc(100vw - 32px));
  max-inline-size: min(400px, calc(100vw - 32px));
  pointer-events: none;
}

:global(body:has(.inspector-browser) .toast-stack) {
  position-anchor: --workspace-browser;
  inset-inline-end: calc(anchor(left, 65%) + 16px);
  min-inline-size: min(280px, 32vw);
  max-inline-size: min(400px, 36vw);
}

.toast-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 10px 10px 13px;
  overflow: hidden;
  pointer-events: auto;
  border: 1px solid var(--border-default);
  border-radius: 12px;
  background: var(--glass-popover);
  backdrop-filter: blur(16px);
  box-shadow: var(--menu-shadow);
}

.toast-item::before {
  content: '';
  position: absolute;
  inset: 8px auto 8px 0;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: var(--toast-accent);
}

.toast-success { --toast-accent: var(--color-success); }
.toast-error { --toast-accent: var(--color-danger); }
.toast-warning { --toast-accent: var(--color-warning); }
.toast-info { --toast-accent: var(--sb-brand); }

.toast-icon,
.toast-close {
  display: grid;
  flex: none;
  place-items: center;
  width: 22px;
  height: 22px;
}

.toast-icon {
  border-radius: 50%;
  color: var(--toast-accent);
  background: color-mix(in srgb, var(--toast-accent) 14%, transparent);
}

.toast-message {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
  color: var(--text-primary);
  font-size: 14px;
  line-height: 1.5;
}

.toast-close {
  cursor: pointer;
  border-radius: 6px;
  color: var(--text-muted);
}

.toast-close:hover {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.toast-close:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.toast-progress {
  position: absolute;
  inset: auto 0 0;
  height: 2px;
  background: var(--toast-accent);
  opacity: 0.45;
  transform-origin: left center;
  animation: toast-countdown var(--toast-duration) linear both;
}

.toast-paused .toast-progress {
  animation-play-state: paused;
}

@keyframes toast-countdown {
  from { transform: scaleX(1); }
  to { transform: scaleX(0); }
}

.toast-enter-active {
  transition: opacity 360ms var(--ease-out-expo), transform 360ms var(--ease-out-expo), filter 360ms var(--ease-out-expo);
}

.toast-leave-active {
  position: absolute;
  inset-inline-end: 0;
  pointer-events: none;
  transition: opacity 260ms ease-in, transform 260ms ease-in, filter 260ms ease-in;
}

.toast-enter-to,
.toast-leave-from {
  opacity: 1;
  transform: scale(1);
  filter: blur(0);
}

.toast-enter-from {
  opacity: 0;
  transform: scale(0.90);
  filter: blur(6px);
}

.toast-leave-to {
  opacity: 0;
  transform: scale(0.92);
  filter: blur(5px);
}

.toast-move {
  transition: transform 320ms var(--ease-out-smooth);
}

@media (prefers-reduced-motion: reduce) {
  .toast-enter-active,
  .toast-leave-active {
    transition: opacity 100ms ease;
  }

  .toast-enter-from,
  .toast-enter-to,
  .toast-leave-from,
  .toast-leave-to {
    transform: none;
    filter: none;
  }

  .toast-move {
    transition: none;
  }

  .toast-progress {
    display: none;
  }
}
</style>
