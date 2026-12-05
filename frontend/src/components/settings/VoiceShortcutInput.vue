<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import { voiceShortcutFromEvent } from '@/utils/voiceInput'

const props = defineProps<{ modelValue: string; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useI18n()
const isMac = /Mac/i.test(navigator.platform)
const keyLabels: Record<string, string> = { mod: isMac ? '⌘' : 'Ctrl', shift: 'Shift', alt: isMac ? 'Option' : 'Alt', space: 'Space' }
const shortcutLabel = computed(() => props.modelValue
  ? props.modelValue.split('+').map(key => keyLabels[key] ?? key.toUpperCase()).join(' + ')
  : '')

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
    <AppTextInput :model-value="shortcutLabel" readonly :disabled="disabled" :aria-label="t('voiceShortcut')"
      :placeholder="t('voiceShortcutDisabled')" v-tooltip="t('voiceShortcutHint')" @keydown="capture" />
    <button type="button" class="voice-shortcut-reset" :disabled="disabled" @click="emit('update:modelValue', 'mod+shift+d')">{{ t('voiceShortcutReset') }}</button>
  </div>
</template>

<style scoped>
.voice-shortcut { display: grid; grid-template-columns: minmax(100px, 150px) auto; gap: 6px; align-items: center; }
.voice-shortcut :deep(.app-input) { min-width: 0; padding: 4px 8px; border-radius: 7px; font-size: 12px; }
.voice-shortcut-reset { padding: 4px 8px; border: 1px solid var(--border-default); border-radius: 7px; color: var(--text-primary); font-size: 12px; }
.voice-shortcut-reset:hover:not(:disabled) { background: var(--bg-hover); }
.voice-shortcut button:disabled, .voice-shortcut input:disabled { opacity: .45; }
</style>
