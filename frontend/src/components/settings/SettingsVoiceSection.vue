<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, proxyRefs, reactive, ref, shallowRef, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AudioLines, ChevronDown, Cpu, Play } from 'lucide-vue-next'
import AppSelect from '@/components/ui/AppSelect.vue'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import VoiceLocalModels from '@/components/settings/VoiceLocalModels.vue'
import VoiceMicrophoneList from '@/components/settings/VoiceMicrophoneList.vue'
import VoiceMicrophoneTest from '@/components/settings/VoiceMicrophoneTest.vue'
import VoiceShortcutInput from '@/components/settings/VoiceShortcutInput.vue'
import { llmAPI } from '@/api/llm'
import { voiceAPI, voiceOptions, voiceSettingsChanged, type VoiceOptions, type VoiceStatus } from '@/api/voice'
import { useVoiceInput } from '@/composables/chat/useVoiceInput'
import { useToast } from '@/composables/useToast'
import { maxVoiceMicrophones, maxVoiceVocabulary, openVoiceMicrophone, validVoiceText } from '@/utils/voiceInput'
import type { SpeechLocalModel } from '@/types/desktopSpeech'
import type { LLMConfig } from '@/types/settings'
import { queueVoiceSettingsSave, voiceSettingsChanges, waitForVoiceSettingsSaves, type VoiceSettingsSnapshot } from '@/utils/voiceSettingsAutosave'

const { t, locale } = useI18n()
const props = defineProps<{ workingDirectory?: string }>()
const toast = useToast()
const speech = window.slimebotDesktop?.speech
const voice = ref<VoiceStatus>()
const draft = reactive({ enabled: true, model: '', language: 'auto' })
const options = ref<VoiceOptions>(voiceOptions())
const words = ref('')
const projectWords = ref('')
const saving = ref(0)
const saveFailed = ref(false)
const savedSnapshot = shallowRef<VoiceSettingsSnapshot>()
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
let saveTimer: ReturnType<typeof setTimeout> | undefined
let scope: { project: string; saved: VoiceSettingsSnapshot; lastQueued?: VoiceSettingsSnapshot } | undefined
const voiceTabs = [
  { id: 'input', label: 'voiceTabInput' },
  { id: 'models', label: 'voiceTabModels' },
  { id: 'dictionary', label: 'voiceTabDictionary' },
  { id: 'advanced', label: 'voiceTabAdvanced' },
] as const
type VoiceTab = typeof voiceTabs[number]['id']
const activeTab = ref<VoiceTab>('input')
const tabsId = useId()
const devicesOpen = ref(false)
const test = proxyRefs(useVoiceInput(() => 'voice-settings-test', text => { testResult.value = text }, undefined, { postProcess: false, project: () => props.workingDirectory ?? '' }))

const ready = computed(() => Boolean(draft.enabled && speech && localCatalog.value.some(entry =>
  entry.id === draft.model && entry.state === 'installed')))
const statusMessage = computed(() => {
  if (!voice.value) return ''
  if (!draft.enabled) return t('voiceDisabled')
  if (!speech) return t('voiceLocalDesktopOnly')
  if (!draft.model) return t('voiceNotConfigured')
  return ready.value ? t('voiceModelReady') : t('voiceNativeModelMissing')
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
const microphonePriority = computed(() => options.value.microphonePriority.length
  ? options.value.microphonePriority : [options.value.microphoneId])
const selectedMicrophone = computed(() => microphonePriority.value.find(id =>
  microphones.value.some(device => device.deviceId === id)) ?? '')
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
    const aliases = aliasText ? [...new Set(aliasText.split('|').map(part => part.trim()).filter(Boolean))] : []
    return term ? [{ term, ...(aliases.length ? { aliases } : {}) }] : []
  })
}

function normalizeWords(vocabulary: VoiceOptions['vocabulary']): VoiceOptions['vocabulary'] {
  return vocabulary.map(word => {
    const aliases = [...new Set([...(word.aliases ?? []), ...(word.alias ? [word.alias] : [])])]
    return { term: word.term, ...(aliases.length ? { aliases } : {}) }
  })
}

const sharedVocabulary = computed(() => parseWords(words.value))
const projectVocabulary = computed(() => parseWords(projectWords.value))
function vocabularyError(vocabulary: VoiceOptions['vocabulary']) {
  if (vocabulary.length > maxVoiceVocabulary) return t('voiceVocabularyCountLimit', { max: maxVoiceVocabulary })
  const invalid = vocabulary.some(word => !validVoiceText(word.term, 128) ||
    (word.aliases?.length ?? 0) > 8 || word.aliases?.some(alias => !validVoiceText(alias, 128)))
  return invalid ? t('voiceVocabularyEntryLimit') : ''
}

const sharedVocabularyError = computed(() => vocabularyError(sharedVocabulary.value))
const projectVocabularyError = computed(() => vocabularyError(projectVocabulary.value))
const promptInvalid = computed(() => !validVoiceText(options.value.prompt, 2000, true))
const cleanupInvalid = computed(() => !validVoiceText(options.value.cleanupInstructions, 2000, true))
const cueInvalid = computed(() => !validVoiceText(options.value.correctionCue, 128))

function snapshot(project: string, previous?: VoiceSettingsSnapshot): VoiceSettingsSnapshot {
  return {
    ...draft,
    model: draft.model.trim(),
    options: {
      ...options.value,
      microphoneId: options.value.microphonePriority[0] ?? '',
      microphonePriority: options.value.microphonePriority.slice(0, maxVoiceMicrophones),
      prompt: promptInvalid.value && previous ? previous.options.prompt : options.value.prompt,
      cleanupInstructions: cleanupInvalid.value && previous ? previous.options.cleanupInstructions : options.value.cleanupInstructions,
      correctionCue: cueInvalid.value && previous ? previous.options.correctionCue : options.value.correctionCue,
      vocabulary: sharedVocabularyError.value && previous ? previous.options.vocabulary : sharedVocabulary.value,
    },
    projectVocabulary: project.trim()
      ? projectVocabularyError.value && previous ? previous.projectVocabulary : projectVocabulary.value
      : undefined,
  }
}

const dirty = computed(() => Boolean(savedSnapshot.value &&
  Object.keys(voiceSettingsChanges(savedSnapshot.value, snapshot(props.workingDirectory ?? '', savedSnapshot.value))).length))

function formatWords(vocabulary: VoiceOptions['vocabulary']) {
  return normalizeWords(vocabulary).map(word => {
    const aliases = word.aliases ?? []
    return word.term + (aliases.length ? ' => ' + aliases.join(' | ') : '')
  }).join('\n')
}

function sync(status: VoiceStatus) {
  draft.enabled = status.enabled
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
    await waitForVoiceSettingsSaves()
    if (generation !== voiceGeneration || project !== (props.workingDirectory ?? '')) return
    const status = await voiceAPI.status(undefined, project)
    if (generation !== voiceGeneration || project !== (props.workingDirectory ?? '')) return
    sync(status)
    savedSnapshot.value = snapshot(project)
    scope = { project, saved: savedSnapshot.value }
    voice.value = status
    if (speech) void speech.configure({ idle: status.options.idle }).catch(() => {})
  } catch {
    if (generation === voiceGeneration) failed.value = true
  }
}

function flushSave() {
  clearTimeout(saveTimer)
  saveTimer = undefined
  const savingScope = scope
  if (!savingScope) return
  const next = snapshot(savingScope.project, savingScope.lastQueued ?? savingScope.saved)
  if (JSON.stringify(next) === JSON.stringify(savingScope.lastQueued ?? savingScope.saved)) return
  savingScope.lastQueued = next
  saving.value++
  saveFailed.value = false
  test.cancel()
  testResult.value = ''
  void queueVoiceSettingsSave(async () => {
    try {
      const payload = voiceSettingsChanges(savingScope.saved, next)
      if (!Object.keys(payload).length) {
        if (scope === savingScope) saveFailed.value = false
        return
      }
      const status = await voiceAPI.updateSettings({ ...payload, project: savingScope.project })
      savingScope.saved = next
      if (scope === savingScope) {
        savedSnapshot.value = next
        voice.value = status
        saveFailed.value = false
      }
      window.dispatchEvent(new Event(voiceSettingsChanged))
      if (speech && payload.options) {
        try {
          const result = await speech.configure({ idle: status.options.idle })
          if (result.error) throw new Error(result.error)
        } catch { toast.error(t('voiceNativeOperationFailed')) }
      }
    } catch {
      if (scope === savingScope) saveFailed.value = true
      toast.error(t('voiceSettingsSaveFailed'))
    } finally {
      if (savingScope.lastQueued === next) savingScope.lastQueued = undefined
      if (scope === savingScope) saving.value--
    }
  })
}

function scheduleTextSave() {
  clearTimeout(saveTimer)
  saveTimer = setTimeout(flushSave, 450)
}

function selectModel(value: string) {
  draft.model = value
  const selected = localCatalog.value.find(entry => entry.id === value)
  const base = draft.language.split('-')[0]
  if (selected && draft.language !== 'auto' && !selected.languages.some(language => language.split('-')[0] === base)) {
    draft.language = 'auto'
  }
}

function selectTab(tab: VoiceTab) {
  if (activeTab.value === 'input' && tab !== 'input') {
    devicesOpen.value = false
    test.cancel()
  }
  activeTab.value = tab
  if (tab === 'advanced' && !cleanupModels.value.length) void loadCleanupModels()
}

function onTabKeydown(event: KeyboardEvent) {
  const current = voiceTabs.findIndex(tab => tab.id === activeTab.value)
  let next: number
  switch (event.key) {
    case 'ArrowLeft': next = (current + voiceTabs.length - 1) % voiceTabs.length; break
    case 'ArrowRight': next = (current + 1) % voiceTabs.length; break
    case 'Home': next = 0; break
    case 'End': next = voiceTabs.length - 1; break
    default: return
  }
  event.preventDefault()
  const tab = voiceTabs[next]!
  selectTab(tab.id)
  void nextTick(() => document.getElementById(tabsId + '-tab-' + tab.id)?.focus())
}

async function refreshMicrophones(requestLabels = false) {
  microphoneError.value = false
  try {
    if (requestLabels) {
      const stream = await openVoiceMicrophone(navigator.mediaDevices, microphonePriority.value)
      stream?.getTracks().forEach(track => track.stop())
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

async function loadCleanupModels() {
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

watch(() => props.workingDirectory, () => {
  flushSave()
  scope = undefined
  voice.value = undefined
  savedSnapshot.value = undefined
  saving.value = 0
  saveFailed.value = false
  test.cancel()
  testResult.value = ''
  void loadVoice()
})
watch(() => [draft, options.value.microphonePriority, options.value.gesture, options.value.shortcut,
  options.value.translate, options.value.removeFillers, options.value.cleanupEnabled, options.value.cleanupModel,
  options.value.filterSilence, options.value.preview, options.value.acceleration, options.value.idle], flushSave, { deep: true })
watch([words, projectWords, () => options.value.prompt, () => options.value.cleanupInstructions,
  () => options.value.correctionCue], scheduleTextSave)
onMounted(() => {
  void loadVoice()
  void loadAccelerators()
  if (navigator.mediaDevices) void refreshMicrophones()
  navigator.mediaDevices?.addEventListener('devicechange', onDeviceChanged)
})
function onDeviceChanged() { void refreshMicrophones() }
onBeforeUnmount(() => {
  flushSave()
  scope = undefined
  voiceGeneration++
  navigator.mediaDevices?.removeEventListener('devicechange', onDeviceChanged)
})
</script>

<template>
  <section class="voice-settings" aria-labelledby="settings-voice-title">
    <header class="voice-settings-header">
      <div class="min-w-0 flex-1">
        <h2 id="settings-voice-title" class="settings-page-title voice-settings-title">{{ t('voiceSetting') }}</h2>
        <p class="settings-item-sub">{{ t('voiceSettingsHint') }}</p>
      </div>
      <div v-if="voice" class="voice-enable">
        <span>{{ t('voiceEnable') }}</span>
        <ToggleSwitch v-model="draft.enabled" :aria-label="t('voiceEnable')" />
      </div>
    </header>

    <template v-if="voice">
      <div role="tablist" :aria-label="t('voiceSetting')" class="voice-tabs" @keydown="onTabKeydown">
        <button v-for="item in voiceTabs" :id="tabsId + '-tab-' + item.id" :key="item.id" role="tab" type="button"
          :aria-selected="activeTab === item.id" :aria-controls="tabsId + '-panel-' + item.id"
          :tabindex="activeTab === item.id ? 0 : -1" @click="selectTab(item.id)">
          {{ t(item.label) }}
        </button>
      </div>
      <div v-if="saveFailed" class="voice-save-error" role="status">
        <span>{{ t('voiceSettingsSaveFailed') }}</span>
        <button type="button" class="voice-button" @click="flushSave"><span class="control-label">{{ t('voiceRetry') }}</span></button>
      </div>

      <div v-show="activeTab === 'input'" :id="tabsId + '-panel-input'" class="voice-panel" :class="{ 'voice-panel-active': activeTab === 'input' }" role="tabpanel" :aria-labelledby="tabsId + '-tab-input'">
        <h3>{{ t('voiceSectionTranscription') }}</h3>
        <div class="voice-card">
          <div class="voice-model-row">
            <span class="voice-model-icon"><Cpu :size="17" aria-hidden="true" /></span>
            <div class="min-w-0 flex-1">
              <p class="font-semibold break-words">{{ model?.name || draft.model || t('voiceModel') }}</p>
              <p class="settings-item-sub" :class="{ 'voice-model-ready': ready }">{{ statusMessage }}</p>
            </div>
            <button type="button" class="voice-button" @click="selectTab('models')"><span class="control-label">{{ t('voiceTabModels') }}</span></button>
          </div>
          <div class="voice-setting-row">
            <div>
              <p>{{ t('voiceLanguage') }}</p>
              <p v-if="languageHint" class="settings-item-sub">{{ languageHint }}</p>
            </div>
            <AppSelect v-model="draft.language" :options="languages" :aria-label="t('voiceLanguage')" />
          </div>
          <div v-if="model?.supportsTranslation" class="voice-setting-row">
            <span>{{ t('voiceTranslateEnglish') }}</span>
            <ToggleSwitch v-model="options.translate" :aria-label="t('voiceTranslateEnglish')" />
          </div>
        </div>

        <h3>{{ t('voiceSectionInput') }}</h3>
        <div class="voice-card">
          <div class="voice-setting-row">
            <div>
              <p>{{ t('voiceMicrophone') }}</p>
              <p class="settings-item-sub">{{ t('voiceMicrophoneOrderHint') }}</p>
            </div>
            <button type="button" class="voice-button" :aria-expanded="devicesOpen" :aria-controls="tabsId + '-devices'"
              @click="devicesOpen = !devicesOpen">
              <span class="control-label">{{ t('voiceMicrophonePriority') }}</span>
              <ChevronDown :size="14" class="voice-chevron" :class="{ 'voice-chevron-open': devicesOpen }" aria-hidden="true" />
            </button>
          </div>
          <div :id="tabsId + '-devices'" class="voice-device-collapse" :class="{ 'voice-device-collapse-open': devicesOpen }"
            :aria-hidden="!devicesOpen" :inert="!devicesOpen">
            <div class="voice-device-collapse-inner">
              <div class="voice-device-details">
                <VoiceMicrophoneList v-model="options.microphonePriority" :devices="microphones" />
                <div class="flex flex-wrap items-center gap-2 mb-4">
                  <button type="button" class="voice-button" @click="refreshMicrophones(true)"><span class="control-label">{{ t('voiceRefreshMicrophones') }}</span></button>
                  <span v-if="microphoneError" class="settings-item-sub" role="status">{{ t('voiceMicrophoneListFailed') }}</span>
                </div>
                <p class="font-medium">{{ t('voiceMicrophoneTest') }}</p>
                <p class="settings-item-sub">{{ t('voiceMicrophoneTestHint') }}</p>
                <VoiceMicrophoneTest v-if="devicesOpen" :device-id="selectedMicrophone" />
              </div>
            </div>
          </div>
          <div class="voice-setting-row">
            <span>{{ t('voiceGesture') }}</span>
            <AppSelect v-model="options.gesture" :options="gestureOptions" :aria-label="t('voiceGesture')" />
          </div>
          <div class="voice-setting-row">
            <span>{{ t('voiceShortcut') }}</span>
            <VoiceShortcutInput v-model="options.shortcut" />
          </div>
          <div class="voice-setting-row">
            <span>{{ t('voiceTest') }}</span>
            <div class="flex flex-wrap items-center gap-2">
              <button type="button" class="voice-button" :disabled="dirty || saving > 0 || !ready || test.state === 'transcribing'"
                @click="testResult = ''; test.toggle()">
                <Play v-if="test.state === 'idle'" :size="13" aria-hidden="true" />
                <span class="control-label">{{ t(test.state === 'recording' ? 'voiceFinishRecording' : 'voiceTestStart') }}</span>
              </button>
              <button v-if="test.state !== 'idle'" type="button" class="voice-button" @click="test.cancel"><span class="control-label">{{ t('cancel') }}</span></button>
            </div>
          </div>
          <Transition name="voice-reveal">
            <div v-if="test.state !== 'idle' || testResult || (dirty && !saveFailed)" class="voice-test-result" role="status">
              <template v-if="test.state === 'recording'">
                {{ test.interimTranscript || t('voiceTestRecording', { seconds: test.elapsedSeconds }) }}
              </template>
              <template v-else-if="test.state === 'transcribing'">{{ t('voiceTranscribing') }}</template>
              <template v-else-if="testResult">{{ t('voiceRawTestResult') }}: {{ testResult }}</template>
              <template v-else>{{ t('voiceTestSave') }}</template>
            </div>
          </Transition>
        </div>
      </div>

      <div v-show="activeTab === 'models'" :id="tabsId + '-panel-models'" class="voice-panel" :class="{ 'voice-panel-active': activeTab === 'models' }" role="tabpanel" :aria-labelledby="tabsId + '-tab-models'">
        <VoiceLocalModels :model-value="draft.model" :language="draft.language"
          @update:model-value="selectModel" @catalog="localCatalog = $event" />
      </div>

      <div v-show="activeTab === 'dictionary'" :id="tabsId + '-panel-dictionary'" class="voice-panel" :class="{ 'voice-panel-active': activeTab === 'dictionary' }" role="tabpanel" :aria-labelledby="tabsId + '-tab-dictionary'">
        <h3>{{ t('voiceSectionDictionary') }}</h3>
        <div class="voice-card voice-fields">
          <label class="voice-field">
            <span>{{ t('voiceSharedDictionary') }}</span>
            <textarea v-model="words" rows="3" :placeholder="t('voiceDictionaryHint')" :aria-invalid="Boolean(sharedVocabularyError)" />
            <span v-if="sharedVocabularyError" class="voice-field-error" role="status">{{ sharedVocabularyError }}</span>
          </label>
          <label v-if="workingDirectory?.trim()" class="voice-field">
            <span>{{ t('voiceProjectDictionary') }}</span>
            <span class="settings-item-sub break-all">{{ t('voiceProjectDictionaryHint', { project: workingDirectory }) }}</span>
            <textarea v-model="projectWords" rows="3" :placeholder="t('voiceDictionaryHint')"
              :aria-invalid="Boolean(projectVocabularyError)" />
            <span v-if="projectVocabularyError" class="voice-field-error" role="status">{{ projectVocabularyError }}</span>
          </label>
          <label class="voice-field">
            <span>{{ t('voiceRecognitionPrompt') }}</span>
            <textarea v-model="options.prompt" rows="2" :aria-invalid="promptInvalid" />
            <span v-if="promptInvalid" class="voice-field-error" role="status">{{ t('voiceTextByteLimit', { max: 2000 }) }}</span>
          </label>
        </div>
      </div>

      <div v-show="activeTab === 'advanced'" :id="tabsId + '-panel-advanced'" class="voice-panel" :class="{ 'voice-panel-active': activeTab === 'advanced' }" role="tabpanel" :aria-labelledby="tabsId + '-tab-advanced'">
        <h3>{{ t('voiceSectionCleanup') }}</h3>
        <div class="voice-card">
          <div class="voice-setting-row">
            <span>{{ t('voiceRemoveFillers') }}</span>
            <ToggleSwitch v-model="options.removeFillers" :aria-label="t('voiceRemoveFillers')" />
          </div>
          <div class="voice-setting-row">
            <div>
              <p>{{ t('voiceCleanupEnable') }}</p>
              <p class="settings-item-sub">{{ t('voiceCleanupHint') }}</p>
            </div>
            <ToggleSwitch v-model="options.cleanupEnabled" :aria-label="t('voiceCleanupEnable')" />
          </div>
          <Transition name="voice-reveal">
            <div v-if="options.cleanupEnabled" class="voice-cleanup-fields">
              <div class="voice-setting-row">
                <span>{{ t('voiceCleanupModel') }}</span>
                <AppSelect v-model="options.cleanupModel" :options="cleanupOptions" :aria-label="t('voiceCleanupModel')" />
              </div>
              <div class="voice-fields">
                <p v-if="cleanupModelsError" role="status" class="settings-item-sub">{{ t('voiceCleanupModelsFailed') }}</p>
                <label class="voice-field">
                  <span>{{ t('voiceCleanupInstructions') }}</span>
                  <textarea v-model="options.cleanupInstructions" rows="2" :placeholder="t('voiceCleanupDefaultPrompt')"
                    :aria-invalid="cleanupInvalid" />
                  <span v-if="cleanupInvalid" class="voice-field-error" role="status">
                    {{ t('voiceTextByteLimit', { max: 2000 }) }}
                  </span>
                </label>
                <label class="voice-field">
                  <span>{{ t('voiceCorrectionCue') }}</span>
                  <AppTextInput v-model="options.correctionCue" :aria-invalid="cueInvalid" />
                  <span v-if="cueInvalid" class="voice-field-error" role="status">{{ t('voiceTextByteLimit', { max: 128 }) }}</span>
                </label>
              </div>
            </div>
          </Transition>
        </div>

        <h3>{{ t('voiceSectionAdvanced') }}</h3>
        <div class="voice-card">
          <div class="voice-setting-row">
            <span>{{ t('voiceAcceleration') }}</span>
            <AppSelect v-model="options.acceleration" :options="acceleratorOptions" :aria-label="t('voiceAcceleration')" />
          </div>
          <div class="voice-setting-row">
            <span>{{ t('voiceUnload') }}</span>
            <AppSelect v-model="options.idle" :options="idleOptions" :aria-label="t('voiceUnload')" />
          </div>
          <div class="voice-setting-row">
            <span>{{ t('voiceFilterSilence') }}</span>
            <ToggleSwitch v-model="options.filterSilence" :aria-label="t('voiceFilterSilence')" />
          </div>
          <div class="voice-setting-row">
            <span>{{ t('voiceStreamPreview') }}</span>
            <ToggleSwitch v-model="options.preview" :aria-label="t('voiceStreamPreview')" />
          </div>
          <div v-if="speech" class="voice-setting-row">
            <button type="button" class="voice-button" @click="loadDiagnostics">
              <AudioLines :size="14" aria-hidden="true" /> <span class="control-label">{{ t('voiceDiagnostics') }}</span>
            </button>
          </div>
          <Transition name="voice-reveal">
            <pre v-if="diagnosticsLoaded" class="voice-diagnostics" role="status">{{ nativeDiagnostics || t('voiceDiagnosticsEmpty') }}</pre>
          </Transition>
        </div>
      </div>
    </template>
    <div v-else-if="failed" class="voice-save-error" role="status">
      <span>{{ t('voiceStatusFailed') }}</span>
      <button type="button" class="voice-button" @click="loadVoice"><span class="control-label">{{ t('voiceRetry') }}</span></button>
    </div>
    <p v-else class="settings-item-sub mt-3" role="status">{{ t('loading') }}</p>
  </section>
</template>

<style scoped>
.voice-field-error {
  color: var(--color-danger);
  font-size: 12px;
}
.voice-settings { font-size: 14px; line-height: 20px; }
.voice-settings-header { display: flex; align-items: flex-start; gap: 16px; padding: 0 0 16px; }
.voice-settings-title { margin: 0 0 4px; }
.voice-enable { display: inline-flex; align-items: center; gap: 8px; min-height: 32px; color: var(--text-secondary); font-size: 13px; white-space: nowrap; }
.voice-tabs { display: flex; gap: 22px; overflow-x: auto; border-bottom: 1px solid var(--border-subtle); }
.voice-tabs button { flex-shrink: 0; padding: 10px 1px 9px; border-bottom: 2px solid transparent; color: var(--text-secondary); font-size: 13px; line-height: 20px; transition: color 160ms ease, border-color 160ms ease; }
.voice-tabs button:hover { color: var(--text-primary); }
.voice-tabs button[aria-selected="true"] { border-color: var(--sb-brand); color: var(--sb-brand); font-weight: 650; }
.voice-tabs button:focus-visible { outline-offset: -2px; }
.voice-panel { padding-top: 20px; }
.voice-panel-active { animation: voice-panel-in 200ms var(--ease-out-expo, ease-out); }
.voice-panel h3 { margin: 0 0 10px; font-size: 15px; line-height: 22px; color: var(--text-primary); font-weight: 600; }
.voice-card + h3 { margin-top: 24px; }
.voice-card { overflow: hidden; border: 1px solid var(--card-border); border-radius: 12px; background: var(--glass-card); box-shadow: var(--glass-rim); }
.voice-model-row { display: flex; align-items: center; gap: 12px; padding: 16px; background: var(--bg-subtle); }
.voice-model-icon { display: grid; place-items: center; width: 36px; height: 36px; border: 1px solid var(--icon-tile-border); border-radius: 9px; color: var(--icon-tile-color); background: var(--icon-tile-bg); box-shadow: var(--icon-tile-shadow); flex-shrink: 0; }
.voice-model-ready { display: flex; align-items: center; gap: 6px; color: var(--color-success); }
.voice-model-ready::before { content: ''; width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.voice-setting-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px 16px; min-height: 56px; padding: 13px 16px; }
.voice-setting-row > :first-child { min-width: 0; }
.voice-card > * + *, .voice-cleanup-fields > * + * { border-top: 1px solid var(--border-subtle); }
.voice-device-collapse { display: grid; grid-template-rows: 0fr; opacity: 0; border-top-color: transparent !important; transition: grid-template-rows 240ms var(--ease-out-expo, ease-out), opacity 180ms ease, border-color 180ms ease; }
.voice-device-collapse-open { grid-template-rows: 1fr; opacity: 1; border-top-color: var(--border-subtle) !important; }
.voice-device-collapse-inner { min-height: 0; overflow: hidden; visibility: hidden; transition: visibility 0s linear 240ms; }
.voice-device-collapse-open .voice-device-collapse-inner { visibility: visible; transition-delay: 0s; }
.voice-device-details, .voice-fields { padding: 16px; }
.voice-fields { display: grid; gap: 16px; }
.voice-field { display: grid; gap: 7px; font-size: 14px; line-height: 20px; }
.voice-field textarea { width: 100%; padding: 10px 12px; border: 1px solid var(--input-border); border-radius: 9px; background: var(--input-bg); color: var(--text-primary); font-size: 13px; line-height: 20px; resize: vertical; transition: border-color 150ms ease, box-shadow 150ms ease; }
.voice-field textarea:focus { outline: none; border-color: var(--sb-brand); box-shadow: var(--focus-ring-shadow); }
.voice-button { display: inline-flex; align-items: center; justify-content: center; gap: 6px; min-height: 32px; border: 1px solid var(--border-default); border-radius: 8px; padding: 0 12px; font-size: 13px; line-height: 1.25; color: var(--text-primary); transition: background-color 150ms ease, border-color 150ms ease, color 150ms ease, opacity 150ms ease; }
.voice-button:hover:not(:disabled) { background: var(--bg-hover); }
.voice-button:disabled { opacity: .45; }
.voice-chevron { flex-shrink: 0; transition: transform 220ms var(--ease-out-expo, ease-out); }
.voice-chevron-open { transform: rotate(180deg); }
.voice-save-error { display: flex; align-items: center; gap: 10px; margin-top: 12px; color: var(--color-danger); font-size: 13px; }
.voice-test-result { padding: 12px 16px; background: var(--bg-subtle); font-size: 13px; white-space: pre-wrap; overflow-wrap: anywhere; }
.voice-diagnostics { max-height: 160px; overflow: auto; padding: 12px 16px; color: var(--text-secondary); font-size: 13px; white-space: pre-wrap; overflow-wrap: anywhere; }
.voice-reveal-enter-active, .voice-reveal-leave-active { transition: opacity 180ms ease, transform 220ms var(--ease-out-expo, ease-out); }
.voice-reveal-enter-from, .voice-reveal-leave-to { opacity: 0; transform: translateY(-4px); }
@keyframes voice-panel-in { from { opacity: 0; transform: translateY(6px); } to { opacity: 1; transform: translateY(0); } }
@media (max-width: 620px) { .voice-enable > span { display: none; } }
@media (prefers-reduced-motion: reduce) {
  .voice-panel-active { animation: none; }
  .voice-device-collapse, .voice-device-collapse-inner, .voice-chevron, .voice-button, .voice-tabs button,
  .voice-reveal-enter-active, .voice-reveal-leave-active { transition: none; }
}
</style>
