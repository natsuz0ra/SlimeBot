<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { voiceShortcutFromEvent } from '@/utils/voiceInput'

const props = defineProps<{ modelValue: string; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useI18n()

function capture(event: KeyboardEvent) {
  if (props.disabled || event.isComposing) return
  event.preventDefault()
  event.stopPropagation()
  if ((event.key === 'Backspace' || event.key === 'Delete') && !event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey) {
    emit('update:modelValue', '')
    return
  }
  const shortcut = voiceShortcutFromEvent(event)
  if (shortcut) emit('update:modelValue', shortcut)
}
</script>

<template>
  <div class="voice-shortcut">
    <input :value="modelValue" readonly :disabled="disabled" :aria-label="t('voiceShortcut')"
      :placeholder="t('voiceShortcutDisabled')" @keydown="capture" />
    <button type="button" class="voice-shortcut-reset" :disabled="disabled" @click="emit('update:modelValue', 'mod+shift+d')">{{ t('voiceShortcutReset') }}</button>
    <p class="settings-item-sub">{{ t('voiceShortcutHint') }}</p>
  </div>
</template>

<style scoped>
.voice-shortcut { display: grid; grid-template-columns: minmax(130px, 220px) auto; gap: 6px; align-items: center; }
.voice-shortcut input { min-width: 0; padding: 6px 9px; background: var(--input-bg); border: 1px solid var(--input-border); border-radius: 8px; color: var(--text-primary); font-size: 12px; }
.voice-shortcut-reset { padding: 4px 8px; border: 1px solid var(--border-default); border-radius: 7px; color: var(--text-primary); font-size: 12px; }
.voice-shortcut p { grid-column: 1 / -1; }
.voice-shortcut button:disabled, .voice-shortcut input:disabled { opacity: .45; }
</style>
