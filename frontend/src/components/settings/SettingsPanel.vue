<script setup lang="ts">
import { computed, onMounted, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Archive, ChartNoAxesColumn, CircleArrowDown, FileText, Info, Keyboard, MessageSquareText, Mic, Monitor, Notebook, Plug, Puzzle, Server, Shield, SlidersHorizontal, Terminal, type LucideIcon } from 'lucide-vue-next'
import CodeMirror from 'vue-codemirror6'

import AppDialog from '@/components/ui/AppDialog.vue'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import AppPasswordInput from '@/components/ui/AppPasswordInput.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import ToggleSwitch from '@/components/ui/ToggleSwitch.vue'
import TruncationTooltip from '@/components/ui/TruncationTooltip.vue'
import SettingsBasicTab from '@/components/settings/SettingsBasicTab.vue'
import SettingsShortcutsTab from '@/components/settings/SettingsShortcutsTab.vue'
import SettingsVoiceSection from '@/components/settings/SettingsVoiceSection.vue'
import ProviderPresetDialog from '@/components/settings/ProviderPresetDialog.vue'
import SettingsLLMTab from '@/components/settings/SettingsLLMTab.vue'
import SettingsMCPTab from '@/components/settings/SettingsMCPTab.vue'
import SettingsACPTab from '@/components/settings/SettingsACPTab.vue'
import SettingsComputerUseTab from '@/components/settings/SettingsComputerUseTab.vue'
import SettingsSkillsTab from '@/components/settings/SettingsSkillsTab.vue'
import SettingsAgentsTab from '@/components/settings/SettingsAgentsTab.vue'
import SettingsArchivedChatsTab from '@/components/settings/SettingsArchivedChatsTab.vue'
import SettingsMemoryTab from '@/components/settings/SettingsMemoryTab.vue'
import SettingsPrivacyTab from '@/components/settings/SettingsPrivacyTab.vue'
import SettingsUsageTab from '@/components/settings/SettingsUsageTab.vue'
import SettingsPlatformTab from '@/components/settings/SettingsPlatformTab.vue'
import PlatformConfigDialog from '@/components/settings/PlatformConfigDialog.vue'
import SettingsUpdateTab from '@/components/settings/SettingsUpdateTab.vue'
import SettingsAboutTab from '@/components/settings/SettingsAboutTab.vue'
import { llmAPI } from '@/api/llm'
import { settingAPI } from '@/api/settings'
import { memoryAPI } from '@/api/memory'
import { agentsInstructionsAPI } from '@/api/agentsInstructions'
import { skillsAPI } from '@/api/skills'
import type { AppSettings, ApprovalAllowRule, ApprovalMode, LLMConfig, LLMProvider, MCPConfig, MemorySnapshot, MemoryTarget, ProxyTestResult, SandboxMode, SettingsTabKey, SkillItem, ThinkingLevel } from '@/types/settings'
import { useToast } from '@/composables/useToast'
import { useSettingsLLM } from '@/composables/settings/useSettingsLLM'
import { useSettingsMCP } from '@/composables/settings/useSettingsMCP'
import { useSettingsSkills } from '@/composables/settings/useSettingsSkills'
import { sortSkillRows } from '@/utils/skills'
import { useSettingsMessagePlatform } from '@/composables/settings/useSettingsMessagePlatform'
import { useSettingsConfirmDialog } from '@/composables/settings/useSettingsConfirmDialog'
import { useSettingsWebSearch } from '@/composables/settings/useSettingsWebSearch'
import { useLanguagePreference, type LanguageCode } from '@/composables/useLanguagePreference'
import { createWebSandboxModeOptions, toWebSandboxMode } from '@/utils/sandboxSettings'
import type { UpdateCheckResult } from '@/types/update'

const emit = defineEmits<{
  llmChanged: []
  openSession: [sessionId: string]
}>()

const props = defineProps<{
  hasUpdateNotice: boolean
  markUpdateNoticeRead: () => void
  setUpdateCheckResult: (result: UpdateCheckResult) => void
  initialTab?: SettingsTabKey
  focusedSkillId?: string
  workingDirectory?: string
}>()

const { t } = useI18n()
const toast = useToast()
const { language, languageSelectOptions, savingLanguage, loadLanguage, changeLanguage } = useLanguagePreference()

type SettingsItem = { key: SettingsTabKey; labelKey: string; icon: LucideIcon }
const settingsGroups: { labelKey: string; items: SettingsItem[] }[] = [
  { labelKey: 'settingsGroupPreferences', items: [
    { key: 'basic', labelKey: 'basicSettings', icon: SlidersHorizontal },
    { key: 'shortcuts', labelKey: 'shortcutsSettings', icon: Keyboard },
    { key: 'voice', labelKey: 'voiceSetting', icon: Mic },
  ] },
  { labelKey: 'settingsGroupTools', items: [
    { key: 'llm', labelKey: 'llmSettings', icon: Server },
    { key: 'skills', labelKey: 'skillsSettings', icon: Puzzle },
    { key: 'agents', labelKey: 'agentsSettings', icon: FileText },
    { key: 'computer', labelKey: 'computerUse.title', icon: Monitor },
  ] },
  { labelKey: 'settingsGroupConnections', items: [
    { key: 'mcp', labelKey: 'mcpSettings', icon: Plug },
    { key: 'acp', labelKey: 'acpSettings', icon: Terminal },
    { key: 'platform', labelKey: 'messagePlatformSettings', icon: MessageSquareText },
  ] },
  { labelKey: 'settingsGroupData', items: [
    { key: 'archived', labelKey: 'archivedChatsSettings', icon: Archive },
    { key: 'memory', labelKey: 'memorySettings', icon: Notebook },
    { key: 'privacy', labelKey: 'privacySettings', icon: Shield },
    { key: 'usage', labelKey: 'usageSettings', icon: ChartNoAxesColumn },
  ] },
  { labelKey: 'settingsGroupMaintenance', items: [
    { key: 'update', labelKey: 'updateSettings', icon: CircleArrowDown },
    { key: 'about', labelKey: 'aboutSettings', icon: Info },
  ] },
]
const settingsTabs = settingsGroups.flatMap(group => group.items)

const tab = ref<SettingsTabKey>(props.initialTab || 'basic')
watch(() => props.initialTab, (nextInitial) => {
  if (nextInitial) tab.value = nextInitial
})
const tabTitle = computed(() => t(settingsTabs.find(item => item.key === tab.value)!.labelKey))
const tabTitleId = useId()
const modelVisionLabelId = useId()
const settingsContent = ref<HTMLElement | null>(null)
const hasUpdateNotice = computed(() => props.hasUpdateNotice)
const llmList = ref<LLMConfig[]>([])
const providerList = ref<LLMProvider[]>([])
const mcpList = ref<MCPConfig[]>([])
const skillsList = ref<SkillItem[]>([])
const loading = ref(false)
const llmDialogVisible = ref(false)
const providerDialogVisible = ref(false)
const mcpDialogVisible = ref(false)
const llmSubmitting = ref(false)
const providerSubmitting = ref(false)
const confirmDeleteDescription = ref('confirmDeleteItem')
const mcpSubmitting = ref(false)
const skillsUploading = ref(false)
const skillsDropActive = ref(false)
const agentsInstructionsContent = ref('')
const agentsInstructionsPath = ref('')
const agentsInstructionsSaving = ref(false)
const sandboxMode = ref<SandboxMode>('workspace-write')
const sandboxNetworkEnabled = ref(true)
const approvalAllowRules = ref<ApprovalAllowRule[]>([])
const proxyUrl = ref('')
const savedProxyUrl = ref('')
const savingProxy = ref(false)
const testingProxy = ref(false)
const proxyTestResult = ref<ProxyTestResult | null>(null)
const proxyTestError = ref('')
watch(proxyUrl, () => {
  proxyTestResult.value = null
  proxyTestError.value = ''
})
const skillsFileInputRef = ref<HTMLInputElement | null>(null)
const messagePlatformDefaultModel = ref('')
watch(llmList, (models) => {
  if (messagePlatformDefaultModel.value && !models.some((model) => model.id === messagePlatformDefaultModel.value)) {
    messagePlatformDefaultModel.value = ''
  }
})
const messagePlatformThinkingLevel = ref<ThinkingLevel>('off')
const messagePlatformApprovalMode = ref<ApprovalMode>('standard')
const memoryEnabled = ref(true)
const skillAutoLearning = ref(false)
const skillAutoLearningSaving = ref(false)
const memoryUserProfileEnabled = ref(true)
const memoryCharLimit = ref(2200)
const memoryUserCharLimit = ref(1375)
const memoryNudgeInterval = ref(10)
const memorySnapshot = ref<MemorySnapshot | null>(null)
const sandboxModeOptions = computed(() => createWebSandboxModeOptions((key) => t(key)))
const { confirmDialogVisible, openConfirmDialog, runConfirmDialog } = useSettingsConfirmDialog()
const {
  webSearchDialogVisible,
  webSearchKey,
  savingWebSearch,
  openWebSearchDialog,
  closeWebSearchDialog,
  saveWebSearch,
} = useSettingsWebSearch({ toast, t: (key) => t(key) })

const {
  providerForm,
  providerEditingId,
  modelForm,
  modelDialogTitleKey,
  contextSizeDisplay,
  contextSizeManual,
  setContextSizeManual,
  llmRows,
  providerRows,
  discoveryProviderId,
  discoveredModels,
  visibleDiscovered,
  discovering,
  discoverySaving,
  discoveryQuery,
  selectedModelIds,
  openProviderDialog,
  openProviderEditDialog,
  saveProvider,
  deleteProvider: removeProvider,
  openModelDialog,
  openModelEditDialog,
  saveModel,
  deleteModel: removeLLM,
  discover,
  closeDiscovery,
  addDiscovered,
} = useSettingsLLM({
  llmList,
  providerList,
  providerDialogVisible,
  modelDialogVisible: llmDialogVisible,
  llmSubmitting,
  providerSubmitting,
  toast,
  t: (key) => t(key),
  onChanged: () => emit('llmChanged'),
})

const {
  mcpForm,
  mcpRows,
  mcpDialogTitle,
  mcpTemplateType,
  expandedMCPToolsID,
  mcpToolLoading,
  mcpToolResponses,
  mcpToolQueries,
  mcpEditorExtensions,
  applyTemplate,
  openMCPDialog,
  openMCPEditDialog,
  saveMCP,
  updateMCP,
  deleteMCP: removeMCP,
  mcpPreview,
  loadMCPTools,
  toggleMCPTools,
  setMCPToolsQuery,
  visibleMCPTools,
} = useSettingsMCP({
  mcpList,
  active: computed(() => tab.value === 'mcp'),
  mcpDialogVisible,
  mcpSubmitting,
  toast,
  t: (key) => t(key),
})

const skillsRows = computed(() => sortSkillRows(skillsList.value || []))

const skillsActions = useSettingsSkills({
  skillsList,
  skillsUploading,
  skillsDropActive,
  skillsFileInputRef,
  toast,
  t: (key) => t(key),
})

const {
  openSkillsPicker,
  onSkillsInputChange,
  onSkillsDrop,
  onSkillsDragOver,
  onSkillsDragLeave,
  deleteSkill: removeSkill,
  setSkillEnabled,
} = skillsActions

const {
  platforms,
  catalog: platformCatalog,
  catalogLoading: platformCatalogLoading,
  catalogFailed: platformCatalogFailed,
  listLoading: platformListLoading,
  listFailed: platformListFailed,
  mutating: platformMutating,
  dialogVisible: messagePlatformDialogVisible,
  editingPlatform,
  tests: platformTests,
  loadCatalog: loadPlatformCatalog,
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
} = useSettingsMessagePlatform({
  active: () => tab.value === 'platform',
  messagePlatformDefaultModel,
  messagePlatformThinkingLevel,
  messagePlatformApprovalMode,
  llmRows,
  toast,
  t: (key) => t(key),
})

async function loadData() {
  loading.value = true
  try {
    await loadLanguage({ allowRemote: true })
    const appSettings: AppSettings = await settingAPI.get()
    messagePlatformDefaultModel.value = appSettings.messagePlatformDefaultModel || ''
    messagePlatformThinkingLevel.value = appSettings.messagePlatformThinkingLevel || 'off'
    messagePlatformApprovalMode.value = appSettings.messagePlatformApprovalMode || 'standard'
    webSearchKey.value = appSettings.webSearchKey || ''
    proxyUrl.value = appSettings.proxyUrl || ''
    savedProxyUrl.value = proxyUrl.value
    sandboxMode.value = toWebSandboxMode(appSettings.sandboxMode || 'workspace-write')
    sandboxNetworkEnabled.value = appSettings.sandboxNetworkEnabled !== undefined ? appSettings.sandboxNetworkEnabled : true
    approvalAllowRules.value = appSettings.approvalAllowRules ?? []
    memoryEnabled.value = appSettings.memoryEnabled !== undefined ? appSettings.memoryEnabled : true
    memoryUserProfileEnabled.value = appSettings.memoryUserProfileEnabled !== undefined ? appSettings.memoryUserProfileEnabled : true
    memoryCharLimit.value = appSettings.memoryCharLimit || 2200
    memoryUserCharLimit.value = appSettings.memoryUserCharLimit || 1375
    memoryNudgeInterval.value = appSettings.memoryNudgeInterval || 10
    skillAutoLearning.value = appSettings.skillAutoLearning ?? false
    const [providers, models] = await Promise.all([llmAPI.providers(), llmAPI.list()])
    providerList.value = providers
    llmList.value = models
    if (messagePlatformDefaultModel.value && !models.some((model) => model.id === messagePlatformDefaultModel.value)) {
      messagePlatformDefaultModel.value = ''
      await settingAPI.update({ messagePlatformDefaultModel: '' })
    }
    skillsList.value = await skillsAPI.list()
    const agentsInstructions = await agentsInstructionsAPI.get()
    agentsInstructionsContent.value = agentsInstructions.content
    agentsInstructionsPath.value = agentsInstructions.path
    await loadMemorySnapshot()
  } finally {
    loading.value = false
  }
}

async function loadMemorySnapshot() {
  memorySnapshot.value = await memoryAPI.get()
}

async function updateSkillAutoLearning(enabled: boolean) {
  if (skillAutoLearningSaving.value) return
  skillAutoLearningSaving.value = true
  try {
    await settingAPI.update({ skillAutoLearning: enabled })
    skillAutoLearning.value = enabled
  } catch {
    toast.error(t('skillAutoLearningSaveFailed'))
  } finally {
    skillAutoLearningSaving.value = false
  }
}

async function onLanguageChange(nextLanguage: LanguageCode) {
  await changeLanguage(nextLanguage, { allowRemote: true, showSuccessToast: true })
}

async function onSandboxModeChange(nextMode: SandboxMode) {
  const previousMode = sandboxMode.value
  sandboxMode.value = nextMode
  try {
    await settingAPI.update({ sandboxMode: nextMode })
  } catch (err: unknown) {
    sandboxMode.value = previousMode
    const response = err as { response?: { data?: { error?: string } } }
    toast.error(response.response?.data?.error || t('sandboxSaveFailed'))
  }
}

async function onSandboxNetworkChange(enabled: boolean) {
  const previousEnabled = sandboxNetworkEnabled.value
  sandboxNetworkEnabled.value = enabled
  try {
    await settingAPI.update({ sandboxNetworkEnabled: enabled })
  } catch (err: unknown) {
    sandboxNetworkEnabled.value = previousEnabled
    const response = err as { response?: { data?: { error?: string } } }
    toast.error(response.response?.data?.error || t('sandboxSaveFailed'))
  }
}

async function saveProxy() {
  savingProxy.value = true
  try {
    const next = proxyUrl.value.trim()
    await settingAPI.update({ proxyUrl: next })
    proxyUrl.value = next
    savedProxyUrl.value = next
    toast.success(t('saveSuccess'))
  } catch (err: unknown) {
    const response = err as { response?: { status?: number; data?: { error?: string } } }
    toast.error(response.response?.status === 400 ? t('proxyInvalidAddress') : response.response?.data?.error || t('proxySaveFailed'))
  } finally {
    savingProxy.value = false
  }
}

async function testProxy() {
  if (testingProxy.value) return
  const draft = proxyUrl.value.trim()
  testingProxy.value = true
  proxyTestResult.value = null
  proxyTestError.value = ''
  try {
    const result = await settingAPI.testProxy(draft)
    if (proxyUrl.value.trim() === draft) proxyTestResult.value = result
  } catch (err: unknown) {
    if (proxyUrl.value.trim() !== draft) return
    const response = err as { response?: { status?: number } }
    proxyTestError.value = response.response?.status === 400 ? 'proxyInvalidAddress' : 'proxyTestRequestFailed'
  } finally {
    testingProxy.value = false
  }
}

async function saveMemorySetting<K extends keyof AppSettings>(key: K, value: AppSettings[K], rollback: () => void) {
  try {
    await settingAPI.update({ [key]: value } as Partial<AppSettings>)
    await loadMemorySnapshot()
  } catch (err: unknown) {
    rollback()
    const response = err as { response?: { data?: { error?: string } } }
    toast.error(response.response?.data?.error || t('memorySaveFailed'))
  }
}

function onMemoryEnabledChange(enabled: boolean) {
  const previous = memoryEnabled.value
  memoryEnabled.value = enabled
  void saveMemorySetting('memoryEnabled', enabled, () => {
    memoryEnabled.value = previous
  })
}

function onMemoryUserProfileEnabledChange(enabled: boolean) {
  const previous = memoryUserProfileEnabled.value
  memoryUserProfileEnabled.value = enabled
  void saveMemorySetting('memoryUserProfileEnabled', enabled, () => {
    memoryUserProfileEnabled.value = previous
  })
}

function onMemoryCharLimitChange(value: number) {
  const previous = memoryCharLimit.value
  memoryCharLimit.value = value
  void saveMemorySetting('memoryCharLimit', value, () => {
    memoryCharLimit.value = previous
  })
}

function onMemoryUserCharLimitChange(value: number) {
  const previous = memoryUserCharLimit.value
  memoryUserCharLimit.value = value
  void saveMemorySetting('memoryUserCharLimit', value, () => {
    memoryUserCharLimit.value = previous
  })
}

function onMemoryNudgeIntervalChange(value: number) {
  const previous = memoryNudgeInterval.value
  memoryNudgeInterval.value = value
  void saveMemorySetting('memoryNudgeInterval', value, () => {
    memoryNudgeInterval.value = previous
  })
}

function clearMemoryTarget(target: MemoryTarget | 'all') {
  openConfirmDialog(async () => {
    await memoryAPI.clear(target)
    await loadMemorySnapshot()
    toast.success(t('memoryUpdated'))
  })
}

function deleteMemoryEntry(target: MemoryTarget, index: number) {
  openConfirmDialog(async () => {
    await memoryAPI.deleteEntry(target, index)
    await loadMemorySnapshot()
    toast.success(t('memoryUpdated'))
  })
}

function deleteLLM(id: string) {
  confirmDeleteDescription.value = 'confirmDeleteItem'
  openConfirmDialog(async () => {
    await removeLLM(id)
  })
}

function deleteProvider(id: string) {
  confirmDeleteDescription.value = 'confirmDeleteProvider'
  openConfirmDialog(async () => {
    await removeProvider(id)
  })
}

function toggleDiscoveredModel(id: string) {
  selectedModelIds.value = selectedModelIds.value.includes(id)
    ? selectedModelIds.value.filter(item => item !== id)
    : [...selectedModelIds.value, id]
}

function toggleAllDiscovered(ids: string[]) {
  const selected = new Set(selectedModelIds.value)
  const allSelected = ids.every(id => selected.has(id))
  ids.forEach(id => allSelected ? selected.delete(id) : selected.add(id))
  selectedModelIds.value = [...selected]
}

function deleteMCP(id: string) {
  confirmDeleteDescription.value = 'confirmDeleteItem'
  openConfirmDialog(async () => {
    await removeMCP(id)
  })
}

function deleteSkill(id: string) {
  confirmDeleteDescription.value = 'confirmDeleteItem'
  openConfirmDialog(async () => {
    await removeSkill(id)
  })
}

function deletePlatform(id: string) {
  confirmDeleteDescription.value = 'platformGateway.deleteConfirm'
  openConfirmDialog(() => removePlatform(id))
}

function toggleSkillEnabled(id: string, enabled: boolean) {
  void setSkillEnabled(id, enabled)
}

async function onApprovalAllowRulesChange(nextRules: ApprovalAllowRule[]) {
  const previous = approvalAllowRules.value
  approvalAllowRules.value = nextRules
  try {
    await settingAPI.update({ approvalAllowRules: nextRules })
  } catch {
    approvalAllowRules.value = previous
    toast.error(t('approvalRulesSaveFailed'))
  }
}

async function saveAgentsInstructions() {
  agentsInstructionsSaving.value = true
  try {
    await agentsInstructionsAPI.update(agentsInstructionsContent.value)
    toast.success(t('agentsSaveSuccess'))
  } catch {
    toast.error(t('agentsSaveFailed'))
  } finally {
    agentsInstructionsSaving.value = false
  }
}

onMounted(loadData)

watch(tab, (nextTab) => {
  if (settingsContent.value) settingsContent.value.scrollTop = 0
  if (nextTab === 'update') {
    props.markUpdateNoticeRead()
  }
})
</script>

<template>
  <div class="h-full flex flex-col overflow-hidden settings-root">
    <div class="flex flex-1 overflow-hidden settings-body">
      <nav class="w-44 flex-shrink-0 p-2.5 flex flex-col overflow-y-auto settings-sidebar" :aria-label="t('settings')">
        <div v-for="group in settingsGroups" :key="group.labelKey" class="settings-group" role="group" :aria-label="t(group.labelKey)">
          <p class="settings-group-label" aria-hidden="true">{{ t(group.labelKey) }}</p>
          <button
            v-for="item in group.items"
            :key="item.key"
            type="button"
            class="relative w-full shrink-0 text-left px-3 rounded-lg transition-colors duration-150 cursor-pointer settings-tab flex items-center gap-2"
            :class="tab === item.key ? 'settings-tab-active' : 'settings-tab-inactive'"
            :aria-current="tab === item.key ? 'page' : undefined"
            @click="tab = item.key"
          >
            <span
              v-if="tab === item.key"
              class="absolute left-0 top-1/2 -translate-y-1/2 w-0.5 h-5 rounded-r-full"
              style="background: var(--sb-brand)"
            />
            <component :is="item.icon" :size="16" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
            <TruncationTooltip :text="t(item.labelKey)" inherit-group />
            <span v-if="item.key === 'update' && hasUpdateNotice" class="update-notice-dot" aria-hidden="true" />
          </button>
        </div>
      </nav>

      <section
        ref="settingsContent"
        class="flex-1 min-w-0 overflow-y-auto px-5 py-5 relative settings-content"
        :aria-labelledby="tab === 'voice' ? 'settings-voice-title' : tabTitleId"
      >
        <h2 v-if="tab !== 'voice' && tab !== 'archived'" :id="tabTitleId" class="settings-page-title" :class="{ 'settings-page-title--basic': tab === 'basic' }">{{ tabTitle }}</h2>
        <div v-if="loading" class="absolute inset-0 flex items-center justify-center z-10" style="background: rgba(var(--bg-main), 0.7)">
          <LoadingSpinner />
        </div>

        <SettingsBasicTab
          v-if="tab === 'basic'"
          :language="language"
          :language-select-options="languageSelectOptions"
          :saving-language="savingLanguage"
          :sandbox-mode="sandboxMode"
          :sandbox-mode-options="sandboxModeOptions"
          :sandbox-network-enabled="sandboxNetworkEnabled"
          :approval-allow-rules="approvalAllowRules"
          :proxy-url="proxyUrl"
          :proxy-dirty="proxyUrl.trim() !== savedProxyUrl"
          :proxy-enabled="Boolean(savedProxyUrl)"
          :saving-proxy="savingProxy"
          :testing-proxy="testingProxy"
          :proxy-test-result="proxyTestResult"
          :proxy-test-error="proxyTestError"
          @open-web-search="openWebSearchDialog"
          @language-change="onLanguageChange"
          @sandbox-mode-change="onSandboxModeChange"
          @sandbox-network-change="onSandboxNetworkChange"
          @approval-allow-rules-change="onApprovalAllowRulesChange"
          @proxy-url-change="proxyUrl = $event"
          @save-proxy="saveProxy"
          @test-proxy="testProxy"
        />

        <SettingsShortcutsTab v-if="tab === 'shortcuts'" />

        <SettingsVoiceSection v-if="tab === 'voice'" :working-directory="workingDirectory" />

        <SettingsLLMTab
          v-if="tab === 'llm'"
          :providers="providerRows"
          :models="llmRows"
          :discovery-provider-id="discoveryProviderId"
          :discovered-models="discoveredModels"
          :visible-discovered="visibleDiscovered"
          :discovering="discovering"
          :discovery-saving="discoverySaving"
          :discovery-query="discoveryQuery"
          :selected-model-ids="selectedModelIds"
          @add-provider="openProviderDialog"
          @edit-provider="openProviderEditDialog"
          @delete-provider="deleteProvider"
          @add-model="openModelDialog"
          @edit-model="openModelEditDialog"
          @delete-model="deleteLLM"
          @discover="discover"
          @close-discovery="closeDiscovery"
          @update-query="discoveryQuery = $event"
          @toggle-model="toggleDiscoveredModel"
          @toggle-all="toggleAllDiscovered"
          @add-selected="addDiscovered"
        />

        <SettingsMCPTab
          v-if="tab === 'mcp'"
          :mcp-rows="mcpRows"
          :mcp-preview="mcpPreview"
          :update-mcp="updateMCP"
          :expanded-mcp-tools-id="expandedMCPToolsID"
          :mcp-tool-loading="mcpToolLoading"
          :mcp-tool-responses="mcpToolResponses"
          :mcp-tool-queries="mcpToolQueries"
          :visible-mcp-tools="visibleMCPTools"
          :toggle-mcp-tools="toggleMCPTools"
          :load-mcp-tools="loadMCPTools"
          :set-mcp-tools-query="setMCPToolsQuery"
          @add="openMCPDialog"
          @edit="openMCPEditDialog"
          @delete="deleteMCP"
        />

        <SettingsACPTab v-if="tab === 'acp'" @changed="emit('llmChanged')" />
        <SettingsComputerUseTab v-if="tab === 'computer'" />

        <SettingsSkillsTab
          v-if="tab === 'skills'"
          :skills-rows="skillsRows"
          :skills-uploading="skillsUploading"
          :skills-drop-active="skillsDropActive"
          :focused-skill-id="focusedSkillId"
          :auto-learning="skillAutoLearning"
          :auto-learning-saving="skillAutoLearningSaving"
          @open-picker="openSkillsPicker"
          @drop="onSkillsDrop"
          @drag-over="onSkillsDragOver"
          @drag-leave="onSkillsDragLeave"
          @delete="deleteSkill"
          @toggle-enabled="toggleSkillEnabled"
          @update:auto-learning="updateSkillAutoLearning"
        >
          <template #file-input>
            <input
              ref="skillsFileInputRef"
              type="file"
              class="hidden"
              accept=".zip,application/zip"
              multiple
              @change="onSkillsInputChange"
            />
          </template>
        </SettingsSkillsTab>

        <SettingsAgentsTab
          v-if="tab === 'agents'"
          v-model:content="agentsInstructionsContent"
          :path="agentsInstructionsPath"
          :saving="agentsInstructionsSaving"
          @save="saveAgentsInstructions"
        />

        <SettingsArchivedChatsTab
          v-if="tab === 'archived'"
          @open-session="emit('openSession', $event)"
        />

        <SettingsMemoryTab
          v-if="tab === 'memory'"
          :memory-enabled="memoryEnabled"
          :memory-user-profile-enabled="memoryUserProfileEnabled"
          :memory-char-limit="memoryCharLimit"
          :memory-user-char-limit="memoryUserCharLimit"
          :memory-nudge-interval="memoryNudgeInterval"
          :memory-snapshot="memorySnapshot"
          @memory-enabled-change="onMemoryEnabledChange"
          @memory-user-profile-enabled-change="onMemoryUserProfileEnabledChange"
          @memory-char-limit-change="onMemoryCharLimitChange"
          @memory-user-char-limit-change="onMemoryUserCharLimitChange"
          @memory-nudge-interval-change="onMemoryNudgeIntervalChange"
          @delete-entry="deleteMemoryEntry"
          @clear-target="clearMemoryTarget"
        />

        <SettingsPlatformTab
          v-if="tab === 'platform'"
          :message-platform-default-model="messagePlatformDefaultModel"
          :message-platform-model-options="messagePlatformModelOptions"
          :message-platform-thinking-level="messagePlatformEffectiveThinkingLevel"
          :message-platform-thinking-status="messagePlatformThinkingStatus"
          :message-platform-thinking-options="messagePlatformThinkingOptions"
          :message-platform-approval-mode="messagePlatformApprovalMode"
          :message-platform-approval-options="messagePlatformApprovalOptions"
          :llm-rows-empty="llmRows.length === 0"
          :platforms="platforms"
          :catalog="platformCatalog"
          :loading="platformListLoading"
          :failed="platformListFailed"
          :mutating="platformMutating"
          :tests="platformTests"
          @update:message-platform-default-model="saveMessagePlatformDefaultModel($event)"
          @update:message-platform-thinking-level="saveMessagePlatformThinkingLevel($event)"
          @update:message-platform-approval-mode="saveMessagePlatformApprovalMode($event)"
          @add="openMessagePlatformDialog()"
          @edit="openMessagePlatformDialog"
          @toggle="togglePlatform"
          @test="testPlatform"
          @remove="deletePlatform"
          @retry="refreshPlatforms(true)"
        />

        <SettingsUpdateTab v-if="tab === 'update'" @update-check-loaded="props.setUpdateCheckResult" />

        <SettingsPrivacyTab v-if="tab === 'privacy'" />
        <SettingsUsageTab
          v-if="tab === 'usage'"
          @open-session="emit('openSession', $event)"
        />
        <SettingsAboutTab v-if="tab === 'about'" />
      </section>
    </div>
  </div>

  <ProviderPresetDialog
    v-model:visible="providerDialogVisible"
    :initial-form="providerForm"
    :editing-provider="providerRows.find(provider => provider.id === providerEditingId)"
    :saving="providerSubmitting"
    @save="saveProvider"
  />

  <AppDialog
    v-model:visible="llmDialogVisible"
    :title="t(modelDialogTitleKey)"
    :confirm-text="t('confirm')"
    :cancel-text="t('cancel')"
    :confirm-loading="llmSubmitting"
    width="440px"
    @confirm="saveModel"
  >
    <div class="flex flex-col gap-4">
      <div class="flex flex-col gap-1.5">
        <label for="llm-model-name" class="settings-dialog-label">{{ t('name') }}</label>
        <AppTextInput id="llm-model-name" v-model="modelForm.name" />
      </div>
      <div class="flex flex-col gap-1.5">
        <label for="llm-model-id" class="settings-dialog-label">{{ t('modelId') }}</label>
        <AppTextInput id="llm-model-id" v-model="modelForm.model" />
      </div>
      <div class="flex flex-col gap-2">
        <div class="flex items-center justify-between gap-3">
          <label class="settings-dialog-label">{{ t('contextSize') }}</label>
          <span class="settings-item-meta">{{ contextSizeDisplay }}</span>
        </div>
        <div class="context-size-modes" role="group" :aria-label="t('contextSize')">
          <button type="button" :class="{ active: !contextSizeManual }" @click="setContextSizeManual(false)">{{ t('contextSizeAuto') }}</button>
          <button type="button" :class="{ active: contextSizeManual }" @click="setContextSizeManual(true)">{{ t('contextSizeCustom') }}</button>
        </div>
        <div v-if="contextSizeManual" class="flex items-center gap-2">
          <input
            v-model.number="modelForm.contextSize"
            type="number"
            min="8000"
            max="1000000"
            step="1000"
            class="context-size-input"
          />
          <span class="settings-item-meta">tokens</span>
        </div>
        <span v-else class="settings-item-meta">{{ t('contextSizeAutoHint') }}</span>
      </div>
      <div class="flex items-center justify-between gap-3">
        <div class="flex flex-col gap-1">
          <label :id="modelVisionLabelId" class="settings-dialog-label">{{ t('modelVision') }}</label>
          <span class="settings-item-meta">{{ t('modelVisionHint') }}</span>
        </div>
        <ToggleSwitch v-model="modelForm.supportsVision" role="switch" :aria-checked="modelForm.supportsVision" :aria-labelledby="modelVisionLabelId" />
      </div>
    </div>
  </AppDialog>

  <AppDialog
    v-model:visible="confirmDialogVisible"
    :title="t('delete')"
    :confirm-text="t('confirm')"
    :cancel-text="t('cancel')"
    :confirm-danger="true"
    width="360px"
    @confirm="runConfirmDialog"
  >
    <p class="settings-item-sub">{{ t(confirmDeleteDescription) }}</p>
  </AppDialog>

  <AppDialog
    v-model:visible="mcpDialogVisible"
    :title="mcpDialogTitle"
    :confirm-text="t('confirm')"
    :cancel-text="t('cancel')"
    :confirm-loading="mcpSubmitting"
    width="760px"
    @confirm="saveMCP"
  >
    <div class="flex flex-col gap-4">
      <div class="flex flex-col gap-1.5">
        <label class="settings-dialog-label">{{ t('name') }}</label>
        <AppTextInput v-model="mcpForm.name" />
      </div>

      <div class="flex flex-col gap-1.5">
        <div class="flex items-center justify-between">
          <label class="settings-dialog-label">{{ t('mcpConfigJson') }}</label>
          <div class="flex items-center gap-1">
            <button
              v-for="tpl in ['stdio', 'sse', 'streamable_http'] as const"
              :key="tpl"
              type="button"
              class="px-2.5 py-1 rounded-lg transition-all duration-150 cursor-pointer settings-action-text"
              :class="mcpTemplateType === tpl ? 'tpl-btn-active' : 'tpl-btn-inactive'"
              @click="applyTemplate(tpl)"
            >
              {{ tpl }}
            </button>
          </div>
        </div>
        <div class="rounded-xl overflow-hidden" style="border: 1px solid var(--primary-alpha-20)">
          <CodeMirror
            v-model="mcpForm.config"
            class="json-codemirror mcp-codemirror"
            :extensions="mcpEditorExtensions"
            :indent-with-tab="true"
            :tab-size="2"
            :style="{ height: '300px' }"
          />
        </div>
      </div>
    </div>
  </AppDialog>

  <AppDialog
    v-model:visible="webSearchDialogVisible"
    :title="t('webSearchSetting')"
    :confirm-text="t('confirm')"
    :cancel-text="t('cancel')"
    :confirm-loading="savingWebSearch"
    width="420px"
    @confirm="saveWebSearch"
    @cancel="closeWebSearchDialog"
  >
    <div class="flex flex-col gap-1.5">
      <label for="settings-web-search-key" class="settings-dialog-label">{{ t('apiKey') }}</label>
      <AppPasswordInput
        id="settings-web-search-key"
        v-model="webSearchKey"
        placeholder="tvly-..."
        aria-describedby="settings-web-search-key-hint"
      />
      <p id="settings-web-search-key-hint" class="settings-item-sub">{{ t('webSearchApiKeyHint') }}</p>
    </div>
  </AppDialog>

  <PlatformConfigDialog
    v-model:visible="messagePlatformDialogVisible"
    :catalog="platformCatalog"
    :configs="platforms"
    :editing="editingPlatform"
    :catalog-loading="platformCatalogLoading"
    :catalog-failed="platformCatalogFailed"
    :saving="platformMutating"
    @retry-catalog="loadPlatformCatalog"
    @save="saveMessagePlatformConfig"
  />
</template>

<style>
@import './settings-panel.css';
</style>
