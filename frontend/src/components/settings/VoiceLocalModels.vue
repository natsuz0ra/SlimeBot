<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import AppSelect from '@/components/ui/AppSelect.vue'
import type { SpeechLocalModel } from '@/types/desktopSpeech'
import { localVoiceModels } from '@/utils/voiceModels'
import { useToast } from '@/composables/useToast'

const props = defineProps<{ modelValue: string; language: string }>()
const emit = defineEmits<{
  'update:modelValue': [value: string]
  catalog: [models: SpeechLocalModel[]]
}>()
const { t, locale } = useI18n()
const toast = useToast()
const speech = window.slimebotDesktop?.speech
const models = ref<SpeechLocalModel[]>([])
const silenceModel = ref<Pick<SpeechLocalModel, 'id' | 'state'>>()
const version = ref('')
const search = ref('')
const language = ref('auto')
const sort = ref('recommended')
const installedOnly = ref('all')
const loading = ref(true)
const failed = ref(false)
const busy = ref(new Set<string>())
let generation = 0
let unsubscribe: (() => void) | undefined
const preferred = computed(() => props.language === 'auto' ? locale.value.split('-')[0]! : props.language.split('-')[0]!)
const languages = computed(() => {
  const names = new Intl.DisplayNames([locale.value], { type: 'language' })
  const values = [...new Set(models.value.flatMap(model => model.languages))].map(value => {
    let label = value
    try { label = names.of(value) ?? value } catch { /* Keep the catalog label for invalid tags. */ }
    return { value, label }
  })
  return [{ value: 'auto', label: t('voiceModelAllLanguages') }, ...values.sort((a, b) => a.label.localeCompare(b.label))]
})
const sortOptions = computed(() => [
  { value: 'recommended', label: t('voiceModelRecommended') }, { value: 'size', label: t('voiceModelSize') },
  { value: 'accuracy', label: t('voiceModelAccuracy') }, { value: 'speed', label: t('voiceModelSpeed') },
])
const availabilityOptions = computed(() => [
  { value: 'all', label: t('voiceModelAll') },
  { value: 'installed', label: t('voiceModelDownloadedOnly') },
])
const listed = computed(() => {
  const result = localVoiceModels(models.value, search.value, language.value, preferred.value, sort.value)
  return installedOnly.value === 'installed' ? result.filter(model => model.state === 'installed') : result
})
const installed = computed(() => models.value.some(model => model.state === 'installed'))
const languageLabel = computed(() => language.value === 'auto' ? preferred.value : language.value)

async function refresh() {
  if (!speech) return
  const versionId = ++generation
  try {
    const catalog = await speech.catalog()
    if (versionId !== generation) return
    if (catalog.error !== undefined) throw new Error(catalog.error)
    models.value = catalog.models
    silenceModel.value = catalog.silenceModel
    version.value = catalog.engineVersion
    failed.value = false
    emit('catalog', models.value)
  } catch {
    if (versionId === generation) failed.value = true
  } finally {
    if (versionId === generation) loading.value = false
  }
}

function progress(model: SpeechLocalModel) {
  return model.size > 0 && Number.isFinite(model.received)
    ? Math.floor(Math.max(0, Math.min(100, model.received / model.size * 100))) : 0
}

async function operate(action: 'download' | 'cancelDownload' | 'delete' | 'file' | 'directory', id: string) {
  if (!speech || busy.value.has(id)) return
  busy.value.add(id)
  try {
    const reply = await (action === 'file' || action === 'directory' ? speech.link(id, action === 'directory') : speech[action](id))
    if (reply.error) throw new Error(reply.error)
    if (action === 'delete' && props.modelValue === id) {
      const replacement = models.value.find(model => model.id !== id && model.state === 'installed')
      emit('update:modelValue', replacement?.id ?? '')
    }
  } catch {
    toast.error(t('voiceNativeOperationFailed'))
  } finally {
    busy.value.delete(id)
  }
}

onMounted(() => {
  unsubscribe = speech?.onModelChanged(() => { void refresh() })
  void refresh()
})
onUnmounted(() => {
  generation++
  unsubscribe?.()
})
</script>

<template>
  <div>
    <div class="local-model-heading">
      <h3>{{ t('voiceLocalModels') }}</h3>
      <span v-if="version && !failed" class="settings-item-sub">{{ t('voiceEngineVersion', { version }) }}</span>
    </div>
    <p v-if="!speech" class="settings-item-sub">{{ t('voiceLocalDesktopOnly') }}</p>
    <p v-else-if="loading" class="settings-item-sub" role="status">{{ t('voiceModelLoading') }}</p>
    <div v-else-if="failed" class="flex items-center gap-2" role="status">
      <p class="settings-item-sub">{{ t('voiceLocalCatalogFailed') }}</p>
      <button type="button" class="settings-action-text account-edit-btn rounded-md px-2 py-1" @click="refresh"><span class="control-label">{{ t('voiceRetry') }}</span></button>
    </div>
    <template v-else>
      <p v-if="!installed" class="settings-item-sub mb-2">{{ t('voiceLocalFirstSetup') }}</p>
      <div class="flex flex-wrap items-center gap-2">
        <div class="min-w-36 flex-1">
          <AppTextInput v-model="search" :placeholder="t('voiceModelSearch')" :aria-label="t('voiceModelSearch')" />
        </div>
        <AppSelect v-model="installedOnly" :options="availabilityOptions" :aria-label="t('voiceModelAvailability')" />
        <AppSelect v-model="language" :options="languages" :aria-label="t('voiceLanguage')" />
        <AppSelect v-model="sort" :options="sortOptions" :aria-label="t('voiceModelSort')" />
      </div>
      <p v-if="!listed.length" class="settings-item-sub mt-2">{{ t('voiceModelNone') }}</p>
      <ul v-else class="local-models mt-2" :aria-label="t('voiceLocalModels')">
        <li v-for="model in listed" :key="model.id" class="local-model">
          <div class="flex flex-wrap items-center gap-x-2">
            <strong>{{ model.name }}</strong>
            <small v-if="model.recommended && model.languages.includes(preferred)">{{ t('voiceModelRecommended') }}</small>
            <small v-if="model.supportsStreaming">{{ t('voiceModelStreaming') }}</small>
            <small v-if="model.linked">{{ t('voiceModelLinked') }}</small>
          </div>
          <p class="settings-item-sub">{{ model.description }}</p>
          <div class="flex flex-wrap gap-x-2 settings-item-sub">
            <span>{{ (model.size / 2 ** 20).toFixed(0) }} MiB</span>
            <span>{{ model.languages.slice(0, 12).join(', ') }}{{ model.languages.length > 12 ? '…' : '' }}</span>
            <span v-if="model.benchmark?.accuracy?.[languageLabel]">
              {{ t('voiceModelBenchmarkAccuracy', model.benchmark.accuracy[languageLabel] ?? {}) }}
            </span>
            <span v-if="model.benchmark?.secondsPer30s?.cpu">
              {{ t('voiceModelBenchmarkSpeed', { seconds: model.benchmark.secondsPer30s.cpu.toFixed(1) }) }}
            </span>
          </div>
          <div class="mt-1 flex flex-wrap items-center gap-1">
            <template v-if="model.state === 'installed'">
              <button type="button" class="settings-action-text account-edit-btn rounded-md px-2 py-1" :disabled="busy.has(model.id) || modelValue === model.id"
                @click="emit('update:modelValue', model.id)"><span class="control-label">{{ t(modelValue === model.id ? 'voiceModelSelected' : 'voiceModelSelect') }}</span></button>
              <button type="button" class="settings-action-text account-edit-btn rounded-md px-2 py-1"
                :disabled="busy.has(model.id)" @click="operate('delete', model.id)"><span class="control-label">{{ t('delete') }}</span></button>
            </template>
            <template v-else-if="model.state === 'downloading' || model.state === 'verifying'">
              <progress v-if="model.state === 'downloading'" :value="progress(model)" max="100" :aria-label="t('voiceModelDownload')" />
              <span class="settings-item-sub" role="status">{{ t(model.state === 'verifying' ? 'voiceModelVerifying' : 'voiceModelDownloading') }}
                {{ model.state === 'downloading' ? `${progress(model)}%` : '' }}</span>
              <button type="button" class="settings-action-text account-edit-btn rounded-md px-2 py-1"
                :disabled="busy.has(model.id)" @click="operate('cancelDownload', model.id)"><span class="control-label">{{ t('cancel') }}</span></button>
            </template>
            <template v-else>
              <p v-if="model.state === 'failed'" class="settings-item-sub" role="status">{{ t('voiceNativeOperationFailed') }}</p>
              <button v-for="action in (['download', 'file', 'directory'] as const)" :key="action" type="button"
                class="settings-action-text account-edit-btn rounded-md px-2 py-1" :disabled="busy.has(model.id)"
                @click="operate(action, model.id)"><span class="control-label">{{ t({ download: 'voiceModelDownload', file: 'voiceModelLinkFile', directory: 'voiceModelLinkFolder' }[action]) }}</span></button>
            </template>
          </div>
        </li>
      </ul>
      <div v-if="silenceModel && silenceModel.state !== 'installed'" class="mt-2 flex flex-wrap items-center gap-2">
        <span class="settings-item-sub">{{ t('voiceSilenceModelSetup') }}</span>
        <template v-if="silenceModel.state === 'downloading' || silenceModel.state === 'verifying'">
          <span class="settings-item-sub" role="status">{{ t(silenceModel.state === 'downloading' ? 'voiceModelDownloading' : 'voiceModelVerifying') }}</span>
          <button type="button" class="settings-action-text account-edit-btn rounded-md px-2 py-1"
            :disabled="busy.has(silenceModel.id)" @click="operate('cancelDownload', silenceModel.id)"><span class="control-label">{{ t('cancel') }}</span></button>
        </template>
        <template v-else>
          <button type="button" class="settings-action-text account-edit-btn rounded-md px-2 py-1" :disabled="busy.has(silenceModel.id)"
            @click="operate('download', silenceModel.id)"><span class="control-label">{{ t('voiceModelDownload') }}</span></button>
          <button type="button" class="settings-action-text account-edit-btn rounded-md px-2 py-1" :disabled="busy.has(silenceModel.id)"
            @click="operate('file', silenceModel.id)"><span class="control-label">{{ t('voiceModelLinkFile') }}</span></button>
          <span v-if="silenceModel.state === 'failed'" class="settings-item-sub" role="status">{{ t('voiceNativeOperationFailed') }}</span>
        </template>
      </div>
    </template>
  </div>
</template>

<style scoped>
.local-model-heading { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 4px 12px; margin-bottom: 12px; }
.local-model-heading h3 { font-size: 15px; line-height: 22px; color: var(--text-primary); font-weight: 600; }
.local-models { max-height: 420px; overflow: auto; border: 1px solid var(--card-border); border-radius: 12px; background: var(--glass-card); box-shadow: var(--glass-rim); }
.local-model { padding: 14px 16px; font-size: 13px; line-height: 20px; transition: background-color 150ms ease; }
.local-model:hover { background: var(--bg-hover); }
.local-model + .local-model { border-top: 1px solid var(--border-subtle); }
.local-model strong { font-size: 14px; font-weight: 600; }
.local-model small { color: var(--text-secondary); font-size: 12px; }
.local-model progress { width: 140px; accent-color: var(--sb-brand); }
</style>
