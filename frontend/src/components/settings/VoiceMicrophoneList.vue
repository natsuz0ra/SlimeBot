<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowDown, ArrowUp, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { maxVoiceMicrophones } from '@/utils/voiceInput'

const props = defineProps<{
  modelValue: string[]
  devices: MediaDeviceInfo[]
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [value: string[]] }>()
const { t } = useI18n()
const dragging = ref('')
const reachedLimit = ref(false)

const entries = computed(() => {
  const connected = new Map(props.devices.map(device => [device.deviceId, device]))
  const priority = [...new Set(props.modelValue)].filter(id => id)
  const ids = [...priority, ...props.devices.map(device => device.deviceId).filter(id => !priority.includes(id))]
  return ids.map((id, index) => ({
    id,
    connected: connected.has(id),
    prioritized: priority.includes(id),
    label: connected.get(id)?.label || (connected.has(id)
      ? t('voiceMicrophoneNumber', { index: index + 1 })
      : t('voiceMicrophoneSaved')),
  }))
})

function reorder(source: string, target: string) {
  if (props.disabled || !source || source === target) return
  const ids = entries.value.map(entry => entry.id)
  const from = ids.indexOf(source)
  const to = ids.indexOf(target)
  if (from < 0 || to < 0) return
  ids.splice(from, 1)
  ids.splice(to, 0, source)
  reachedLimit.value = ids.length > maxVoiceMicrophones
  emit('update:modelValue', ids.slice(0, maxVoiceMicrophones))
}

function move(id: string, offset: number) {
  const index = entries.value.findIndex(entry => entry.id === id)
  const target = entries.value[index + offset]
  if (target) reorder(id, target.id)
}

function forget(id: string) {
  reachedLimit.value = false
  emit('update:modelValue', props.modelValue.filter(value => value !== id))
}
</script>

<template>
  <div class="microphone-priority">
    <p class="settings-item-sub mb-1">{{ t('voiceMicrophonePriorityHint') }}</p>
    <p v-if="reachedLimit" class="microphone-limit settings-item-sub" role="status">
      {{ t('voiceMicrophoneCountLimit', { max: maxVoiceMicrophones }) }}
    </p>
    <p v-if="!entries.length" class="settings-item-sub">{{ t('voiceMicrophoneMissing') }}</p>
    <ul v-else :aria-label="t('voiceMicrophonePriority')">
      <li v-for="(entry, index) in entries" :key="entry.id" :class="{ dragging: dragging === entry.id, disconnected: !entry.connected }"
        :draggable="!disabled" @dragstart="dragging = entry.id" @dragend="dragging = ''"
        @dragover.prevent @drop.prevent="reorder(dragging, entry.id); dragging = ''">
        <span class="microphone-name" v-tooltip.truncate="entry.label">{{ entry.label }}</span>
        <span class="settings-item-sub">{{ t(entry.connected ? 'voiceMicrophoneConnected' : 'voiceMicrophoneDisconnectedState') }}</span>
        <button type="button" class="microphone-action" :disabled="disabled || index === 0"
          :aria-label="t('voiceMicrophoneMoveUp', { name: entry.label })" @click="move(entry.id, -1)"><ArrowUp :size="14" /></button>
        <button type="button" class="microphone-action" :disabled="disabled || index === entries.length - 1"
          :aria-label="t('voiceMicrophoneMoveDown', { name: entry.label })" @click="move(entry.id, 1)"><ArrowDown :size="14" /></button>
        <button v-if="entry.prioritized" type="button" class="microphone-action" :disabled="disabled"
          :aria-label="t('voiceMicrophoneForget', { name: entry.label })" @click="forget(entry.id)"><X :size="14" /></button>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.microphone-limit { color: var(--color-danger); }
.microphone-priority { margin-block: 8px; }
ul { border: 1px solid var(--card-border); border-radius: 10px; overflow: hidden; background: var(--glass-card); }
li { display: flex; align-items: center; gap: 8px; min-height: 46px; padding: 7px 10px; font-size: 13px; line-height: 20px; transition: background-color 150ms ease, opacity 150ms ease; }
li:hover { background: var(--bg-hover); }
li + li { border-top: 1px solid var(--border-subtle); }
li.dragging { opacity: .45; }
li.disconnected .microphone-name { color: var(--text-secondary); }
.microphone-name { flex: 1; min-width: 80px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.microphone-action { display: inline-flex; align-items: center; justify-content: center; width: 30px; height: 30px; border-radius: 7px; color: var(--text-secondary); transition: background-color 150ms ease, color 150ms ease, opacity 150ms ease; }
.microphone-action:hover:not(:disabled) { background: var(--bg-hover); color: var(--text-primary); }
.microphone-action:disabled { opacity: .3; }
</style>
