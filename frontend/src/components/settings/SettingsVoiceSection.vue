<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, proxyRefs, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Mic } from 'lucide-vue-next'
import AppSelect from '@/components/ui/AppSelect.vue'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import VoiceLocalModels from '@/components/settings/VoiceLocalModels.vue'
import VoiceMicrophoneList from '@/components/settings/VoiceMicrophoneList.vue'
import VoiceMicrophoneTest from '@/components/settings/VoiceMicrophoneTest.vue'
import VoiceShortcutInput from '@/components/settings/VoiceShortcutInput.vue'
import { llmAPI } from '@/api/llm'
import { voiceAPI, voiceOptions, voiceSettingsChanged, type UpdateVoiceSettingsPayload, type VoiceOptions, type VoiceStatus } from '@/api/voice'
import { useVoiceInput } from '@/composables/chat/useVoiceInput'
import { useToast } from '@/composables/useToast'
import type { SpeechLocalModel } from '@/types/desktopSpeech'
import type { LLMConfig } from '@/types/settings'

const { t, locale } = useI18n()
const props = defineProps<{ workingDirectory?: string }>()
const toast = useToast()
const speech = window.slimebotDesktop?.speech
const start = ref<HTMLElement>()
const focusVoiceSettings = 'slimebot:focus-voice-settings'
const voice = ref<VoiceStatus>()
const draft = reactive({ model: '', language: 'auto' })
const options = ref<VoiceOptions>(voiceOptions())
const words = ref('')
const projectWords = ref('')
const saving = ref(false)
const failed = ref(false)
const localCatalog = ref<SpeechLocalModel[]>([])
const model = computed(() => localCatalog.value.find(entry => entry.id === draft.model))
const microphones = ref<MediaDeviceInfo[]>([])
const microphoneError = ref(false)
const accelerators = ref<{ id: string; name: string }[]>([])
const cleanupModels = ref<LLMConfig[]>([])
const cleanupModelsError = ref(false)
const nativeDiagnostics = ref('')
const diagnosticsLoaded = ref(false)
const testResult = ref('')
let voiceGeneration = 0
const test = proxyRefs(useVoiceInput(() => 'voice-settings-test', text => { testResult.value = text }, undefined, { postProcess: false, project: () => props.workingDirectory ?? '' }))

const ready = computed(() => Boolean(voice.value?.enabled && speech && localCatalog.value.some(entry =>
  entry.id === voice.value?.effectiveModel && entry.state === 'installed')))
const statusMessage = computed(() => {
  if (!voice.value) return ''
  if (!voice.value.enabled) return t('voiceDisabled')
  if (!speech) return t('voiceLocalDesktopOnly')
  if (!voice.value.effectiveModel) return t('voiceNotConfigured')
  return ready.value ? t('voiceReadyModel', { model: voice.value.effectiveModel }) : t('voiceNativeModelMissing')
})
const languages = computed(() => {
  const names = new Intl.DisplayNames([locale.value], { type: 'language' })
  const common = ['zh', 'en', 'ja', 'ko', 'es', 'fr', 'de', 'pt', 'it', 'ru', 'ar', 'hi', 'vi', 'tr', 'uk', 'id', 'nl', 'pl']
  const tags = model.value?.languages?.length ? model.value.languages : common
  const valid = [...new Set([...tags, draft.language])].filter(tag => tag !== 'auto')
  return [
    { value: 'auto', label: t('voiceLanguageAuto') },
    ...valid.map(value => ({ value, label: /^[a-z]{2,3}$/i.test(value) ? names.of(value) ?? value : value })),
  ]
})
const selectedMicrophone = computed(() => options.value.microphonePriority[0] ?? '')
const languageHint = computed(() => {
  const selected = model.value
  if (!selected) return ''
  const base = draft.language.split('-')[0]!
  const supported = selected.languages.some(language => language.split('-')[0] === base)
  if (draft.language !== 'auto' && !supported) return t('voiceLanguageUnsupported')
  if (draft.language === 'auto' && !selected.supportsLanguageDetection) {
    const first = selected.languages[0]
    const label = languages.value.find(language => language.value === first)?.label ?? first
    return t('voiceLanguageAutoSingle', { language: label })
  }
  return ''
})
const gestureOptions = computed(() => [
  { value: 'both', label: t('voiceGestureBoth') }, { value: 'toggle', label: t('voiceGestureToggle') }, { value: 'hold', label: t('voiceGestureHold') },
])
const acceleratorOptions = computed(() => [
  { value: 'auto', label: t('voiceProviderAuto') }, { value: 'cpu', label: 'CPU' },
  ...accelerators.value.map(device => ({ value: 'gpu:' + device.id, label: device.name })),
  ...(options.value.acceleration.startsWith('gpu:') && !accelerators.value.some(device => 'gpu:' + device.id === options.value.acceleration)
    ? [{ value: options.value.acceleration, label: t('voiceGPUUnavailable') }] : []),
])
const idleOptions = computed(() => [
  { value: 'immediately', label: t('voiceUnloadImmediately') },
  ...[2, 5, 10, 15].map(min => ({ value: min + 'min', label: t('voiceUnloadMinutes', { min }) })),
  { value: '1h', label: t('voiceUnloadHour') }, { value: 'never', label: t('voiceUnloadNever') },
])
const cleanupOptions = computed(() => [
  { value: '', label: t('voiceCleanupDefaultModel') },
  ...cleanupModels.value.map(model => ({ value: model.id, label: model.name || model.model })),
  ...(options.value.cleanupModel && !cleanupModels.value.some(model => model.id === options.value.cleanupModel)
    ? [{ value: options.value.cleanupModel, label: options.value.cleanupModel }] : []),
])

function parseWords(value: string): VoiceOptions['vocabulary'] {
  return value.split(/\r?\n/).flatMap(line => {
    const [term, aliasText] = line.split('=>', 2).map(part => part.trim())
    const aliases = aliasText ? [...new Set(aliasText.split('|').map(part => part.trim()).filter(Boolean))].slice(0, 8) : []
    return term ? [{ term, ...(aliases.length ? { aliases } : {}) }] : []
  })
}

function normalizeWords(vocabulary: VoiceOptions['vocabulary']): VoiceOptions['vocabulary'] {
  return vocabulary.map(word => {
    const aliases = [...new Set([...(word.aliases ?? []), ...(word.alias ? [word.alias] : [])])]
    return { term: word.term, ...(aliases.length ? { aliases } : {}) }
  })
}

const changes = computed<UpdateVoiceSettingsPayload>(() => {
  const status = voice.value
  if (!status) return {}
  const payload: UpdateVoiceSettingsPayload = {}
  if (draft.model.trim() !== status.model) payload.model = draft.model.trim()
  if (draft.language !== status.language) payload.language = draft.language
  const config = {
    ...options.value,
    microphoneId: options.value.microphonePriority[0] ?? '',
    vocabulary: parseWords(words.value),
  }
  const current = voiceOptions(status.options)
  const baseline = {
    ...current,
    microphoneId: current.microphonePriority[0] ?? '',
    vocabulary: normalizeWords(current.vocabulary),
  }
  if (JSON.stringify(config) !== JSON.stringify(baseline)) payload.options = config
  if (props.workingDirectory?.trim()) {
    const vocabulary = parseWords(projectWords.value)
    if (JSON.stringify(vocabulary) !== JSON.stringify(normalizeWords(status.projectVocabulary ?? []))) payload.projectVocabulary = vocabulary
  }
  return payload
})
const dirty = computed(() => Boolean(Object.keys(changes.value).length))

function formatWords(vocabulary: VoiceOptions['vocabulary']) {
  return normalizeWords(vocabulary).map(word => {
    const aliases = word.aliases ?? []
    return word.term + (aliases.length ? ' => ' + aliases.join(' | ') : '')
  }).join('\n')
}

function sync(status: VoiceStatus) {
  draft.model = status.model
  draft.language = status.language
  options.value = voiceOptions(status.options)
  words.value = formatWords(options.value.vocabulary)
  projectWords.value = formatWords(status.projectVocabulary ?? [])
}

async function loadVoice() {
  const generation = ++voiceGeneration
  const project = props.workingDirectory ?? ''
  failed.value = false
  try {
    const status = await voiceAPI.status(undefined, project)
    if (generation !== voiceGeneration || project !== (props.workingDirectory ?? '')) return
    voice.value = status
    sync(status)
    if (speech) void speech.configure({ idle: status.options.idle })
  } catch {
    if (generation === voiceGeneration && project === (props.workingDirectory ?? '')) failed.value = true
  }
}

async function save(payload: UpdateVoiceSettingsPayload, syncDraft = false) {
  if (saving.value) return
  const generation = ++voiceGeneration
  const project = props.workingDirectory ?? ''
  saving.value = true
  test.cancel()
  testResult.value = ''
  let saved: VoiceStatus | undefined
  try {
    const status = await voiceAPI.updateSettings({ ...payload, project })
    if (generation !== voiceGeneration || project !== (props.workingDirectory ?? '')) return
    voice.value = status
    saved = status
    if (syncDraft) sync(status)
    window.dispatchEvent(new Event(voiceSettingsChanged))
  } catch {
    if (generation === voiceGeneration && project === (props.workingDirectory ?? '')) toast.error(t('voiceSettingsSaveFailed'))
    return
  } finally { saving.value = false }
  if (speech && saved && generation === voiceGeneration) {
    try {
      const result = await speech.configure({ idle: saved.options.idle })
      if (result.error) throw new Error(result.error)
    } catch { toast.error(t('voiceNativeOperationFailed')) }
  }
}

async function refreshMicrophones(requestLabels = false) {
  microphoneError.value = false
  try {
    if (requestLabels) {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      stream.getTracks().forEach(track => track.stop())
    }
    microphones.value = (await navigator.mediaDevices.enumerateDevices()).filter(device => device.kind === 'audioinput' && device.deviceId)
  } catch { microphoneError.value = true }
}

async function loadAccelerators() {
  try {
    const result = await speech?.devices()
    if (result && 'devices' in result) accelerators.value = result.devices
  } catch { accelerators.value = [] }
}

async function loadCleanupModels(event: Event) {
  if (!(event.target as HTMLDetailsElement).open) return
  cleanupModelsError.value = false
  try { cleanupModels.value = await llmAPI.list() }
  catch { cleanupModelsError.value = true }
}

async function loadDiagnostics() {
  try {
    const result = await speech?.diagnostics()
    nativeDiagnostics.value = result && 'diagnostics' in result ? result.diagnostics : ''
  } catch { nativeDiagnostics.value = '' }
  diagnosticsLoaded.value = true
}

function focusSettings() {
  if (sessionStorage.getItem(focusVoiceSettings) !== '1') return
  sessionStorage.removeItem(focusVoiceSettings)
  void nextTick(() => start.value?.focus())
}

watch(dirty, value => { if (value) test.cancel() })
watch(() => props.workingDirectory, () => {
  voice.value = undefined
  test.cancel()
  testResult.value = ''
  void loadVoice()
})
watch(() => draft.model, (value, previous) => {
  if (!voice.value || value === previous || value === voice.value.model) return
  const payload: UpdateVoiceSettingsPayload = { model: value }
  const selected = localCatalog.value.find(entry => entry.id === value)
  const base = draft.language.split('-')[0]
  if (selected && draft.language !== 'auto' && !selected.languages.some(language => language.split('-')[0] === base)) {
    draft.language = 'auto'
    payload.language = 'auto'
  }
  void save(payload)
})
onMounted(() => {
  void loadVoice()
  void loadAccelerators()
  if (navigator.mediaDevices) void refreshMicrophones()
  navigator.mediaDevices?.addEventListener('devicechange', onDeviceChanged)
  window.addEventListener(focusVoiceSettings, focusSettings)
  focusSettings()
})
function onDeviceChanged() { void refreshMicrophones() }
onUnmounted(() => {
  navigator.mediaDevices?.removeEventListener('devicechange', onDeviceChanged)
  window.removeEventListener(focusVoiceSettings, focusSettings)
})
</script>

<template>
  <section ref="start" tabindex="-1" class="settings-card px-4 py-4 rounded-xl" aria-labelledby="settings-voice-title">
    <div class="flex items-start justify-between gap-3">
      <div class="flex items-start gap-3 min-w-0">
        <span class="settings-icon-tile size-[34px]"><Mic :size="18" :stroke-width="1.75" aria-hidden="true" /></span>
        <div>
          <h3 id="settings-voice-title" class="settings-field-label">{{ t('voiceSetting') }}</h3>
          <p class="settings-item-sub">{{ t('voiceSettingsHint') }}</p>
        </div>
      </div>
      <ToggleSwitch v-if="voice" :model-value="voice.enabled" :aria-label="t('voiceEnable')" role="switch"
        :aria-checked="voice.enabled" :disabled="saving" @update:model-value="save({ enabled: $event })" />
    </div>
    <form v-if="voice" class="mt-3" @submit.prevent="save(changes, true)">
      <div class="voice-settings-group">
        <h4>{{ t('voiceSectionTranscription') }}</h4>
        <p v-if="!dirty" class="settings-item-sub" role="status">{{ statusMessage }}</p>
        <div class="voice-setting-row mt-2">
          <label id="voice-language">{{ t('voiceLanguage') }}</label>
          <AppSelect v-model="draft.language" :options="languages" :disabled="saving" aria-labelledby="voice-language" />
        </div>
        <p v-if="languageHint" class="settings-item-sub mt-1" role="status">{{ languageHint }}</p>
      </div>

      <div class="voice-settings-group">
        <h4>{{ t('voiceLocalModels') }}</h4>
        <VoiceLocalModels v-model="draft.model" :language="draft.language" :disabled="saving" @catalog="localCatalog = $event" />
        <div v-if="model?.supportsTranslation" class="voice-setting-row mt-2">
          <span>{{ t('voiceTranslateEnglish') }}</span>
          <ToggleSwitch v-model="options.translate" :aria-label="t('voiceTranslateEnglish')" />
        </div>
      </div>

      <details class="voice-settings-group" open>
        <summary>{{ t('voiceSectionInput') }}</summary>
        <h4>{{ t('voiceMicrophonePriority') }}</h4>
        <VoiceMicrophoneList v-model="options.microphonePriority" :devices="microphones" :disabled="saving" />
        <div class="flex flex-wrap items-center gap-2 mb-2">
          <button type="button" class="voice-button" :disabled="saving" @click="refreshMicrophones(true)">{{ t('voiceRefreshMicrophones') }}</button>
          <span v-if="microphoneError" class="settings-item-sub" role="status">{{ t('voiceMicrophoneListFailed') }}</span>
        </div>
        <h4 class="mt-2">{{ t('voiceMicrophoneTest') }}</h4>
        <p class="settings-item-sub">{{ t('voiceMicrophoneTestHint') }}</p>
        <VoiceMicrophoneTest :device-id="selectedMicrophone" :disabled="saving" />
        <div class="voice-setting-row">
          <label id="voice-gesture">{{ t('voiceGesture') }}</label>
          <AppSelect v-model="options.gesture" :options="gestureOptions" aria-labelledby="voice-gesture" />
        </div>
        <div class="voice-setting-row">
          <span>{{ t('voiceShortcut') }}</span>
          <VoiceShortcutInput v-model="options.shortcut" :disabled="saving" />
        </div>
      </details>

      <details class="voice-settings-group">
        <summary>{{ t('voiceSectionDictionary') }}</summary>
        <label for="voice-word-list" class="settings-dialog-label block mb-1">{{ t('voiceSharedDictionary') }}</label>
        <textarea id="voice-word-list" v-model="words" maxlength="16000" rows="3" :placeholder="t('voiceDictionaryHint')" />
        <template v-if="workingDirectory?.trim()">
          <label for="voice-project-word-list" class="settings-dialog-label block mt-2 mb-1">{{ t('voiceProjectDictionary') }}</label>
          <p class="settings-item-sub mb-1">{{ t('voiceProjectDictionaryHint', { project: workingDirectory }) }}</p>
          <textarea id="voice-project-word-list" v-model="projectWords" maxlength="16000" rows="3" :placeholder="t('voiceDictionaryHint')" />
        </template>
        <label for="voice-recognition-prompt" class="settings-dialog-label block mt-2 mb-1">{{ t('voiceRecognitionPrompt') }}</label>
        <textarea id="voice-recognition-prompt" v-model="options.prompt" maxlength="2000" rows="2" />
        <div class="voice-setting-row mt-1">
          <span>{{ t('voiceRemoveFillers') }}</span>
          <ToggleSwitch v-model="options.removeFillers" :aria-label="t('voiceRemoveFillers')" />
        </div>
      </details>

      <details class="voice-settings-group" @toggle="loadCleanupModels">
        <summary>{{ t('voiceSectionCleanup') }}</summary>
        <div class="voice-setting-row">
          <span>{{ t('voiceCleanupEnable') }}</span>
          <ToggleSwitch v-model="options.cleanupEnabled" :aria-label="t('voiceCleanupEnable')" />
        </div>
        <p class="settings-item-sub">{{ t('voiceCleanupHint') }}</p>
        <template v-if="options.cleanupEnabled">
          <div class="voice-setting-row mt-2">
            <label id="voice-cleanup-model">{{ t('voiceCleanupModel') }}</label>
            <AppSelect v-model="options.cleanupModel" :options="cleanupOptions" aria-labelledby="voice-cleanup-model" />
          </div>
          <p v-if="cleanupModelsError" role="status" class="settings-item-sub">{{ t('voiceModelCatalogFailed') }}</p>
          <label for="voice-cleanup-instructions" class="settings-dialog-label block mt-2 mb-1">{{ t('voiceCleanupInstructions') }}</label>
          <textarea id="voice-cleanup-instructions" v-model="options.cleanupInstructions" maxlength="2000" rows="2" :placeholder="t('voiceCleanupDefaultPrompt')" />
          <label for="voice-correction-cue" class="settings-dialog-label block mt-2 mb-1">{{ t('voiceCorrectionCue') }}</label>
          <AppTextInput id="voice-correction-cue" v-model="options.correctionCue" maxlength="128" />
        </template>
      </details>

      <details class="voice-settings-group" open>
        <summary>{{ t('voiceSectionAdvanced') }}</summary>
        <div class="voice-setting-row">
          <span>{{ t('voiceFilterSilence') }}</span>
          <ToggleSwitch v-model="options.filterSilence" :aria-label="t('voiceFilterSilence')" />
        </div>
        <div class="voice-setting-row">
          <span>{{ t('voiceStreamPreview') }}</span>
          <ToggleSwitch v-model="options.preview" :aria-label="t('voiceStreamPreview')" />
        </div>
        <div class="voice-setting-row">
          <label id="voice-accelerator">{{ t('voiceAcceleration') }}</label>
          <AppSelect v-model="options.acceleration" :options="acceleratorOptions" aria-labelledby="voice-accelerator" />
        </div>
        <div class="voice-setting-row">
          <label id="voice-idle">{{ t('voiceUnload') }}</label>
          <AppSelect v-model="options.idle" :options="idleOptions" aria-labelledby="voice-idle" />
        </div>
        <div v-if="speech" class="mt-1">
          <button type="button" class="voice-button" @click="loadDiagnostics">{{ t('voiceDiagnostics') }}</button>
          <pre v-if="diagnosticsLoaded" class="voice-diagnostics mt-1" role="status">{{ nativeDiagnostics || t('voiceDiagnosticsEmpty') }}</pre>
        </div>
      </details>

      <div class="voice-settings-group">
        <h4>{{ t('voiceTest') }}</h4>
        <div class="flex flex-wrap items-center gap-2">
          <button type="button" class="voice-button" :disabled="dirty || saving || !ready || test.state === 'transcribing'"
            @click="testResult = ''; test.toggle()">{{ t(test.state === 'recording' ? 'voiceFinishRecording' : 'voiceStartRecording') }}</button>
          <button v-if="test.state !== 'idle'" type="button" class="voice-button" @click="test.cancel">{{ t('cancel') }}</button>
          <span v-if="test.state !== 'idle'" role="status" class="settings-item-sub">
            {{ test.state === 'recording' ? test.interimTranscript || t('voiceTestRecording', { seconds: test.elapsedSeconds }) : t('voiceTranscribing') }}
          </span>
        </div>
        <p v-if="dirty" class="settings-item-sub mt-1">{{ t('voiceTestSave') }}</p>
        <p v-if="testResult" class="voice-test-result mt-2" role="status">{{ t('voiceRawTestResult') }}: {{ testResult }}</p>
      </div>
      <div class="mt-3 flex justify-end">
        <button type="submit" class="voice-save rounded-xl px-4" :disabled="saving || !dirty">{{ t(saving ? 'saving' : 'save') }}</button>
      </div>
    </form>
    <div v-else-if="failed" class="mt-2 flex items-center gap-2">
      <p class="settings-item-sub" role="status">{{ t('voiceStatusFailed') }}</p>
      <button type="button" class="voice-button" @click="loadVoice">{{ t('voiceRetry') }}</button>
    </div>
  </section>
</template>

<style scoped>
.voice-settings-group { border-top: 1px solid var(--border-subtle); padding: 8px 0 5px; }
.voice-settings-group h4, .voice-settings-group summary { font-size: 13px; font-weight: 600; color: var(--text-primary); margin-bottom: 7px; }
.voice-settings-group summary { cursor: pointer; }
.voice-setting-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 7px; padding-block: 4px; font-size: 12px; }
.voice-settings-group textarea { width: 100%; padding: 6px 9px; background: var(--input-bg); border: 1px solid var(--input-border); border-radius: 8px; font-size: 12px; resize: vertical; }
.voice-button { border: 1px solid var(--border-default); border-radius: 7px; padding: 3px 8px; font-size: 12px; color: var(--text-primary); }
.voice-button:hover:not(:disabled) { background: var(--bg-hover); }
.voice-button:disabled, .voice-save:disabled { opacity: .45; }
.voice-save { min-height: 38px; background: var(--sb-brand); color: white; font-size: 13px; font-weight: 600; }
.voice-test-result { padding: 8px 10px; border-radius: 8px; background: var(--bg-subtle); color: var(--text-primary); font-size: 12px; white-space: pre-wrap; overflow-wrap: anywhere; }
.voice-diagnostics { max-height: 130px; overflow: auto; padding: 8px; border-radius: 8px; background: var(--bg-subtle); color: var(--text-secondary); font-size: 11px; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
