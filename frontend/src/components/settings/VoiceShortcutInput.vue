<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import { splitVoiceShortcut, voiceShortcutFromEvent } from '@/utils/voiceInput'

const props = defineProps<{ modelValue: string; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useI18n()
const isMac = /Mac/i.test(navigator.platform)
const keyLabels: Record<string, string> = { mod: isMac ? '⌘' : 'Ctrl', shift: 'Shift', alt: isMac ? 'Option' : 'Alt', space: 'Space', plus: '+' }
const shortcutLabel = computed(() => props.modelValue
  ? splitVoiceShortcut(props.modelValue).map(key => keyLabels[key] ?? key.toUpperCase()).join(' + ')
  : '')

function capture(event: KeyboardEvent) {
  const hasChordModifier = event.ctrlKey || event.metaKey || event.altKey
  if (props.disabled || event.isComposing || event.key === 'Tab' || (event.key === 'Escape' && !hasChordModifier)) return
  event.preventDefault()
  event.stopPropagation()
  if ((event.key === 'Backspace' || event.key === 'Delete') && !hasChordModifier && !event.shiftKey) {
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
.voice-shortcut { display: grid; grid-template-columns: minmax(120px, 180px) auto; gap: 8px; align-items: center; }
.voice-shortcut :deep(.app-input) { min-width: 0; padding: 6px 10px; border-radius: 8px; font-size: 13px; }
.voice-shortcut-reset { min-height: 32px; padding: 0 12px; border: 1px solid var(--border-default); border-radius: 8px; color: var(--text-primary); font-size: 13px; transition: background-color 150ms ease, opacity 150ms ease; }
.voice-shortcut-reset:hover:not(:disabled) { background: var(--bg-hover); }
.voice-shortcut button:disabled, .voice-shortcut input:disabled { opacity: .45; }
</style>
