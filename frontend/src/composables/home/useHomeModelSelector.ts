import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { llmAPI } from '@/api/llm'
import { acpAPI, type ACPConfig } from '@/api/acp'
import { settingAPI } from '@/api/settings'
import type { LLMConfig } from '@/types/settings'
import { buildThinkingOptions, fixedThinkingLabel, normalizeThinkingLevel, selectThinkingLevel } from '@/utils/thinkingLevels'
import { groupedModelOptions } from '@/utils/modelSelectOptions'
import { acpAgentIdFromEngine, chooseEngine, composeEngineOptions, isACPEngine, resolveSessionSwitchEngine } from '@/utils/acp'

const MODEL_STORAGE_KEY = 'slimebot:selectedModelId'
const THINKING_STORAGE_KEY = 'slimebot:thinkingLevel'
const SUBAGENT_MODEL_STORAGE_KEY = 'slimebot:subagentModelId'

export function useHomeModelSelector() {
  const { t } = useI18n()
  const modelOptions = ref<LLMConfig[]>([])
  const acpAgents = ref<ACPConfig[]>([])
  const boundAgentId = ref<string>()
  const selectedModelId = ref('')
  const lastLocalModelId = ref('')
  const preferredThinkingLevel = ref(normalizeThinkingLevel(localStorage.getItem(THINKING_STORAGE_KEY) ?? '') ?? 'off')
  const subagentModelId = ref(localStorage.getItem(SUBAGENT_MODEL_STORAGE_KEY) || '')

  const modelSelectOptions = computed(() => groupedModelOptions(modelOptions.value))
  const engineSelectOptions = computed(() => composeEngineOptions(
    modelSelectOptions.value,
    acpAgents.value,
    t('acpLocalGroup') as string,
    t('acpModelGroup') as string,
  ))
  const engineCount = computed(() => engineSelectOptions.value.length)
  const hasModel = computed(() => engineCount.value > 0)
  const enabledACPAgents = computed(() => acpAgents.value.filter(agent => agent.isEnabled))
  const selectedACPConfig = computed(() => {
    const agentId = acpAgentIdFromEngine(selectedModelId.value)
    return agentId ? acpAgents.value.find(agent => agent.id === agentId) : undefined
  })
  const externalEngine = computed(() => isACPEngine(selectedModelId.value))
  const thinkingCapability = computed(() => modelOptions.value.find(model => model.id === selectedModelId.value)?.thinking)
  const thinkingLevel = computed(() => selectThinkingLevel(preferredThinkingLevel.value, thinkingCapability.value))
  const thinkingSelectOptions = computed(() => buildThinkingOptions(thinkingCapability.value, t))
  const thinkingStatus = computed(() => fixedThinkingLabel(thinkingCapability.value, t))

  function syncModelToLocal(modelId: string) {
    if (modelId && !isACPEngine(modelId)) {
      lastLocalModelId.value = modelId
    }
    if (!modelId) {
      localStorage.removeItem(MODEL_STORAGE_KEY)
      return
    }
    localStorage.setItem(MODEL_STORAGE_KEY, modelId)
  }

  async function loadACPConfigs() {
    try {
      acpAgents.value = await acpAPI.list()
    } catch {
      // Keep the previous list so a transient settings failure does not drop the picker.
    }
  }

  function isSelectableEngine(value: string | null | undefined) {
    return !!value && engineSelectOptions.value.some(option => option.value === value)
  }

  function persistDefaultModel(modelId: string) {
    if (!modelId || isACPEngine(modelId)) return
    void settingAPI.update({ defaultModel: modelId }).catch(() => {})
  }

  async function refreshModelOptions(useRemembered = false) {
    const [latestModels, , persistedSettings] = await Promise.all([
      llmAPI.list().catch(() => modelOptions.value),
      loadACPConfigs(),
      useRemembered ? settingAPI.get().catch(() => null) : Promise.resolve(null),
    ])
    modelOptions.value = latestModels
    const localRemembered = localStorage.getItem(MODEL_STORAGE_KEY)
    const serverRemembered = persistedSettings?.defaultModel?.trim() || null
    if (useRemembered && !localStorage.getItem(THINKING_STORAGE_KEY) && persistedSettings?.thinkingLevel) {
      const normalized = normalizeThinkingLevel(persistedSettings.thinkingLevel)
      if (normalized) {
        preferredThinkingLevel.value = normalized
        localStorage.setItem(THINKING_STORAGE_KEY, normalized)
      }
    }
    const bound = boundAgentId.value && enabledACPAgents.value.some(agent => agent.id === boundAgentId.value)
      ? boundAgentId.value
      : undefined
    const next = chooseEngine(
      engineSelectOptions.value,
      isSelectableEngine(selectedModelId.value) ? selectedModelId.value : undefined,
      bound,
      useRemembered && isSelectableEngine(localRemembered) ? localRemembered : null,
      useRemembered && isSelectableEngine(serverRemembered) ? serverRemembered : null,
    )
    selectedModelId.value = next
    syncModelToLocal(next)
    if (useRemembered && persistedSettings !== null && !serverRemembered && localRemembered && next === localRemembered) {
      persistDefaultModel(next)
    }
  }

  async function onModelChange(modelId: string) {
    selectedModelId.value = modelId
    syncModelToLocal(modelId)
    persistDefaultModel(modelId)
  }

  function applySessionAgent(agentId?: string, existingSession = false) {
    boundAgentId.value = agentId
    const next = resolveSessionSwitchEngine(
      modelSelectOptions.value,
      enabledACPAgents.value,
      selectedModelId.value,
      agentId,
      existingSession,
      lastLocalModelId.value,
    )
    if (next) {
      selectedModelId.value = next
      syncModelToLocal(next)
    }
  }

  function onThinkingLevelChange(level: string) {
    preferredThinkingLevel.value = selectThinkingLevel(level, thinkingCapability.value)
    localStorage.setItem(THINKING_STORAGE_KEY, preferredThinkingLevel.value)
    void settingAPI.update({ thinkingLevel: preferredThinkingLevel.value }).catch(() => {})
  }

  const subagentModelSelectOptions = computed(() => [
    { value: '', label: t('subagentModelFollow') as string },
    ...modelSelectOptions.value,
  ])

  function onSubagentModelChange(modelId: string) {
    subagentModelId.value = modelId
    if (!modelId) {
      localStorage.removeItem(SUBAGENT_MODEL_STORAGE_KEY)
    } else {
      localStorage.setItem(SUBAGENT_MODEL_STORAGE_KEY, modelId)
    }
  }

  return {
    modelOptions,
    acpAgents,
    enabledACPAgents,
    selectedACPConfig,
    externalEngine,
    selectedModelId,
    modelSelectOptions,
    engineSelectOptions,
    engineCount,
    hasModel,
    refreshModelOptions,
    loadACPConfigs,
    onModelChange,
    applySessionAgent,
    thinkingLevel,
    thinkingSelectOptions,
    thinkingStatus,
    onThinkingLevelChange,
    subagentModelId,
    subagentModelSelectOptions,
    onSubagentModelChange,
  }
}
