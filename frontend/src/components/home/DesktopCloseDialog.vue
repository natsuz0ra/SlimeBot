<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check } from 'lucide-vue-next'
import AppDialog from '@/components/ui/AppDialog.vue'

const props = defineProps<{
  visible: boolean
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  confirm: [payload: { action: 'tray' | 'quit'; remember: boolean }]
}>()

const { t } = useI18n()
const rememberChoice = ref(false)
const submitting = ref(false)

watch(() => props.visible, (open) => {
  if (open) {
    rememberChoice.value = false
    submitting.value = false
  }
})

function choose(action: 'tray' | 'quit') {
  if (submitting.value) return
  submitting.value = true
  emit('confirm', { action, remember: rememberChoice.value })
}

function onCancel() {
  emit('update:visible', false)
}
</script>

<template>
  <AppDialog
    :visible="visible"
    :title="t('desktopCloseTitle')"
    variant="glass"
    width="410px"
    @update:visible="emit('update:visible', $event)"
    @cancel="onCancel"
  >
    <div class="close-dialog-body">
      <p class="close-dialog-message">{{ t('desktopCloseMessage') }}</p>

      <label class="close-remember-row">
        <input v-model="rememberChoice" type="checkbox" class="sr-only">
        <span class="close-remember-box" :class="{ 'is-checked': rememberChoice }" aria-hidden="true">
          <Check v-if="rememberChoice" :size="11" :stroke-width="2.8" />
        </span>
        <span class="close-remember-copy">
          <span>{{ t('desktopCloseRemember') }}</span>
          <small>{{ t('desktopCloseRememberHint') }}</small>
        </span>
      </label>
    </div>

    <template #footer>
      <button type="button" class="close-btn close-btn--cancel" :disabled="submitting" @click="onCancel">
        <span class="control-label">{{ t('cancel') }}</span>
      </button>
      <button type="button" class="close-btn close-btn--background" :disabled="submitting" @click="choose('tray')">
        <span class="control-label">{{ t('desktopCloseBackground') }}</span>
      </button>
      <button type="button" class="close-btn close-btn--quit" :disabled="submitting" @click="choose('quit')">
        <span class="control-label">{{ t('desktopCloseQuitNow') }}</span>
      </button>
    </template>
  </AppDialog>
</template>

<style scoped>
.close-dialog-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.close-dialog-message {
  margin: 0;
  font-size: 14px;
  line-height: 1.65;
  color: var(--text-secondary);
}

.close-remember-row {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 2px 0;
  cursor: pointer;
  user-select: none;
}

.close-remember-box {
  flex-shrink: 0;
  margin-top: 2px;
  width: 16px;
  height: 16px;
  border-radius: 5px;
  border: 1.5px solid var(--border-strong);
  background: var(--bg-main);
  color: #fff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition: border-color 140ms ease, background 140ms ease;
}

.close-remember-box.is-checked {
  border-color: var(--sb-brand);
  background: var(--sb-brand);
}

.close-remember-copy {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 13px;
  color: var(--text-primary);
}

.close-remember-copy small {
  font-size: 12px;
  color: var(--text-muted);
}

.close-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 7px 14px;
  border-radius: 8px;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  transition: background 140ms ease, border-color 140ms ease, color 140ms ease, opacity 140ms ease;
}

.close-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.close-btn:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.close-btn--cancel {
  border: 1px solid var(--border-default);
  background: transparent;
  color: var(--text-secondary);
}

.close-btn--cancel:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.close-btn--background {
  border: 1px solid transparent;
  background: var(--color-primary);
  color: #fff;
}

.close-btn--background:hover:not(:disabled) {
  background: var(--color-primary-hover);
}

.close-btn--quit {
  border: 1px solid var(--danger-alpha-24);
  background: var(--danger-alpha-08);
  color: var(--color-danger);
}

.close-btn--quit:hover:not(:disabled) {
  background: var(--danger-alpha-16);
  border-color: var(--danger-alpha-30);
}
</style>
