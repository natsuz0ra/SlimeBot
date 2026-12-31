<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { X } from 'lucide-vue-next'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { ownsModalKeyboard, modalFocusableElements } from '@/utils/dialogFocus'
import { isMaskSelfEvent, shouldCloseOnMaskInteraction } from '@/utils/dialogMask'

const { t } = useI18n()

const props = withDefaults(
  defineProps<{
    visible: boolean
    title?: string
    confirmText?: string
    cancelText?: string
    confirmLoading?: boolean
    confirmDanger?: boolean
    width?: string
    hideFooter?: boolean
    showClose?: boolean
    closeDisabled?: boolean
    showCancel?: boolean
    closeOnMask?: boolean
    closeOnEsc?: boolean
    compact?: boolean
    largeTitle?: boolean
    variant?: 'glass' | 'settings'
  }>(),
  {
    confirmText: undefined,
    cancelText: undefined,
    confirmLoading: false,
    confirmDanger: false,
    width: '480px',
    hideFooter: false,
    showClose: true,
    closeDisabled: false,
    showCancel: true,
    closeOnMask: true,
    closeOnEsc: true,
    compact: false,
    largeTitle: false,
  },
)

const resolvedConfirmText = computed(() => props.confirmText ?? t('confirm'))
const resolvedCancelText = computed(() => props.cancelText ?? t('cancel'))

const emit = defineEmits<{
  'update:visible': [value: boolean]
  confirm: []
  cancel: []
}>()

const titleId = `dialog-title-${Math.random().toString(36).slice(2, 10)}`
const pointerDownStartedOnMask = ref(false)
const panelRef = ref<HTMLElement | null>(null)
let previouslyFocused: HTMLElement | null = null

function focusableElements() {
  return panelRef.value ? modalFocusableElements(panelRef.value) : []
}

function restoreFocus() {
  if (previouslyFocused?.isConnected) previouslyFocused.focus()
  previouslyFocused = null
}

function close() {
  emit('update:visible', false)
  emit('cancel')
}

function onConfirm() {
  emit('confirm')
}

function onKeydown(e: KeyboardEvent) {
  if (!props.visible || !ownsModalKeyboard(panelRef.value)) return
  if (e.key === 'Escape' && props.closeOnEsc) { e.preventDefault(); close(); return }
  const isTab = e.key === 'Tab'
  if (!isTab || !props.visible || !panelRef.value) return

  const elements = focusableElements()
  if (elements.length === 0) {
    e.preventDefault()
    panelRef.value.focus()
    return
  }

  const first = elements[0]!
  const last = elements[elements.length - 1]!
  const activeElement = document.activeElement
  if (e.shiftKey && (activeElement === first || !panelRef.value.contains(activeElement))) {
    e.preventDefault()
    last.focus()
  } else if (!e.shiftKey && (activeElement === last || !panelRef.value.contains(activeElement))) {
    e.preventDefault()
    first.focus()
  }
}

function onMaskPointerDown(e: PointerEvent) {
  pointerDownStartedOnMask.value = isMaskSelfEvent(e)
}

function onMaskClick(e: MouseEvent) {
  if (shouldCloseOnMaskInteraction({
    closeOnMask: props.closeOnMask,
    pointerDownStartedOnMask: pointerDownStartedOnMask.value,
    eventTarget: e.target,
    eventCurrentTarget: e.currentTarget,
  })) {
    close()
  }
  pointerDownStartedOnMask.value = false
}

watch(
  () => props.visible,
  async (visible) => {
    if (visible) {
      previouslyFocused = document.activeElement instanceof HTMLElement ? document.activeElement : null
      await nextTick()
      const firstFocusable = panelRef.value?.querySelector<HTMLElement>('[autofocus]') ?? focusableElements()[0]
      if (firstFocusable) firstFocusable.focus()
      else panelRef.value?.focus()
      return
    }
    restoreFocus()
  },
  { immediate: true, flush: 'post' },
)

onMounted(() => document.addEventListener('keydown', onKeydown))
onUnmounted(() => {
  document.removeEventListener('keydown', onKeydown)
  restoreFocus()
})
</script>

<template>
  <Teleport to="body">
    <Transition name="dialog-fade">
      <div
        v-if="visible"
        class="fixed inset-0 z-[200] flex items-center justify-center p-4"
        :class="variant ? 'dialog-glass-backdrop' : 'dialog-backdrop'"
        :style="variant === 'settings' ? { zIndex: 100 } : undefined"
        @pointerdown="onMaskPointerDown"
        @click="onMaskClick"
      >
        <div
          ref="panelRef"
          class="dialog-panel relative flex flex-col overflow-hidden"
          :class="{ 'dialog-glass-panel': variant, 'dialog-settings-panel': variant === 'settings' }"
          :style="{ width: '100%', maxWidth: width, maxHeight: '90vh' }"
          role="dialog"
          aria-modal="true"
          :data-modal-layer="variant === 'settings' ? 100 : 200"
          tabindex="-1"
          :aria-labelledby="title ? titleId : undefined"
          @click.stop
        >
          <div
            class="flex items-center justify-between dialog-header"
            :class="compact ? 'px-4 py-2' : 'px-5 py-3'"
          >
            <span
              :id="titleId"
              class="font-semibold dialog-title"
              :class="compact ? (largeTitle ? 'text-base' : 'text-sm') : 'text-base'"
            >{{ title }}</span>
            <button
              v-if="showClose"
              :disabled="closeDisabled"
              :aria-label="t('close')"
              type="button"
              class="w-7 h-7 flex items-center justify-center rounded-lg transition-all duration-150 cursor-pointer dialog-close-btn"
              @click="!closeDisabled && close()"
            >
              <X :size="15" :stroke-width="1.75" aria-hidden="true" />
            </button>
          </div>

          <div class="flex-1 min-h-0" :class="variant === 'settings' ? 'overflow-hidden' : ['overflow-y-auto', compact ? 'px-4 py-3' : 'px-5 py-4']">
            <slot />
          </div>

          <div
            v-if="!hideFooter"
            class="flex items-center justify-end gap-2 dialog-footer"
            :class="compact ? 'px-4 py-2' : 'px-5 py-3'"
          >
            <slot name="footer">
              <button
                v-if="showCancel"
                type="button"
                class="inline-flex items-center justify-center px-4 py-2 text-sm rounded-xl transition-all duration-150 cursor-pointer dialog-cancel-btn"
                @click="close"
              >
                <span class="control-label">{{ resolvedCancelText }}</span>
              </button>
              <button
                type="button"
                class="inline-flex items-center justify-center gap-1.5 px-4 py-2 text-sm rounded-xl text-white transition-all duration-150 cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
                :class="confirmDanger ? 'dialog-confirm-danger' : 'dialog-confirm-primary'"
                :disabled="confirmLoading"
                @click="onConfirm"
              >
                <LoadingSpinner v-if="confirmLoading" size-class="w-3.5 h-3.5" tone="current" />
                <span class="control-label">{{ resolvedConfirmText }}</span>
              </button>
            </slot>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.dialog-panel {
  border-radius: 16px;
  background: var(--glass-dialog-bg);
  -webkit-backdrop-filter: var(--glass-dialog-blur);
  backdrop-filter: var(--glass-dialog-blur);
  border: 0.5px solid var(--glass-menu-border);
  box-shadow: var(--glass-menu-shadow);
}

.dialog-backdrop {
  background: var(--glass-dialog-scrim);
  -webkit-backdrop-filter: blur(4px);
  backdrop-filter: blur(4px);
}
.dialog-glass-backdrop {
  background: var(--glass-dialog-scrim);
  -webkit-backdrop-filter: blur(6px);
  backdrop-filter: blur(6px);
}
.dialog-panel.dialog-settings-panel {
  border-radius: 14px;
  background: var(--glass-modal);
  -webkit-backdrop-filter: var(--glass-blur-l3);
  backdrop-filter: var(--glass-blur-l3);
  border: 0.5px solid var(--glass-menu-border);
  box-shadow: var(--glass-menu-shadow);
}
.dialog-settings-panel { height: min(680px, calc(100dvh - 64px)); }
.dialog-settings-panel .dialog-header { height: 44px; flex-shrink: 0; }

.dialog-cancel-btn {
  background: var(--glass-dialog-cancel-bg);
  border: 1px solid var(--glass-dialog-cancel-border);
  color: var(--text-primary);
}
.dialog-cancel-btn:hover:not(:disabled) {
  background: var(--glass-dialog-cancel-hover);
}

.dialog-title {
  color: var(--text-primary);
}

.dialog-close-btn {
  color: var(--text-muted);
  outline: none;
}
.dialog-close-btn:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
}
.dialog-close-btn:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.dialog-close-btn:disabled {
  opacity: 0.38;
  cursor: not-allowed;
}

.dialog-confirm-primary {
  background: var(--color-primary);
  box-shadow: none;
}
.dialog-confirm-primary:hover:not(:disabled) {
  background: var(--color-primary-hover);
  box-shadow: none;
  transform: none;
}

.dialog-confirm-danger {
  background: var(--color-danger);
  box-shadow: none;
}
.dialog-confirm-danger:hover:not(:disabled) {
  background: #dc2626;
  box-shadow: none;
  transform: none;
}

.dialog-fade-enter-active,
.dialog-fade-leave-active {
  transition: opacity 180ms ease-out;
}
.dialog-fade-enter-active .dialog-panel:not(.dialog-settings-panel),
.dialog-fade-leave-active .dialog-panel:not(.dialog-settings-panel) {
  will-change: transform, opacity;
  transition: transform 200ms cubic-bezier(0.16, 1, 0.3, 1), opacity 180ms ease-out;
}
.dialog-fade-enter-from,
.dialog-fade-leave-to {
  opacity: 0;
}
.dialog-fade-enter-from .dialog-panel:not(.dialog-settings-panel),
.dialog-fade-leave-to .dialog-panel:not(.dialog-settings-panel) {
  transform: translateY(8px) scale(.97);
  opacity: 0;
}
@media (prefers-reduced-motion: reduce) {
  .dialog-fade-enter-active, .dialog-fade-leave-active,
  .dialog-fade-enter-active .dialog-panel:not(.dialog-settings-panel),
  .dialog-fade-leave-active .dialog-panel:not(.dialog-settings-panel) { transition: none; }
}
</style>
