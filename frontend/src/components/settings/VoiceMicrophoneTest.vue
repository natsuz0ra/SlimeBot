<script setup lang="ts">
import { onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useToast } from '@/composables/useToast'
import { openVoiceMicrophone } from '@/utils/voiceInput'

const props = defineProps<{ deviceId: string; disabled?: boolean }>()
const { t } = useI18n()
const toast = useToast()
const recording = ref(false)
const requesting = ref(false)
const elapsed = ref(0)
const audioUrl = ref('')
let stream: MediaStream | undefined
let recorder: MediaRecorder | undefined
let timer: number | undefined
let startedAt = 0
let generation = 0

function clearTimer() {
  window.clearInterval(timer)
  timer = undefined
}

function release() {
  clearTimer()
  if (recorder?.state === 'recording') recorder.stop()
  recorder = undefined
  stream?.getTracks().forEach(track => track.stop())
  stream = undefined
  recording.value = false
}

function replaceUrl(value: string) {
  if (audioUrl.value) URL.revokeObjectURL(audioUrl.value)
  audioUrl.value = value
}

async function start() {
  if (recording.value || requesting.value || props.disabled) return
  if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
    toast.error(t('voiceRecordingUnsupported'))
    return
  }
  const current = ++generation
  release()
  replaceUrl('')
  elapsed.value = 0
  requesting.value = true
  let openingMicrophone = true
  try {
    const acquired = await openVoiceMicrophone(navigator.mediaDevices, [props.deviceId], () => current === generation)
    if (!acquired) return
    if (current !== generation) {
      acquired.getTracks().forEach(track => track.stop())
      return
    }
    stream = acquired
    openingMicrophone = false
    const chunks: Blob[] = []
    const capture = new MediaRecorder(acquired)
    recorder = capture
    capture.ondataavailable = event => { if (event.data.size) chunks.push(event.data) }
    capture.onstop = () => {
      if (current === generation && chunks.length) replaceUrl(URL.createObjectURL(new Blob(chunks, { type: capture.mimeType || chunks[0]?.type })))
    }
    capture.onerror = () => {
      if (current !== generation) return
      generation++
      release()
      toast.error(t('voiceRecordingFailed'))
    }
    capture.start(250)
    recording.value = true
    startedAt = performance.now()
    timer = window.setInterval(() => {
      elapsed.value = Math.min(10, Math.floor((performance.now() - startedAt) / 1000))
      if (elapsed.value >= 10) stop()
    }, 200)
    for (const track of acquired.getAudioTracks()) {
      track.addEventListener('ended', () => {
        if (current !== generation) return
        stop()
        toast.error(t('voiceMicrophoneDisconnected'))
      }, { once: true })
    }
  } catch (error) {
    if (current !== generation) return
    release()
    const name = error instanceof Error ? error.name : ''
    const key = !openingMicrophone ? 'voiceRecordingFailed'
      : name === 'NotAllowedError' || name === 'SecurityError' ? 'voicePermissionDenied'
        : name === 'NotFoundError' || name === 'OverconstrainedError' ? 'voiceMicrophoneMissing' : 'voiceRecordingFailed'
    toast.error(t(key))
  } finally {
    requesting.value = false
  }
}

function stop() {
  if (!recording.value) return
  clearTimer()
  recording.value = false
  if (recorder?.state === 'recording') recorder.stop()
  stream?.getTracks().forEach(track => track.stop())
  stream = undefined
}

function toggle() {
  if (recording.value) stop()
  else void start()
}

onUnmounted(() => {
  generation++
  release()
  replaceUrl('')
})
</script>

<template>
  <div class="microphone-test">
    <div class="flex flex-wrap items-center gap-2">
      <button type="button" class="voice-button" :disabled="disabled || requesting" :aria-busy="requesting" @click="toggle">
        <span class="control-label">{{ t(recording ? 'voiceMicrophoneTestStop' : 'voiceMicrophoneTestStart') }}</span>
      </button>
      <span v-if="recording" class="settings-item-sub" role="status">{{ t('voiceMicrophoneTestRecording', { seconds: elapsed }) }}</span>
    </div>
    <audio v-if="audioUrl" class="microphone-playback" :src="audioUrl" controls preload="metadata" :aria-label="t('voiceMicrophonePlayback')" />
  </div>
</template>

<style scoped>
.microphone-test { display: grid; gap: 10px; margin-top: 10px; }
.voice-button { display: inline-flex; align-items: center; justify-content: center; min-height: 32px; border: 1px solid var(--border-default); border-radius: 8px; padding: 0 12px; font-size: 13px; line-height: 1.25; color: var(--text-primary); transition: background-color 150ms ease, opacity 150ms ease; }
.voice-button:hover:not(:disabled) { background: var(--bg-hover); }
.voice-button:disabled { opacity: .45; }
.microphone-playback { width: 100%; height: 40px; }
</style>
