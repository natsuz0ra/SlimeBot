import { computed, ref, toValue, watch, type MaybeRefOrGetter, type Ref } from 'vue'
import { settingAPI } from '@/api/settings'
import { messagePlatformAPI } from '@/api/messagePlatform'
import type { MessagePlatformConfigInput } from '@/api/messagePlatform'
import type { ApprovalMode, LLMConfig, MessagePlatformConfig, MessagePlatformSpec, MessagePlatformTestResult, ThinkingLevel } from '@/types/settings'
import { getApprovalModeOptions } from '@/utils/approvalMode'
import { createMessagePlatformThinkingOptions } from '@/utils/messagePlatformSettings'
import { fixedThinkingLabel, selectThinkingLevel } from '@/utils/thinkingLevels'
import { groupedModelOptions } from '@/utils/modelSelectOptions'
import { platformRequestError } from '@/utils/messagePlatformForm'

type ToastLike = {
  error(message: string): void
}

type Translate = (key: string) => string

export function useSettingsMessagePlatform(options: {
  active: MaybeRefOrGetter<boolean>
  messagePlatformDefaultModel: Ref<string>
  messagePlatformThinkingLevel: Ref<ThinkingLevel>
  messagePlatformApprovalMode: Ref<ApprovalMode>
  llmRows: MaybeRefOrGetter<LLMConfig[]>
  toast: ToastLike
  t: Translate
}) {
  const {
    active,
    messagePlatformDefaultModel,
    messagePlatformThinkingLevel,
    messagePlatformApprovalMode,
    llmRows,
    toast,
    t,
  } = options

  const platforms = ref<MessagePlatformConfig[]>([])
  const catalog = ref<MessagePlatformSpec[]>([])
  const catalogLoading = ref(false)
  const catalogFailed = ref(false)
  const listLoading = ref(false)
  const listFailed = ref(false)
  const mutating = ref(false)
  const dialogVisible = ref(false)
  const editingPlatform = ref<MessagePlatformConfig>()
  const tests = ref<Record<string, MessagePlatformTestResult | 'pending'>>({})
  let latestRefresh = 0
  let refreshing = false

  const messagePlatformModelOptions = computed(() => {
    const base = groupedModelOptions(toValue(llmRows))
    return [{ value: '', label: t('messagePlatformModelUnset') }, ...base]
  })
  const thinkingCapability = computed(() => toValue(llmRows).find(model => model.id === messagePlatformDefaultModel.value)?.thinking)
  const messagePlatformThinkingOptions = computed(() => createMessagePlatformThinkingOptions(t, thinkingCapability.value))
  const messagePlatformEffectiveThinkingLevel = computed(() => selectThinkingLevel(messagePlatformThinkingLevel.value, thinkingCapability.value))
  const messagePlatformThinkingStatus = computed(() => fixedThinkingLabel(thinkingCapability.value, t))
  const messagePlatformApprovalOptions = computed(() =>
    getApprovalModeOptions().map((item) => ({ value: item.value, label: t(item.labelKey) })),
  )

  async function loadCatalog() {
    if (catalogLoading.value) return
    catalogLoading.value = true
    catalogFailed.value = false
    try {
      catalog.value = await messagePlatformAPI.catalog()
    } catch {
      catalogFailed.value = true
    } finally {
      catalogLoading.value = false
    }
  }

  async function refreshPlatforms(showLoading = false) {
    const request = ++latestRefresh
    refreshing = true
    if (showLoading) listLoading.value = true
    try {
      const rows = await messagePlatformAPI.list()
      if (request !== latestRefresh) return
      platforms.value = rows
      listFailed.value = false
    } catch {
      if (request === latestRefresh) listFailed.value = true
    } finally {
      if (request === latestRefresh) {
        refreshing = false
        listLoading.value = false
      }
    }
  }

  watch(() => toValue(active), (visible, _previous, onCleanup) => {
    if (!visible) return
    if (!catalog.value.length) void loadCatalog()
    void refreshPlatforms(!platforms.value.length)
    const timer = setInterval(() => {
      if (!mutating.value && !refreshing && !document.hidden) void refreshPlatforms()
    }, 5000)
    onCleanup(() => clearInterval(timer))
  }, { immediate: true })

  function openMessagePlatformDialog(config?: MessagePlatformConfig) {
    editingPlatform.value = config
    dialogVisible.value = true
  }

  async function mutatePlatform(action: () => Promise<void>, errorKey: string) {
    if (mutating.value) return
    mutating.value = true
    try {
      await action()
      await refreshPlatforms()
    } catch (error) {
      toast.error(platformRequestError(error, t(errorKey)))
    } finally {
      mutating.value = false
    }
  }

  function saveMessagePlatformConfig(id: string | undefined, payload: MessagePlatformConfigInput & { clearSecrets: string[] }) {
    return mutatePlatform(async () => {
      if (id) {
        await messagePlatformAPI.update(id, payload)
        delete tests.value[id]
      } else {
        const created = await messagePlatformAPI.create(payload)
        platforms.value = [...platforms.value, created]
      }
      dialogVisible.value = false
    }, 'platformGateway.saveFailed')
  }

  function togglePlatform(row: MessagePlatformConfig, enabled: boolean) {
    return mutatePlatform(async () => {
      await messagePlatformAPI.update(row.id, {
        platform: row.platform,
        displayName: row.displayName,
        authConfigJson: row.authConfigJson,
        isEnabled: enabled,
      })
      platforms.value = platforms.value.map(item => item.id === row.id
        ? { ...item, isEnabled: enabled, status: undefined }
        : item)
    }, 'platformGateway.saveFailed')
  }

  function removePlatform(id: string) {
    return mutatePlatform(async () => {
      await messagePlatformAPI.remove(id)
      platforms.value = platforms.value.filter(item => item.id !== id)
      delete tests.value[id]
    }, 'platformGateway.deleteFailed')
  }

  async function testPlatform(row: MessagePlatformConfig) {
    if (tests.value[row.id] === 'pending') return
    tests.value[row.id] = 'pending'
    let result: MessagePlatformTestResult
    try {
      result = await messagePlatformAPI.test({ id: row.id, platform: row.platform })
    } catch (error) {
      result = { ok: false, message: platformRequestError(error, t('platformGateway.testFailed')), latencyMs: 0 }
    }
    if (tests.value[row.id] === 'pending') tests.value[row.id] = result
  }

  async function saveMessagePlatformDefaultModel(modelId: string) {
    messagePlatformDefaultModel.value = modelId
    const level = messagePlatformEffectiveThinkingLevel.value
    await settingAPI.update({ messagePlatformDefaultModel: modelId, messagePlatformThinkingLevel: level })
    messagePlatformThinkingLevel.value = level
  }

  async function saveMessagePlatformThinkingLevel(level: ThinkingLevel) {
    messagePlatformThinkingLevel.value = level
    await settingAPI.update({ messagePlatformThinkingLevel: level })
  }

  async function saveMessagePlatformApprovalMode(mode: ApprovalMode) {
    messagePlatformApprovalMode.value = mode
    await settingAPI.update({ messagePlatformApprovalMode: mode })
  }

  return {
    platforms,
    catalog,
    catalogLoading,
    catalogFailed,
    listLoading,
    listFailed,
    mutating,
    dialogVisible,
    editingPlatform,
    tests,
    loadCatalog,
    refreshPlatforms,
    messagePlatformModelOptions,
    messagePlatformThinkingOptions,
    messagePlatformEffectiveThinkingLevel,
    messagePlatformThinkingStatus,
    messagePlatformApprovalOptions,
    openMessagePlatformDialog,
    saveMessagePlatformConfig,
    togglePlatform,
    removePlatform,
    testPlatform,
    saveMessagePlatformDefaultModel,
    saveMessagePlatformThinkingLevel,
    saveMessagePlatformApprovalMode,
  }
}
