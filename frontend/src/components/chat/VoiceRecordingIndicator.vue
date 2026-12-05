<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { LoaderCircle, Mic } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
const state = ref<'idle' | 'recording' | 'transcribing'>('idle')
let unsubscribe: (() => void) | undefined

onMounted(() => {
  unsubscribe = window.slimebotDesktop?.speech?.onState(next => { state.value = next })
})
onUnmounted(() => { unsubscribe?.() })
</script>

<template>
  <div v-if="state !== 'idle'" class="voice-global-indicator" role="status" aria-live="polite">
    <LoaderCircle v-if="state === 'transcribing'" :size="14" class="animate-spin" aria-hidden="true" />
    <span v-else class="voice-global-dot"><Mic :size="13" aria-hidden="true" /></span>
    <span>{{ t(state === 'recording' ? 'voiceGlobalRecording' : 'voiceGlobalTranscribing') }}</span>
  </div>
</template>

<style scoped>
.voice-global-indicator { position: fixed; z-index: 1000; top: 12px; left: 50%; transform: translateX(-50%); display: flex; align-items: center; gap: 7px; padding: 6px 11px; border: 1px solid var(--border-default); border-radius: 999px; background: var(--bg-elevated); color: var(--text-primary); box-shadow: 0 4px 18px rgb(0 0 0 / 18%); font-size: 12px; pointer-events: none; }
.voice-global-dot { display: flex; color: var(--sb-danger, #ef4444); animation: voice-global-pulse 1.5s ease-in-out infinite; }
@keyframes voice-global-pulse { 50% { opacity: .45; } }
@media (prefers-reduced-motion: reduce) { .voice-global-dot { animation: none; } }
</style>
