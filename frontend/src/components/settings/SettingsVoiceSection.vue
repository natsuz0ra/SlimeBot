<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, proxyRefs, reactive, ref, shallowRef, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AudioLines, ChevronDown, Cpu, Mic, Play } from 'lucide-vue-next'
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

function snapshot(project: string): VoiceSettingsSnapshot {
  return {
    ...draft,
    model: draft.model.trim(),
    options: {
      ...options.value,
      microphoneId: options.value.microphonePriority[0] ?? '',
      microphonePriority: [...options.value.microphonePriority],
      vocabulary: parseWords(words.value),
    },
    projectVocabulary: project.trim() ? parseWords(projectWords.value) : undefined,
  }
}

const dirty = computed(() => Boolean(savedSnapshot.value &&
  Object.keys(voiceSettingsChanges(savedSnapshot.value, snapshot(props.workingDirectory ?? ''))).length))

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
  const next = snapshot(savingScope.project)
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
      <span class="settings-icon-tile"><Mic :size="20" :stroke-width="1.75" aria-hidden="true" /></span>
      <div class="min-w-0 flex-1">
        <h2 id="settings-voice-title" class="voice-settings-title">{{ t('voiceSetting') }}</h2>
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
        <button type="button" class="voice-button" @click="flushSave">{{ t('voiceRetry') }}</button>
      </div>

      <div v-show="activeTab === 'input'" :id="tabsId + '-panel-input'" class="voice-panel" role="tabpanel" :aria-labelledby="tabsId + '-tab-input'">
        <h3>{{ t('voiceSectionTranscription') }}</h3>
        <div class="voice-card">
          <div class="voice-model-row">
            <span class="voice-model-icon"><Cpu :size="17" aria-hidden="true" /></span>
            <div class="min-w-0 flex-1">
              <p class="font-semibold break-words">{{ model?.name || draft.model || t('voiceModel') }}</p>
              <p class="settings-item-sub" :class="{ 'voice-model-ready': ready }">{{ statusMessage }}</p>
            </div>
            <button type="button" class="voice-button" @click="selectTab('models')">{{ t('voiceTabModels') }}</button>
          </div>
          <div class="voice-setting-row">
            <div>
              <p>{{ t('voiceLanguage') }}</p>
              <p v-if="languageHint" class="settings-item-sub">{{ languageHint }}</p>
            </div>
            <AppSelect v-model="draft.language" size="xs" :options="languages" :aria-label="t('voiceLanguage')" />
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
              {{ t('voiceMicrophonePriority') }} <ChevronDown :size="13" :class="{ 'rotate-180': devicesOpen }" aria-hidden="true" />
            </button>
          </div>
          <div v-show="devicesOpen" :id="tabsId + '-devices'" class="voice-device-details">
            <VoiceMicrophoneList v-model="options.microphonePriority" :devices="microphones" />
            <div class="flex flex-wrap items-center gap-2 mb-3">
              <button type="button" class="voice-button" @click="refreshMicrophones(true)">{{ t('voiceRefreshMicrophones') }}</button>
              <span v-if="microphoneError" class="settings-item-sub" role="status">{{ t('voiceMicrophoneListFailed') }}</span>
            </div>
            <p class="font-medium">{{ t('voiceMicrophoneTest') }}</p>
            <p class="settings-item-sub">{{ t('voiceMicrophoneTestHint') }}</p>
            <VoiceMicrophoneTest v-if="devicesOpen" :device-id="selectedMicrophone" />
          </div>
          <div class="voice-setting-row">
            <span>{{ t('voiceGesture') }}</span>
            <AppSelect v-model="options.gesture" size="xs" :options="gestureOptions" :aria-label="t('voiceGesture')" />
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
                {{ t(test.state === 'recording' ? 'voiceFinishRecording' : 'voiceTestStart') }}
              </button>
              <button v-if="test.state !== 'idle'" type="button" class="voice-button" @click="test.cancel">{{ t('cancel') }}</button>
            </div>
          </div>
          <div v-if="test.state !== 'idle' || testResult || (dirty && !saveFailed)" class="voice-test-result" role="status">
            <template v-if="test.state === 'recording'">
              {{ test.interimTranscript || t('voiceTestRecording', { seconds: test.elapsedSeconds }) }}
            </template>
            <template v-else-if="test.state === 'transcribing'">{{ t('voiceTranscribing') }}</template>
            <template v-else-if="testResult">{{ t('voiceRawTestResult') }}: {{ testResult }}</template>
            <template v-else>{{ t('voiceTestSave') }}</template>
          </div>
        </div>
      </div>

      <div v-show="activeTab === 'models'" :id="tabsId + '-panel-models'" class="voice-panel" role="tabpanel" :aria-labelledby="tabsId + '-tab-models'">
        <h3>{{ t('voiceLocalModels') }}</h3>
        <VoiceLocalModels :model-value="draft.model" :language="draft.language" :disabled="false"
          @update:model-value="selectModel" @catalog="localCatalog = $event" />
      </div>

      <div v-show="activeTab === 'dictionary'" :id="tabsId + '-panel-dictionary'" class="voice-panel" role="tabpanel" :aria-labelledby="tabsId + '-tab-dictionary'">
        <h3>{{ t('voiceSectionDictionary') }}</h3>
        <div class="voice-card voice-fields">
          <label class="voice-field">
            <span>{{ t('voiceSharedDictionary') }}</span>
            <textarea v-model="words" maxlength="16000" rows="3" :placeholder="t('voiceDictionaryHint')" />
          </label>
          <label v-if="workingDirectory?.trim()" class="voice-field">
            <span>{{ t('voiceProjectDictionary') }}</span>
            <span class="settings-item-sub break-all">{{ t('voiceProjectDictionaryHint', { project: workingDirectory }) }}</span>
            <textarea v-model="projectWords" maxlength="16000" rows="3" :placeholder="t('voiceDictionaryHint')" />
          </label>
          <label class="voice-field">
            <span>{{ t('voiceRecognitionPrompt') }}</span>
            <textarea v-model="options.prompt" maxlength="2000" rows="2" />
          </label>
        </div>
      </div>

      <div v-show="activeTab === 'advanced'" :id="tabsId + '-panel-advanced'" class="voice-panel" role="tabpanel" :aria-labelledby="tabsId + '-tab-advanced'">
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
          <template v-if="options.cleanupEnabled">
            <div class="voice-setting-row">
              <span>{{ t('voiceCleanupModel') }}</span>
              <AppSelect v-model="options.cleanupModel" size="xs" :options="cleanupOptions" :aria-label="t('voiceCleanupModel')" />
            </div>
            <div class="voice-fields">
              <p v-if="cleanupModelsError" role="status" class="settings-item-sub">{{ t('voiceCleanupModelsFailed') }}</p>
              <label class="voice-field">
                <span>{{ t('voiceCleanupInstructions') }}</span>
                <textarea v-model="options.cleanupInstructions" maxlength="2000" rows="2" :placeholder="t('voiceCleanupDefaultPrompt')" />
              </label>
              <label class="voice-field">
                <span>{{ t('voiceCorrectionCue') }}</span>
                <AppTextInput v-model="options.correctionCue" maxlength="128" />
              </label>
            </div>
          </template>
        </div>

        <h3>{{ t('voiceSectionAdvanced') }}</h3>
        <div class="voice-card">
          <div class="voice-setting-row">
            <span>{{ t('voiceAcceleration') }}</span>
            <AppSelect v-model="options.acceleration" size="xs" :options="acceleratorOptions" :aria-label="t('voiceAcceleration')" />
          </div>
          <div class="voice-setting-row">
            <span>{{ t('voiceUnload') }}</span>
            <AppSelect v-model="options.idle" size="xs" :options="idleOptions" :aria-label="t('voiceUnload')" />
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
              <AudioLines :size="14" aria-hidden="true" /> {{ t('voiceDiagnostics') }}
            </button>
          </div>
          <pre v-if="diagnosticsLoaded" class="voice-diagnostics" role="status">{{ nativeDiagnostics || t('voiceDiagnosticsEmpty') }}</pre>
        </div>
      </div>
    </template>
    <div v-else-if="failed" class="voice-save-error" role="status">
      <span>{{ t('voiceStatusFailed') }}</span>
      <button type="button" class="voice-button" @click="loadVoice">{{ t('voiceRetry') }}</button>
    </div>
    <p v-else class="settings-item-sub mt-3" role="status">{{ t('loading') }}</p>
  </section>
</template>

<style scoped>
.voice-settings { font-size: 13px; }
.voice-settings-header { display: flex; align-items: center; gap: 11px; padding: 2px 0 14px; }
.voice-settings-header .settings-icon-tile { width: 40px; height: 40px; flex-shrink: 0; }
.voice-settings-title { margin: 0 0 3px; font-size: 20px; line-height: 1.25; font-weight: 650; color: var(--text-primary); }
.voice-enable { display: inline-flex; align-items: center; gap: 7px; color: var(--text-secondary); font-size: 12px; }
.voice-tabs { display: flex; gap: 16px; overflow-x: auto; border-bottom: 1px solid var(--border-subtle); }
.voice-tabs button { flex-shrink: 0; padding: 8px 1px; border-bottom: 2px solid transparent; color: var(--text-secondary); font-size: 12px; }
.voice-tabs button:hover { color: var(--text-primary); }
.voice-tabs button[aria-selected="true"] { border-color: var(--sb-brand); color: var(--sb-brand); font-weight: 650; }
.voice-tabs button:focus-visible { outline-offset: -2px; }
.voice-panel { padding-top: 12px; }
.voice-panel h3 { margin: 0 0 7px; font-size: 12px; color: var(--text-secondary); font-weight: 600; }
.voice-card + h3 { margin-top: 16px; }
.voice-card { border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--card-bg); }
.voice-model-row { display: flex; align-items: center; gap: 10px; padding: 11px; border-radius: 9px 9px 0 0; background: var(--bg-subtle); }
.voice-model-icon { display: grid; place-items: center; width: 30px; height: 30px; border: 1px solid var(--border-subtle); border-radius: 7px; color: var(--sb-brand); background: var(--card-bg); flex-shrink: 0; }
.voice-model-ready { display: flex; align-items: center; gap: 5px; color: var(--color-success); }
.voice-model-ready::before { content: ''; width: 5px; height: 5px; border-radius: 50%; background: currentColor; }
.voice-setting-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; min-height: 39px; padding: 6px 11px; }
.voice-card > * + * { border-top: 1px solid var(--border-subtle); }
.voice-device-details, .voice-fields { padding: 10px 11px; }
.voice-fields { display: grid; gap: 10px; }
.voice-field { display: grid; gap: 5px; font-size: 12px; }
.voice-field textarea { width: 100%; padding: 7px 9px; border: 1px solid var(--input-border); border-radius: 8px; background: var(--input-bg); color: var(--text-primary); resize: vertical; }
.voice-field textarea:focus { outline: none; border-color: var(--sb-brand); box-shadow: var(--focus-ring-shadow); }
.voice-button { display: inline-flex; align-items: center; gap: 5px; min-height: 26px; border: 1px solid var(--border-default); border-radius: 7px; padding: 3px 8px; font-size: 12px; color: var(--text-primary); }
.voice-button:hover:not(:disabled) { background: var(--bg-hover); }
.voice-button:disabled { opacity: .45; }
.voice-save-error { display: flex; align-items: center; gap: 8px; margin-top: 9px; color: var(--color-danger); font-size: 12px; }
.voice-test-result { padding: 8px 11px; background: var(--bg-subtle); border-radius: 0 0 9px 9px; font-size: 12px; white-space: pre-wrap; overflow-wrap: anywhere; }
.voice-diagnostics { max-height: 130px; overflow: auto; padding: 8px 11px; color: var(--text-secondary); font-size: 12px; white-space: pre-wrap; overflow-wrap: anywhere; }
@media (max-width: 620px) { .voice-enable > span { display: none; } }
</style>
