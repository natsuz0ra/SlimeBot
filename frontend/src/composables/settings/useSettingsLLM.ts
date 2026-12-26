import { computed, ref, type Ref } from 'vue'
import { llmAPI } from '@/api/llm'
import type { DiscoveredModel, LLMConfig, LLMProvider, ProviderForm } from '@/types/settings'
import { createProviderForm } from '@/utils/providerPresets'
import { CONTEXT_SIZE_DEFAULT, clampContextSize, formatContextSize } from '@/utils/contextSize'

type ToastLike = { error(message: string): void }
type Translate = (key: string) => string

function emptyModelForm(providerId = '') {
  return { providerId, name: '', model: '', contextSize: 0, contextSizeSource: 'auto' as 'auto' | 'detected' | 'fallback' | 'manual', supportsVision: true }
}

function errorMessage(error: unknown, fallback: string) {
  const response = error as { response?: { data?: { error?: string } }; message?: string }
  return response.response?.data?.error || response.message || fallback
}

export function useSettingsLLM(options: {
  llmList: Ref<LLMConfig[]>
  providerList: Ref<LLMProvider[]>
  providerDialogVisible: Ref<boolean>
  modelDialogVisible: Ref<boolean>
  llmSubmitting: Ref<boolean>
  providerSubmitting: Ref<boolean>
  toast: ToastLike
  t: Translate
  onChanged?: () => void
}) {
  const { llmList, providerList, providerDialogVisible, modelDialogVisible, llmSubmitting, providerSubmitting, toast, t, onChanged } = options
  const providerForm = ref<ProviderForm>(createProviderForm())
  const providerEditingId = ref('')
  const modelForm = ref(emptyModelForm())
  const modelEditingId = ref('')
  const modelEditingOriginalModel = ref('')
  const discoveryProviderId = ref('')
  const discoveredModels = ref<DiscoveredModel[]>([])
  const discovering = ref(false)
  const discoverySaving = ref(false)
  const discoveryQuery = ref('')
  const selectedModelIds = ref<string[]>([])
  let discoveryRequest = 0
  const llmRows = computed(() => llmList.value || [])
  const providerRows = computed(() => providerList.value || [])
  const modelDialogTitleKey = computed(() => modelEditingId.value ? 'editModel' : 'addModel')
  const contextSizeDisplay = computed(() => modelForm.value.contextSize > 0 ? formatContextSize(modelForm.value.contextSize) : t('contextSizeAuto'))
  const contextSizeManual = computed(() => modelForm.value.contextSizeSource === 'manual')

  function setContextSizeManual(manual: boolean) {
    modelForm.value.contextSizeSource = manual ? 'manual' : 'auto'
    modelForm.value.contextSize = manual ? clampContextSize(modelForm.value.contextSize) : 0
  }
  const visibleDiscovered = computed(() => {
    const query = discoveryQuery.value.trim().toLowerCase()
    return discoveredModels.value.filter(item => !query || item.id.toLowerCase().includes(query) || item.name.toLowerCase().includes(query))
  })

  async function refresh() {
    const [providers, models] = await Promise.all([llmAPI.providers(), llmAPI.list()])
    providerList.value = providers
    llmList.value = models
  }

  function openProviderDialog() {
    providerForm.value = createProviderForm()
    providerEditingId.value = ''
    providerDialogVisible.value = true
  }

  function openProviderEditDialog(item: LLMProvider) {
    providerForm.value = {
      ...createProviderForm(), name: item.name, protocol: item.protocol, baseUrl: item.baseUrl,
      presetId: item.presetId ?? '', icon: item.icon ?? '', regionId: item.regionId ?? '',
      authHeader: item.authHeader ?? '', headers: item.headers ?? {},
    }
    providerEditingId.value = item.id
    providerDialogVisible.value = true
  }

  async function saveProvider(form: ProviderForm): Promise<LLMProvider | null> {
    if (!form.name.trim() || !form.baseUrl.trim()) {
      toast.error(t('providerFormIncomplete'))
      return null
    }
    providerSubmitting.value = true
    try {
      if (providerEditingId.value) {
        await llmAPI.updateProvider(providerEditingId.value, form)
        await refresh()
        onChanged?.()
        providerDialogVisible.value = false
        return null
      }
      const created = await llmAPI.createProvider(form)
      await refresh()
      onChanged?.()
      return created
    } catch (error) {
      toast.error(errorMessage(error, t('providerSaveFailed')))
      return null
    } finally {
      providerSubmitting.value = false
    }
  }

  async function addProviderModels(
    providerId: string,
    models: Array<{ name: string; model: string; contextSize?: number; contextSizeSource?: 'auto' | 'detected' | 'fallback' | 'manual' }>,
  ): Promise<boolean> {
    const existing = new Set(llmRows.value.filter(m => m.providerId === providerId).map(m => m.model))
    const unique: typeof models = []
    for (const item of models) {
      const modelId = item.model.trim()
      if (!modelId || existing.has(modelId)) continue
      existing.add(modelId)
      unique.push({ ...item, model: modelId, name: item.name.trim() || modelId })
    }
    if (unique.length === 0) {
      providerDialogVisible.value = false
      return true
    }
    providerSubmitting.value = true
    try {
      for (const item of unique) {
        await llmAPI.create({
          providerId,
          name: item.name,
          model: item.model,
          contextSize: item.contextSize || 0,
          contextSizeSource: item.contextSizeSource ?? (item.contextSize ? 'detected' : 'auto'),
          supportsVision: true,
        })
      }
      await refresh()
      onChanged?.()
      providerDialogVisible.value = false
      return true
    } catch (error) {
      await refresh()
      toast.error(errorMessage(error, t('modelSaveFailed')))
      return false
    } finally {
      providerSubmitting.value = false
    }
  }

  async function deleteProvider(id: string) {
    await llmAPI.removeProvider(id)
    if (discoveryProviderId.value === id) discoveryProviderId.value = ''
    await refresh()
    onChanged?.()
  }

  function openModelDialog(providerId: string) {
    modelForm.value = emptyModelForm(providerId)
    modelEditingId.value = ''
    modelEditingOriginalModel.value = ''
    modelDialogVisible.value = true
  }

  function openModelEditDialog(item: LLMConfig) {
    modelForm.value = { providerId: item.providerId, name: item.name, model: item.model, contextSize: item.contextSize || CONTEXT_SIZE_DEFAULT, contextSizeSource: item.contextSizeSource || 'manual', supportsVision: item.supportsVision !== false }
    modelEditingId.value = item.id
    modelEditingOriginalModel.value = item.model
    modelDialogVisible.value = true
  }

  async function saveModel() {
    if (!modelForm.value.name.trim() || !modelForm.value.model.trim()) {
      toast.error(t('llmFormIncomplete'))
      return
    }
    llmSubmitting.value = true
    try {
      const changedModel = modelEditingId.value && modelEditingOriginalModel.value !== modelForm.value.model.trim()
      const source = modelForm.value.contextSizeSource
      const payload = {
        ...modelForm.value,
        contextSize: source === 'manual' ? clampContextSize(modelForm.value.contextSize) : source === 'detected' && !changedModel ? modelForm.value.contextSize : 0,
        contextSizeSource: source === 'manual' ? 'manual' as const : source === 'detected' && !changedModel ? 'detected' as const : 'auto' as const,
      }
      if (modelEditingId.value) await llmAPI.update(modelEditingId.value, payload)
      else await llmAPI.create(payload)
      await refresh()
      onChanged?.()
      modelDialogVisible.value = false
    } catch (error) {
      toast.error(errorMessage(error, t('modelSaveFailed')))
    } finally {
      llmSubmitting.value = false
    }
  }

  async function deleteModel(id: string) {
    await llmAPI.remove(id)
    await refresh()
    onChanged?.()
  }

  async function discover(providerId: string) {
    const request = ++discoveryRequest
    discoveryProviderId.value = providerId
    discoveredModels.value = []
    discoveryQuery.value = ''
    selectedModelIds.value = []
    discovering.value = true
    try {
      const found = await llmAPI.discover(providerId)
      if (request === discoveryRequest) discoveredModels.value = found
    } catch (error) {
      if (request === discoveryRequest) toast.error(errorMessage(error, t('modelDiscoverFailed')))
    } finally {
      if (request === discoveryRequest) discovering.value = false
    }
  }

  function closeDiscovery() {
    discoveryRequest++
    discoveryProviderId.value = ''
    discovering.value = false
  }

  async function addDiscovered() {
    const existing = new Set(llmRows.value.filter(m => m.providerId === discoveryProviderId.value).map(m => m.model))
    const selected = discoveredModels.value.filter(m => selectedModelIds.value.includes(m.id) && !existing.has(m.id))
    if (selected.length === 0) return
    discoverySaving.value = true
    try {
      for (const item of selected) {
        await llmAPI.create({ providerId: discoveryProviderId.value, name: item.name, model: item.id, contextSize: item.contextSize || 0, contextSizeSource: item.contextSize ? 'detected' : 'fallback', supportsVision: true })
      }
      selectedModelIds.value = []
      await refresh()
      onChanged?.()
    } catch (error) {
      await refresh()
      toast.error(errorMessage(error, t('modelSaveFailed')))
    } finally {
      discoverySaving.value = false
    }
  }

  return {
    llmRows, providerRows, providerForm, providerEditingId, modelForm, modelDialogTitleKey,
    contextSizeDisplay, contextSizeManual, setContextSizeManual, discoveryProviderId, discoveredModels, visibleDiscovered,
    discovering, discoverySaving, discoveryQuery, selectedModelIds,
    openProviderDialog, openProviderEditDialog, saveProvider, addProviderModels, deleteProvider,
    openModelDialog, openModelEditDialog, saveModel, deleteModel,
    discover, closeDiscovery, addDiscovered,
  }
}
