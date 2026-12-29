<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { ChevronLeft, ChevronRight, ExternalLink, Plus, RefreshCw, RotateCcw, Search, SlidersHorizontal, Trash2, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { llmAPI } from '@/api/llm'
import AppDialog from '@/components/ui/AppDialog.vue'
import AppPasswordInput from '@/components/ui/AppPasswordInput.vue'
import AppSelect, { type SelectOption } from '@/components/ui/AppSelect.vue'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import ProviderIcon from '@/components/ui/ProviderIcon.vue'
import type { DiscoveredModel, LLMProvider, ModelProvider, ProviderForm, ProviderPreset, ProviderPresetCatalog } from '@/types/settings'
import { allProviderIcons } from '@/utils/providerIcons'
import {
  createProviderForm,
  customProviderProtocols,
  hasFixedAnthropicAuth,
  matchesProviderPreset,
  providerConnection,
  providerProtocolLabels,
  providerProtocols,
} from '@/utils/providerPresets'

type ProviderModelDraft = {
  name: string
  model: string
  contextSize?: number
  contextSizeSource?: 'auto' | 'detected' | 'fallback' | 'manual'
}

const props = defineProps<{
  initialForm: ProviderForm
  editingProvider?: LLMProvider
  saving: boolean
  createProvider?: (form: ProviderForm) => Promise<LLMProvider | null>
  addModels?: (providerId: string, models: ProviderModelDraft[]) => Promise<boolean>
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ save: [form: ProviderForm] }>()
const { t } = useI18n()

const categoryLabels = {
  all: 'providerCategoryAll', vendor: 'providerCategoryVendor', relay: 'providerCategoryRelay', local: 'providerCategoryLocal',
} as const
const categories = ['all', 'vendor', 'relay', 'local'] as const
const catalog = ref<ProviderPresetCatalog>()
const catalogLoading = ref(false)
const catalogFailed = ref(false)
const step = ref<'picking' | 'configure' | 'models'>('picking')
const picking = computed(() => step.value === 'picking')
const category = ref<typeof categories[number]>('all')
const query = ref('')
const picker = ref<HTMLElement>()
const connection = ref<HTMLElement>()
const advancedSectionRef = ref<HTMLElement>()
const iconPickerRef = ref<HTMLElement>()
const form = ref(createProviderForm())
const advancedOpen = ref(false)
const iconPickerOpen = ref(false)
const iconQuery = ref('')
const headerRows = ref<{ id: number; name: string; value: string }[]>([])
const headerError = ref(false)
let nextHeaderId = 0

// Step 3: add models for newly created provider
const createdProvider = ref<LLMProvider | null>(null)
const discoveredModels = ref<DiscoveredModel[]>([])
const discoveringModels = ref(false)
const discoverModelsError = ref('')
const modelSearch = ref('')
const selectedModelIds = ref<string[]>([])
const manualModelId = ref('')
const manualModelName = ref('')
const manualModels = ref<Array<{ id: string; name: string }>>([])
let modelDiscoveryRequest = 0

const visibleDiscoveredModels = computed(() => {
  const q = modelSearch.value.trim().toLowerCase()
  return discoveredModels.value.filter(item => !q || item.id.toLowerCase().includes(q) || item.name.toLowerCase().includes(q))
})

const dialogTitle = computed(() => {
  if (props.editingProvider) return t('editProvider')
  if (step.value === 'picking') return t('addProvider')
  if (step.value === 'models') return t('providerStepModels')
  return t('providerConfigure')
})

const dialogWidth = computed(() => {
  if (step.value === 'picking') return '720px'
  if (step.value === 'models') return '580px'
  return '540px'
})

const dialogConfirmText = computed(() => {
  if (step.value === 'models') return t('providerFinishModels')
  if (!props.editingProvider && props.createProvider && props.addModels) return t('providerNextModels')
  return t('save')
})

const dialogCancelText = computed(() => step.value === 'models' ? t('providerSkipModels') : t('cancel'))

const totalSelectedCount = computed(() => selectedModelIds.value.length + manualModels.value.length)

const preset = computed(() => catalog.value?.presets.find(item => item.id === form.value.presetId))
const region = computed(() => {
  const regions = preset.value?.regions
  if (form.value.regionId) return regions?.find(item => item.id === form.value.regionId)
  const baseUrl = form.value.baseUrl.replace(/\/+$/, '')
  return regions?.find(item => item.endpoints[form.value.protocol] === baseUrl) ?? regions?.[0]
})
const protocols = computed<ModelProvider[]>(() => {
  const endpoints = region.value?.endpoints ?? preset.value?.endpoints
  if (endpoints) return providerProtocols.filter(value => value in endpoints || value === form.value.protocol)
  return customProviderProtocols.includes(form.value.protocol)
    ? customProviderProtocols
    : [...customProviderProtocols, form.value.protocol]
})
const regionOptions = computed<SelectOption[]>(() => (preset.value?.regions ?? []).map(item => ({ value: item.id, label: item.name })))
const authHeaderOptions = computed<SelectOption[]>(() => [
  { value: '', label: t('providerAuthAuto') as string },
  { value: 'x-api-key', label: 'x-api-key' },
  { value: 'bearer', label: 'Bearer' },
])
const groups = computed(() => categories.slice(1)
  .filter(kind => category.value === 'all' || kind === category.value)
  .map(kind => ({
    kind,
    presets: catalog.value?.presets.filter(item => item.kind === kind && matchesProviderPreset(item, query.value)) ?? [],
  }))
  .filter(group => group.presets.length > 0))
const icons = computed(() => catalog.value
  ? allProviderIcons(catalog.value).filter(icon => icon.includes(iconQuery.value.trim().toLowerCase()))
  : [])
const keysUrl = computed(() => region.value?.keysUrl ?? preset.value?.keysUrl)
const website = computed(() => region.value?.website ?? preset.value?.website)
const keyOptional = computed(() => preset.value?.noKey || form.value.protocol !== 'anthropic' || /^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])(?=[:/]|$)/i.test(form.value.baseUrl))
const showAnthropicAuth = computed(() => form.value.protocol === 'anthropic' && !hasFixedAnthropicAuth(form.value.presetId, form.value.baseUrl))

async function loadCatalog() {
  if (catalog.value || catalogLoading.value) return
  catalogFailed.value = false
  catalogLoading.value = true
  try { catalog.value = await llmAPI.presets() }
  catch { catalogFailed.value = true }
  finally { catalogLoading.value = false }
}

watch(visible, shown => {
  if (!shown) return
  step.value = props.editingProvider ? 'configure' : 'picking'
  form.value = { ...props.initialForm }
  headerRows.value = Object.entries(form.value.headers).map(([name, value]) => ({ id: nextHeaderId++, name, value }))
  query.value = ''
  iconQuery.value = ''
  category.value = 'all'
  advancedOpen.value = false
  iconPickerOpen.value = false
  headerError.value = false
  createdProvider.value = null
  discoveredModels.value = []
  discoveringModels.value = false
  discoverModelsError.value = ''
  modelSearch.value = ''
  selectedModelIds.value = []
  manualModelId.value = ''
  manualModelName.value = ''
  manualModels.value = []
  modelDiscoveryRequest++
  void loadCatalog()
})

async function choosePreset(item?: ProviderPreset) {
  form.value = createProviderForm(item)
  headerRows.value = []
  headerError.value = false
  advancedOpen.value = false
  iconPickerOpen.value = false
  step.value = 'configure'
  await nextTick()
  connection.value?.querySelector<HTMLElement>(item && form.value.baseUrl ? '#provider-api-key' : '#provider-name')?.focus()
}

async function backToPicker() {
  step.value = 'picking'
  await nextTick()
  picker.value?.querySelector('input')?.focus()
}

function changeConnection(regionId: string, protocol: ModelProvider) {
  if (!preset.value) {
    form.value.protocol = protocol
    return
  }
  Object.assign(form.value, providerConnection(preset.value, regionId, protocol))
}

const baseUrlPlaceholder = computed(() => {
  if (preset.value?.endpointPlaceholder) return preset.value.endpointPlaceholder
  if (form.value.protocol === 'gemini') return 'https://api.example.com/v1beta'
  return 'https://api.example.com/v1'
})

async function scrollElementIntoView(target?: HTMLElement) {
  await nextTick()
  target?.scrollIntoView({ behavior: 'smooth', block: 'end' })
}

async function toggleAdvanced() {
  advancedOpen.value = !advancedOpen.value
  if (advancedOpen.value) {
    await scrollElementIntoView(advancedSectionRef.value)
  }
}

async function toggleIconPicker() {
  iconPickerOpen.value = !iconPickerOpen.value
  if (iconPickerOpen.value) {
    await scrollElementIntoView(iconPickerRef.value)
  }
}

async function addHeader(name = '') {
  headerRows.value.push({ id: nextHeaderId++, name, value: '' })
  await scrollElementIntoView(advancedSectionRef.value)
}

function headerAdded(name: string) {
  return headerRows.value.some(row => row.name.trim().toLowerCase() === name.toLowerCase())
}

async function discoverCreatedProviderModels(providerId: string) {
  const reqId = ++modelDiscoveryRequest
  discoveredModels.value = []
  discoverModelsError.value = ''
  discoveringModels.value = true
  try {
    const found = await llmAPI.discover(providerId)
    if (reqId === modelDiscoveryRequest) discoveredModels.value = found
  } catch (error) {
    if (reqId === modelDiscoveryRequest) {
      const response = error as { response?: { data?: { error?: string } }; message?: string }
      discoverModelsError.value = response.response?.data?.error || response.message || t('modelDiscoverFailed')
    }
  } finally {
    if (reqId === modelDiscoveryRequest) discoveringModels.value = false
  }
}

function toggleModelSelection(modelId: string) {
  const idx = selectedModelIds.value.indexOf(modelId)
  if (idx >= 0) selectedModelIds.value.splice(idx, 1)
  else selectedModelIds.value.push(modelId)
}

function selectAllVisibleModels() {
  const next = new Set(selectedModelIds.value)
  for (const item of visibleDiscoveredModels.value) next.add(item.id)
  selectedModelIds.value = Array.from(next)
}

function invertVisibleModelSelection() {
  const next = new Set(selectedModelIds.value)
  for (const item of visibleDiscoveredModels.value) {
    if (next.has(item.id)) next.delete(item.id)
    else next.add(item.id)
  }
  selectedModelIds.value = Array.from(next)
}

function addManualModel() {
  const id = manualModelId.value.trim()
  if (!id) return
  if (!manualModels.value.some(item => item.id === id)) {
    manualModels.value.push({ id, name: manualModelName.value.trim() || id })
  }
  manualModelId.value = ''
  manualModelName.value = ''
}

function removeManualModel(id: string) {
  manualModels.value = manualModels.value.filter(item => item.id !== id)
}

async function confirmModels() {
  if (!createdProvider.value || !props.addModels) {
    visible.value = false
    return
  }
  addManualModel()
  const drafts: ProviderModelDraft[] = []
  const seen = new Set<string>()
  const addDraft = (draft: ProviderModelDraft) => {
    if (!draft.model || seen.has(draft.model)) return
    seen.add(draft.model)
    drafts.push(draft)
  }
  const hasExplicitSelection = selectedModelIds.value.length > 0 || manualModels.value.length > 0
  if (!hasExplicitSelection) {
    for (const item of discoveredModels.value) {
      addDraft({
        name: item.name || item.id,
        model: item.id,
        contextSize: item.contextSize || 0,
        contextSizeSource: item.contextSize ? 'detected' : 'fallback',
      })
    }
  } else {
    const selectedSet = new Set(selectedModelIds.value)
    for (const item of discoveredModels.value) {
      if (!selectedSet.has(item.id)) continue
      addDraft({
        name: item.name || item.id,
        model: item.id,
        contextSize: item.contextSize || 0,
        contextSizeSource: item.contextSize ? 'detected' : 'fallback',
      })
    }
    for (const item of manualModels.value) {
      addDraft({ name: item.name, model: item.id, contextSize: 0, contextSizeSource: 'auto' })
    }
  }
  await props.addModels(createdProvider.value.id, drafts)
}

async function save() {
  if (step.value === 'models') {
    await confirmModels()
    return
  }
  const headers: [string, string][] = headerRows.value.map(row => [row.name.trim(), row.value])
  const namedHeaders = headers.filter(([name]) => name)
  headerError.value = new Set(namedHeaders.map(([name]) => name.toLowerCase())).size !== namedHeaders.length
  if (headerError.value) {
    advancedOpen.value = true
    return
  }
  const payload: ProviderForm = { ...form.value, regionId: region.value?.id ?? form.value.regionId, headers: Object.fromEntries(namedHeaders) }
  if (!props.editingProvider && props.createProvider && props.addModels) {
    const created = await props.createProvider(payload)
    if (!created) return
    createdProvider.value = created
    step.value = 'models'
    void discoverCreatedProviderModels(created.id)
    return
  }
  emit('save', payload)
}
</script>

<template>
  <AppDialog
    v-model:visible="visible"
    :title="dialogTitle"
    :width="dialogWidth"
    :hide-footer="picking"
    :confirm-text="dialogConfirmText"
    :cancel-text="dialogCancelText"
    :confirm-loading="saving"
    :show-close="!saving"
    :close-on-mask="!saving"
    :close-on-esc="!saving"
    @confirm="save"
  >
    <div v-if="picking" ref="picker" class="provider-picker">
      <div class="picker-sticky">
        <div class="picker-toolbar">
          <div class="picker-search">
            <Search :size="15" :stroke-width="1.75" aria-hidden="true" />
            <input
              v-model="query"
              type="search"
              autofocus
              :placeholder="t('providerSearch')"
              :aria-label="t('providerSearch')"
            />
          </div>
          <button class="custom-provider-btn" type="button" @click="choosePreset()">
            <Plus :size="15" :stroke-width="1.85" aria-hidden="true" />
            <span class="control-label">{{ t('providerCustom') }}</span>
          </button>
        </div>

        <div class="picker-tabs" role="tablist" :aria-label="t('providerCategories')">
          <button
            v-for="kind in categories"
            :key="kind"
            type="button"
            role="tab"
            class="picker-tab"
            :class="{ active: category === kind }"
            :aria-selected="category === kind"
            @click="category = kind"
          >
            <span class="control-label">{{ t(categoryLabels[kind]) }}</span>
          </button>
        </div>
      </div>

      <p v-if="catalogLoading" class="provider-status" role="status"><LoadingSpinner size-class="w-4 h-4" />{{ t('loading') }}</p>
      <div v-else-if="catalogFailed" class="provider-status" role="alert">
        <span>{{ t('providerCatalogFailed') }}</span>
        <button type="button" class="secondary-btn" @click="loadCatalog"><span class="control-label">{{ t('providerRetryCatalog') }}</span></button>
      </div>
      <p v-else-if="!groups.length" class="provider-status">{{ t('providerNoMatches') }}</p>

      <div v-else class="preset-groups">
        <section v-for="group in groups" :key="group.kind" class="preset-group">
          <header class="preset-group-head">
            <h3>{{ t(categoryLabels[group.kind]) }}</h3>
            <span>{{ group.presets.length }}</span>
          </header>
          <div class="preset-grid">
            <button v-for="item in group.presets" :key="item.id" type="button" class="preset-card" @click="choosePreset(item)">
              <span class="settings-icon-tile preset-logo"><ProviderIcon :icon="item.icon" :size="20" /></span>
              <span class="preset-card-text">
                <strong>{{ item.name }}</strong>
                <span v-if="item.note" v-tooltip.truncate="item.note">{{ item.note }}</span>
              </span>
            </button>
          </div>
        </section>
      </div>
    </div>

    <form v-else-if="step === 'configure'" ref="connection" class="provider-connection" @submit.prevent="save">
      <div v-if="!editingProvider" class="provider-nav">
        <button type="button" class="provider-back-btn" @click="backToPicker">
          <ChevronLeft :size="15" :stroke-width="1.85" aria-hidden="true" />
          <span class="control-label">{{ t('providerBackToPresets') }}</span>
        </button>
      </div>

      <div class="provider-hero">
        <span class="settings-icon-tile provider-hero-logo">
          <ProviderIcon :icon="form.icon" :protocol="form.protocol" :size="24" />
        </span>
        <div class="provider-hero-info">
          <h3>{{ preset?.name || form.name || t('providerCustom') }}</h3>
          <p v-if="preset?.note" class="provider-hero-note">{{ preset.note }}</p>
          <div v-if="keysUrl || website" class="provider-links">
            <a v-if="keysUrl" :href="keysUrl" target="_blank" rel="noopener noreferrer">
              {{ t('providerGetKey') }}<ExternalLink :size="11" :stroke-width="2" aria-hidden="true" />
            </a>
            <a v-if="website" :href="website" target="_blank" rel="noopener noreferrer">
              {{ t('providerWebsite') }}<ExternalLink :size="11" :stroke-width="2" aria-hidden="true" />
            </a>
          </div>
        </div>
      </div>

      <div v-if="regionOptions.length" class="provider-field">
        <label class="settings-dialog-label">{{ t(preset?.regionLabel === 'Plan' ? 'providerPlan' : 'providerRegion') }}</label>
        <AppSelect
          block
          :model-value="region?.id ?? ''"
          :options="regionOptions"
          :aria-label="t(preset?.regionLabel === 'Plan' ? 'providerPlan' : 'providerRegion')"
          @update:model-value="changeConnection($event, form.protocol)"
        />
      </div>

      <div v-if="protocols.length > 1" class="provider-field">
        <span class="settings-dialog-label">{{ t('providerProtocol') }}</span>
        <div class="protocol-segment" role="radiogroup" :aria-label="t('providerProtocol')">
          <button
            v-for="value in protocols"
            :key="value"
            type="button"
            role="radio"
            class="protocol-option"
            :class="{ active: form.protocol === value }"
            :aria-checked="form.protocol === value"
            @click="changeConnection(region?.id ?? '', value)"
          >
            <ProviderIcon v-if="!preset" :protocol="value" :size="14" />
            <span class="control-label">{{ t(providerProtocolLabels[value]) }}</span>
          </button>
        </div>
      </div>
      <div v-else class="provider-field">
        <span class="settings-dialog-label">{{ t('providerProtocol') }}</span>
        <div class="static-protocol-row">
          <span class="static-protocol-pill"><span class="control-label">{{ t(providerProtocolLabels[form.protocol]) }}</span></span>
        </div>
      </div>

      <div class="provider-field">
        <label for="provider-name" class="settings-dialog-label">{{ t('name') }}</label>
        <AppTextInput id="provider-name" v-model="form.name" />
      </div>

      <div class="provider-field">
        <label for="provider-base-url" class="settings-dialog-label">{{ t('baseUrl') }}</label>
        <AppTextInput id="provider-base-url" v-model="form.baseUrl" :placeholder="baseUrlPlaceholder" />
        <small v-if="preset?.endpointHint" class="field-hint">{{ preset.endpointHint }}</small>
      </div>

      <div class="provider-field">
        <label for="provider-api-key" class="settings-dialog-label">
          {{ t('apiKey') }}
          <span v-if="keyOptional" class="field-optional">({{ t('providerOptional') }})</span>
        </label>
        <AppPasswordInput id="provider-api-key" v-model="form.apiKey" :disabled="form.clearApiKey" autocomplete="new-password" />
        <small v-if="editingProvider?.hasApiKey" class="field-hint">{{ t('providerKeyHint') }}</small>
        <small v-else-if="preset?.keyHint" class="field-hint">{{ preset.keyHint }}</small>
        <label v-if="editingProvider?.hasApiKey && keyOptional" class="provider-checkbox">
          <input v-model="form.clearApiKey" type="checkbox" />
          <span>{{ t('clearProviderKey') }}</span>
        </label>
      </div>

      <div ref="advancedSectionRef" class="provider-advanced">
        <button type="button" class="advanced-toggle" :aria-expanded="advancedOpen" @click="toggleAdvanced">
          <SlidersHorizontal :size="14" :stroke-width="1.75" aria-hidden="true" />
          <span class="control-label">{{ t('providerAdvanced') }}</span>
          <ChevronRight :size="14" :stroke-width="1.75" class="advanced-chevron" :class="{ open: advancedOpen }" aria-hidden="true" />
        </button>

        <Transition name="sb-collapse">
          <div v-if="advancedOpen" class="sb-collapse-shell">
            <div class="sb-collapse-inner">
              <div class="provider-advanced-body">
                <div class="provider-field">
                  <div class="provider-icon-controls">
                    <button type="button" class="secondary-btn" :aria-expanded="iconPickerOpen" @click="toggleIconPicker">
                      <ProviderIcon :icon="form.icon" :protocol="form.protocol" :size="15" />
                      <span class="control-label">{{ t('providerChangeIcon') }}</span>
                    </button>
                    <button v-if="form.icon !== (preset?.icon ?? '')" type="button" class="ghost-btn" @click="form.icon = preset?.icon ?? ''">
                      <RotateCcw :size="13" :stroke-width="1.75" aria-hidden="true" />
                      <span class="control-label">{{ t('providerResetIcon') }}</span>
                    </button>
                  </div>
                  <Transition name="sb-collapse">
                    <div v-if="iconPickerOpen" class="sb-collapse-shell">
                      <div class="sb-collapse-inner">
                        <div ref="iconPickerRef" class="icon-picker-panel">
                          <AppTextInput v-model="iconQuery" type="search" :placeholder="t('providerSearchIcons')" :aria-label="t('providerSearchIcons')" />
                          <div class="provider-icon-grid">
                            <button
                              v-for="icon in icons"
                              :key="icon"
                              type="button"
                              class="icon-grid-item"
                              v-tooltip="icon"
                              :aria-label="icon"
                              :aria-pressed="form.icon === icon"
                              @click="form.icon = icon"
                            >
                              <ProviderIcon :icon="icon" :size="19" />
                            </button>
                          </div>
                          <p v-if="!icons.length && !catalogFailed" class="provider-status">{{ t(catalogLoading ? 'loading' : 'providerNoMatches') }}</p>
                          <button v-if="catalogFailed" type="button" class="secondary-btn" @click="loadCatalog"><span class="control-label">{{ t('providerRetryCatalog') }}</span></button>
                        </div>
                      </div>
                    </div>
                  </Transition>
                </div>

                <div v-if="showAnthropicAuth" class="provider-field">
                  <label class="settings-dialog-label">{{ t('providerAuthHeader') }}</label>
                  <AppSelect
                    block
                    v-model="form.authHeader"
                    :options="authHeaderOptions"
                    :aria-label="t('providerAuthHeader')"
                  />
                </div>

                <div class="provider-field">
                  <div class="provider-header-actions">
                    <span class="settings-dialog-label">{{ t('providerHeaders') }}</span>
                    <button type="button" class="secondary-btn secondary-btn--compact" @click="addHeader()">
                      <Plus :size="13" :stroke-width="1.85" aria-hidden="true" />
                      <span class="control-label">{{ t('providerAddHeader') }}</span>
                    </button>
                  </div>
                  <div v-if="preset?.headerHints?.length" class="hint-chips">
                    <button v-for="hint in preset.headerHints" :key="hint" type="button" class="hint-chip" :disabled="headerAdded(hint)" @click="addHeader(hint)">
                      <Plus :size="11" :stroke-width="2" aria-hidden="true" /><span class="control-label">{{ hint }}</span>
                    </button>
                  </div>
                  <div v-for="(row, index) in headerRows" :key="row.id" class="provider-header-row">
                    <AppTextInput v-model="row.name" :placeholder="t('providerHeaderName')" :aria-label="t('providerHeaderName')" @update:model-value="headerError = false" />
                    <AppPasswordInput v-model="row.value" :placeholder="t('providerHeaderValue')" :aria-label="t('providerHeaderValue')" autocomplete="new-password" />
                    <button type="button" class="header-delete-btn" :aria-label="t('delete')" @click="headerRows.splice(index, 1); headerError = false">
                      <Trash2 :size="15" :stroke-width="1.75" aria-hidden="true" />
                    </button>
                  </div>
                  <p v-if="headerError" class="provider-inline-error" role="alert">{{ t('providerDuplicateHeader') }}</p>
                </div>
              </div>
            </div>
          </div>
        </Transition>
      </div>
    </form>

    <div v-else class="provider-models-step">
      <div v-if="createdProvider" class="provider-models-hero">
        <span class="settings-icon-tile provider-models-logo">
          <ProviderIcon :icon="createdProvider.icon" :protocol="createdProvider.protocol" :size="20" />
        </span>
        <div class="provider-models-hero-info">
          <strong>{{ createdProvider.name }}</strong>
          <span>{{ createdProvider.baseUrl }}</span>
        </div>
        <button
          type="button"
          class="secondary-btn secondary-btn--compact"
          :disabled="discoveringModels"
          @click="discoverCreatedProviderModels(createdProvider.id)"
        >
          <RefreshCw :size="13" :class="{ 'animate-spin-icon': discoveringModels }" aria-hidden="true" />
          <span class="control-label">{{ t('providerModelsRetryDiscover') }}</span>
        </button>
      </div>

      <div class="provider-models-toolbar">
        <div class="picker-search">
          <Search :size="14" :stroke-width="1.75" aria-hidden="true" />
          <input
            v-model="modelSearch"
            type="search"
            :placeholder="t('filterModels')"
            :aria-label="t('filterModels')"
          />
        </div>
        <button
          type="button"
          class="secondary-btn secondary-btn--compact"
          :disabled="!visibleDiscoveredModels.length"
          @click="selectAllVisibleModels"
        >
          <span class="control-label">{{ t('providerSelectAll') }}</span>
        </button>
        <button
          type="button"
          class="secondary-btn secondary-btn--compact"
          :disabled="!visibleDiscoveredModels.length"
          @click="invertVisibleModelSelection"
        >
          <span class="control-label">{{ t('providerInvertSelection') }}</span>
        </button>
      </div>

      <p v-if="discoveredModels.length > 0" class="provider-models-hint">
        {{ totalSelectedCount === 0 ? t('providerModelsDefaultAllHint', { count: discoveredModels.length }) : t('providerModelsSelectedCount', { count: totalSelectedCount }) }}
      </p>

      <div class="provider-models-list sb-scrollbar">
        <p v-if="discoveringModels" class="provider-status" role="status">
          <LoadingSpinner size-class="w-4 h-4" />{{ t('loading') }}
        </p>
        <p v-else-if="discoverModelsError" class="provider-inline-error" role="alert">
          {{ discoverModelsError }}
        </p>
        <p v-else-if="!discoveredModels.length" class="provider-models-empty">
          {{ t('providerNoDiscoveredModels') }}
        </p>
        <p v-else-if="!visibleDiscoveredModels.length" class="provider-models-empty">
          {{ t('providerNoMatches') }}
        </p>
        <label
          v-for="item in visibleDiscoveredModels"
          :key="item.id"
          class="provider-model-option"
          :class="{ selected: selectedModelIds.includes(item.id) }"
        >
          <input
            type="checkbox"
            :checked="selectedModelIds.includes(item.id)"
            @change="toggleModelSelection(item.id)"
          />
          <span class="provider-model-info">
            <strong>{{ item.name || item.id }}</strong>
            <span v-if="item.name && item.name !== item.id" class="provider-model-id">{{ item.id }}</span>
          </span>
        </label>
      </div>

      <div class="provider-manual-models">
        <span class="settings-dialog-label">{{ t('providerManualModelTitle') }}</span>
        <div class="provider-manual-row">
          <AppTextInput
            v-model="manualModelId"
            :placeholder="t('providerManualModelIdPlaceholder')"
            :aria-label="t('modelId')"
            @keydown.enter.prevent="addManualModel"
          />
          <AppTextInput
            v-model="manualModelName"
            :placeholder="t('providerManualModelNamePlaceholder')"
            :aria-label="t('name')"
            @keydown.enter.prevent="addManualModel"
          />
          <button
            type="button"
            class="secondary-btn"
            :disabled="!manualModelId.trim()"
            @click="addManualModel"
          >
            <Plus :size="14" :stroke-width="1.85" aria-hidden="true" />
            <span class="control-label">{{ t('providerManualModelAdd') }}</span>
          </button>
        </div>
        <div v-if="manualModels.length" class="provider-manual-chips" :aria-label="t('providerManualModelList')">
          <span v-for="item in manualModels" :key="item.id" class="provider-manual-chip">
            <span>{{ item.name === item.id ? item.id : `${item.name} (${item.id})` }}</span>
            <button type="button" :aria-label="t('delete')" @click="removeManualModel(item.id)">
              <X :size="12" aria-hidden="true" />
            </button>
          </span>
        </div>
      </div>
    </div>
  </AppDialog>
</template>

<style scoped>
.provider-picker { display: flex; flex-direction: column; gap: 14px; }
.picker-sticky {
  position: sticky;
  top: -16px;
  z-index: 2;
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin: -16px -20px 0;
  padding: 16px 20px 12px;
  background: var(--bg-elevated);
  border-bottom: 1px solid var(--border-subtle);
}
.picker-toolbar { display: flex; align-items: center; gap: 8px; }
.picker-search {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 220px;
  height: 38px;
  padding: 0 12px;
  border-radius: 10px;
  border: 1px solid var(--input-border);
  background: var(--input-bg);
  color: var(--text-muted);
  transition: border-color 150ms ease, box-shadow 150ms ease;
}
.picker-search:focus-within {
  border-color: var(--sb-brand);
  box-shadow: var(--focus-ring-shadow);
  color: var(--text-secondary);
}
.picker-search input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--text-primary);
  font-size: 13px;
}
.picker-search input::placeholder { color: var(--text-muted); }

.custom-provider-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 38px;
  padding: 0 13px;
  flex-shrink: 0;
  border-radius: 10px;
  border: 1px solid var(--border-default);
  background: var(--bg-subtle);
  color: var(--text-primary);
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 150ms ease, background 150ms ease, color 150ms ease;
}
.custom-provider-btn:hover {
  border-color: var(--sb-brand);
  background: var(--primary-alpha-08);
  color: var(--sb-brand);
}
.custom-provider-btn:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }

.picker-tabs {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  align-self: flex-start;
  padding: 3px;
  border-radius: 10px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
}
.picker-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 5px 11px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background 140ms ease, color 140ms ease, box-shadow 140ms ease;
}
.picker-tab:hover:not(.active) { color: var(--text-primary); }
.picker-tab.active {
  background: var(--card-bg);
  color: var(--text-primary);
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.06);
}
.picker-tab:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 1px; }

.preset-groups { display: flex; flex-direction: column; gap: 16px; }
.preset-group { display: flex; flex-direction: column; gap: 8px; }
.preset-group-head { display: flex; align-items: center; gap: 6px; padding: 0 2px; }
.preset-group-head h3 { margin: 0; color: var(--text-secondary); font-size: 12px; font-weight: 600; }
.preset-group-head span {
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--bg-subtle);
  color: var(--text-muted);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}
.preset-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
.preset-card {
  display: flex;
  align-items: center;
  min-width: 0;
  min-height: 58px;
  gap: 11px;
  padding: 10px 12px;
  border: 0;
  border-radius: 11px;
  background: var(--card-bg);
  box-shadow: inset 0 0 0 1px var(--card-border);
  text-align: left;
  cursor: pointer;
  color: var(--text-primary);
  transition: background 140ms ease, box-shadow 140ms ease;
}
.preset-card:hover {
  background: var(--primary-alpha-05);
  box-shadow: inset 0 0 0 1px var(--sb-brand);
}
.preset-card:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }
.preset-logo { width: 36px; height: 36px; border-radius: 9px; flex: none; color: var(--text-primary); }
.preset-card-text { display: flex; flex-direction: column; min-width: 0; gap: 2px; }
.preset-card-text > strong {
  font-size: 13px;
  font-weight: 600;
  line-height: 18px;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.preset-card-text > span {
  font-size: 11px;
  line-height: 16px;
  color: var(--text-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.provider-connection { display: flex; flex-direction: column; gap: 14px; }
.provider-nav { display: flex; align-items: center; margin-top: -4px; }
.provider-back-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 5px 10px 5px 6px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  line-height: 18px;
  cursor: pointer;
  transition: background 140ms ease, color 140ms ease;
}
.provider-back-btn:hover { background: var(--bg-hover); color: var(--text-primary); }
.provider-back-btn:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }

.provider-hero {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
}
.provider-hero-logo { width: 42px; height: 42px; border-radius: 10px; color: var(--text-primary); }
.provider-hero-info { display: flex; flex-direction: column; gap: 3px; min-width: 0; flex: 1; }
.provider-hero-info h3 { margin: 0; color: var(--text-primary); font-size: 15px; font-weight: 650; line-height: 20px; overflow-wrap: anywhere; }
.provider-hero-note { margin: 0; color: var(--text-muted); font-size: 12px; line-height: 16px; }
.provider-links { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; margin-top: 2px; }
.provider-links a {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--sb-brand);
  font-size: 12px;
  font-weight: 500;
  text-decoration: none;
}
.provider-links a:hover { text-decoration: underline; }

.provider-field { display: flex; flex-direction: column; min-width: 0; gap: 6px; }
.field-optional { color: var(--text-muted); font-weight: 400; margin-left: 4px; }
.field-hint { color: var(--text-muted); font-size: 12px; line-height: 1.5; }

.protocol-segment {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  padding: 3px;
  border-radius: 10px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
}
.protocol-option {
  flex: 1 1 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-height: 32px;
  padding: 5px 10px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: background 140ms ease, color 140ms ease, box-shadow 140ms ease;
}
.protocol-option:hover:not(.active) { color: var(--text-primary); }
.protocol-option.active {
  background: var(--card-bg);
  color: var(--text-primary);
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.06);
}
.protocol-option:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 1px; }

.static-protocol-row { display: flex; }
.static-protocol-pill {
  display: inline-flex;
  align-items: center;
  padding: 4px 10px;
  border-radius: 7px;
  background: var(--primary-alpha-10);
  color: var(--sb-brand);
  font-size: 12px;
  font-weight: 600;
}

.provider-checkbox {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--text-secondary);
  font-size: 12px;
  cursor: pointer;
  margin-top: 2px;
}
.provider-checkbox input { accent-color: var(--sb-brand); }

.provider-advanced { border-top: 1px solid var(--border-subtle); padding-top: 10px; }
.advanced-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 8px;
  margin-left: -8px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background 140ms ease, color 140ms ease;
}
.advanced-toggle:hover { background: var(--bg-hover); color: var(--text-primary); }
.advanced-toggle:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }
.advanced-chevron { transition: transform 160ms ease; }
.advanced-chevron.open { transform: rotate(90deg); }
.provider-advanced-body { display: flex; flex-direction: column; gap: 14px; margin-top: 12px; }

.provider-icon-controls { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.secondary-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 32px;
  padding: 0 11px;
  border-radius: 8px;
  border: 1px solid var(--input-border);
  background: var(--input-bg);
  color: var(--text-primary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 140ms ease, background 140ms ease, color 140ms ease;
}
.secondary-btn--compact { height: 28px; padding: 0 9px; }
.secondary-btn:hover { border-color: var(--sb-brand); color: var(--sb-brand); background: var(--primary-alpha-05); }
.secondary-btn:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }

.ghost-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 32px;
  padding: 0 9px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-muted);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background 140ms ease, color 140ms ease;
}
.ghost-btn:hover { background: var(--bg-hover); color: var(--text-primary); }

.icon-picker-panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
}
.provider-icon-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(38px, 1fr));
  gap: 6px;
  max-height: 168px;
  overflow-y: auto;
  padding: 2px;
}
.icon-grid-item {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 36px;
  border: 0;
  border-radius: 8px;
  background: var(--card-bg);
  box-shadow: inset 0 0 0 1px var(--card-border);
  color: var(--text-primary);
  cursor: pointer;
  transition: background 140ms ease, box-shadow 140ms ease;
}
.icon-grid-item:hover { box-shadow: inset 0 0 0 1px var(--sb-brand); background: var(--primary-alpha-05); }
.icon-grid-item[aria-pressed="true"] { box-shadow: inset 0 0 0 1.5px var(--sb-brand); background: var(--primary-alpha-10); }

.provider-header-actions { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.hint-chips { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.hint-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 8px;
  border: 1px dashed var(--border-default);
  border-radius: 7px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 11px;
  font-family: var(--font-mono);
  cursor: pointer;
  transition: border-color 140ms ease, color 140ms ease, background 140ms ease;
}
.hint-chip:hover:not(:disabled) { border-color: var(--sb-brand); color: var(--sb-brand); background: var(--primary-alpha-05); }
.hint-chip:disabled { opacity: 0.45; cursor: default; }

.provider-header-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto; gap: 6px; align-items: center; }
.header-delete-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  transition: background 140ms ease, color 140ms ease;
}
.header-delete-btn:hover { background: var(--danger-alpha-10); color: var(--color-danger); }

.provider-status { display: flex; align-items: center; gap: 8px; padding: 14px 2px; color: var(--text-secondary); font-size: 13px; margin: 0; }
.provider-inline-error { margin: 0; color: var(--color-danger); font-size: 12px; }

.provider-models-step { display: flex; flex-direction: column; gap: 12px; }
.provider-models-hero {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  background: var(--bg-subtle);
}
.provider-models-logo { width: 34px; height: 34px; flex-shrink: 0; }
.provider-models-hero-info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.provider-models-hero-info strong { font-size: 13px; color: var(--text-primary); }
.provider-models-hero-info span {
  font-size: 11px;
  color: var(--text-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.provider-models-toolbar { display: flex; align-items: center; gap: 6px; }
.provider-models-toolbar .picker-search { height: 34px; }
.provider-models-hint { margin: 0; font-size: 12px; color: var(--text-secondary); }
.provider-models-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-height: 220px;
  overflow-y: auto;
  padding: 6px;
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  background: var(--bg-subtle);
}
.provider-models-empty { margin: 0; padding: 14px 8px; text-align: center; font-size: 12px; color: var(--text-muted); }
.provider-model-option {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border-radius: 7px;
  cursor: pointer;
  transition: background-color 140ms ease;
}
.provider-model-option:hover { background: var(--bg-hover); }
.provider-model-option.selected { background: var(--primary-alpha-08); }
.provider-model-option input { accent-color: var(--sb-brand); flex-shrink: 0; }
.provider-model-info {
  display: flex;
  align-items: baseline;
  gap: 6px;
  min-width: 0;
  font-size: 12.5px;
}
.provider-model-info strong {
  color: var(--text-primary);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.provider-model-id {
  color: var(--text-muted);
  font-size: 11px;
  font-family: var(--font-mono);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.provider-manual-models {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding-top: 8px;
  border-top: 1px solid var(--border-subtle);
}
.provider-manual-row {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr) auto;
  gap: 6px;
  align-items: center;
}
.provider-manual-chips { display: flex; flex-wrap: wrap; gap: 6px; }
.provider-manual-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 8px;
  border-radius: 999px;
  border: 1px solid var(--primary-alpha-25, var(--border-default));
  background: var(--primary-alpha-08);
  color: var(--text-primary);
  font-size: 12px;
}
.provider-manual-chip button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--text-muted);
  cursor: pointer;
}
.provider-manual-chip button:hover { color: var(--text-primary); }

:global(.dark) .static-protocol-pill,
:global(.dark) .provider-links a { color: var(--sb-brand-soft); }

@media (max-width: 520px) {
  .picker-toolbar { flex-wrap: wrap; }
  .custom-provider-btn { width: 100%; }
  .preset-grid { grid-template-columns: minmax(0, 1fr); }
  .provider-manual-row { grid-template-columns: minmax(0, 1fr); }
}
</style>
