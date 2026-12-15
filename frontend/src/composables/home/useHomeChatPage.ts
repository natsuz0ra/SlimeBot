import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useToast } from '@/composables/useToast'
import { isMessagePlatformSessionId } from '@/utils/messagePlatformSessions'
import { settingAPI } from '@/api/settings'
import { useHomeModelSelector } from '@/composables/home/useHomeModelSelector'
import { useHomeNetworkNotice } from '@/composables/home/useHomeNetworkNotice'
import { useHomeScroll } from '@/composables/home/useHomeScroll'
import { useHomeSessionActions } from '@/composables/home/useHomeSessionActions'
import { useHomeToolDetail } from '@/composables/home/useHomeToolDetail'
import { useHomeUiState } from '@/composables/home/useHomeUiState'
import { useChatStore } from '@/stores/chat'
import type { ApprovalMode } from '@/types/settings'

export function useHomeChatPage() {
  const { t } = useI18n()
  const store = useChatStore()
  const toast = useToast()
  const uiState = useHomeUiState()
  const modelState = useHomeModelSelector()
  const approvalMode = ref<ApprovalMode>('standard')
  const isEmptySession = computed(() => !uiState.loading.value && store.messages.length === 0)
  const currentSessionPlanConfirmationVisible = computed(() => (
    !!store.pendingPlanConfirmation &&
    store.pendingPlanConfirmation.sessionId === store.currentSessionId
  ))
  const scrollState = useHomeScroll({
    store,
    isEmptySession,
  })
  const toolDetailState = useHomeToolDetail({
    t: (key, params) => t(key, params as never),
    store,
  })
  const isMessagePlatformSession = computed(() => isMessagePlatformSessionId(store.currentSessionId))
  const sendBlocked = computed(() => isMessagePlatformSession.value || store.rollingBackMessage ||
    !modelState.hasModel.value || !modelState.selectedModelId.value || !store.isSocketReady ||
    (store.waiting && (!store.activeTurnId || uiState.pendingFiles.value.length > 0)))
  const sendDisabled = computed(() => sendBlocked.value ||
    (uiState.inputValue.value.trim() === '' && uiState.pendingFiles.value.length === 0))
  const canContinueInterrupted = computed(() => {
    if (store.waiting || store.hasNewerHistory || sendBlocked.value) return false
    const last = store.messages[store.messages.length - 1]
    return Boolean(last && last.role === 'assistant' && (last.isInterrupted || last.isStopPlaceholder))
  })
  const stopDisabled = computed(() => !store.waiting || !store.isSocketReady)
  const sessionActions = useHomeSessionActions({
    t: (key, params) => t(key, params as never),
    store,
    toast,
    uiState: {
      drawerOpen: uiState.drawerOpen,
      renameVisible: uiState.renameVisible,
      renameValue: uiState.renameValue,
      renameTargetId: uiState.renameTargetId,
      inputValue: uiState.inputValue,
      pendingFiles: uiState.pendingFiles,
      loading: uiState.loading,
      activeSessionMenu: uiState.activeSessionMenu,
      topMenuVisible: uiState.topMenuVisible,
      deleteConfirmVisible: uiState.deleteConfirmVisible,
      deleteTargetId: uiState.deleteTargetId,
    },
    modelState: {
      selectedModelId: modelState.selectedModelId,
      thinkingLevel: modelState.thinkingLevel,
      subagentModelId: modelState.subagentModelId,
      refreshModelOptions: modelState.refreshModelOptions,
    },
    scrollState: {
      autoStickToBottom: scrollState.autoStickToBottom,
      scrollMessagesToBottom: scrollState.scrollMessagesToBottom,
      queueScrollMessagesToBottom: scrollState.queueScrollMessagesToBottom,
      scrollToMessage: scrollState.scrollToMessage,
    },
    sendDisabled,
  })
  const networkState = useHomeNetworkNotice({
    t: (key, params) => t(key, params as never),
    store,
    toast,
  })

  async function loadApprovalMode() {
    try {
      const settings = await settingAPI.get()
      approvalMode.value = settings.approvalMode || 'standard'
    } catch {
      approvalMode.value = 'standard'
    }
  }

  async function onApprovalModeChange(mode: ApprovalMode) {
    if (mode === approvalMode.value) return
    const previous = approvalMode.value
    approvalMode.value = mode
    try {
      await settingAPI.update({ approvalMode: mode })
    } catch {
      approvalMode.value = previous
      toast.error(t('approvalModeSaveFailed'))
    }
  }

  onMounted(() => {
    void loadApprovalMode()
  })

  watch(
    () => [sessionActions.currentSession.value?.id, sessionActions.currentSession.value?.acpAgentId] as const,
    ([sessionId, agentId]) => modelState.applySessionAgent(agentId, Boolean(sessionId)),
    { immediate: true },
  )

  watch(
    () => store.currentSessionId,
    (id) => {
      if (sessionActions.route.name === 'tasks') return
      const targetPath = id ? `/chat/${id}` : '/chat/new_chat'
      if (sessionActions.route.path !== targetPath) {
        void sessionActions.router.replace(targetPath)
      }
    },
  )

  const ui = reactive({
    drawerOpen: uiState.drawerOpen,
    renameVisible: uiState.renameVisible,
    renameValue: uiState.renameValue,
    loading: uiState.loading,
    settingsVisible: uiState.settingsVisible,
    topMenuVisible: uiState.topMenuVisible,
    deleteConfirmVisible: uiState.deleteConfirmVisible,
    isEmptySession,
    toggleSidebar: uiState.toggleSidebar,
    toggleSessionMenu: uiState.toggleSessionMenu,
  })

  const models = reactive({
    modelOptions: modelState.modelOptions,
    acpAgents: modelState.acpAgents,
    selectedACPConfig: modelState.selectedACPConfig,
    externalEngine: modelState.externalEngine,
    engineCount: modelState.engineCount,
    selectedModelId: modelState.selectedModelId,
    modelSelectOptions: modelState.modelSelectOptions,
    engineSelectOptions: modelState.engineSelectOptions,
    thinkingLevel: modelState.thinkingLevel,
    thinkingSelectOptions: modelState.thinkingSelectOptions,
    thinkingStatus: modelState.thinkingStatus,
    subagentModelId: modelState.subagentModelId,
    subagentModelSelectOptions: modelState.subagentModelSelectOptions,
    refreshModelOptions: modelState.refreshModelOptions,
    onModelChange: modelState.onModelChange,
    onThinkingLevelChange: modelState.onThinkingLevelChange,
    onSubagentModelChange: modelState.onSubagentModelChange,
    applySessionAgent: modelState.applySessionAgent,
  })

  const sessions = reactive({
    currentSession: sessionActions.currentSession,
    activeSessionMenu: uiState.activeSessionMenu,
    canManageCurrentSession: sessionActions.canManageCurrentSession,
    draftSessionIds: sessionActions.draftSessionIds,
    isMessagePlatformSession: sessionActions.isMessagePlatformSession,
    setSidebarListRef: scrollState.setSidebarListRef,
    openRename: sessionActions.openRename,
    confirmRename: sessionActions.confirmRename,
    removeSession: sessionActions.removeSession,
    confirmDeleteSession: sessionActions.confirmDeleteSession,
    pickSession: sessionActions.pickSession,
    forkSession: sessionActions.forkSession,
    forkingSession: sessionActions.forkingSession,
    pickSearchResult: sessionActions.pickSearchResult,
    createSession: sessionActions.createSession,
    renameFromFloatingMenu: sessionActions.renameFromFloatingMenu,
    deleteFromFloatingMenu: sessionActions.deleteFromFloatingMenu,
  })

  const composer = reactive({
    inputValue: uiState.inputValue,
    replyReference: sessionActions.replyReference,
    setReplyReference: sessionActions.setReplyReference,
    pendingFiles: uiState.pendingFiles,
    promptSuggestion: computed(() => store.promptSuggestion),
    clearPromptSuggestion: store.clearPromptSuggestion,
    sendDisabled,
    sendBlocked,
    canContinueInterrupted,
    stopDisabled,
    currentSessionPlanConfirmationVisible,
    planMode: computed(() => store.planMode),
    approvalMode,
    sendMessage: sessionActions.sendMessage,
    continueInterrupted: sessionActions.continueInterrupted,
    stopMessage: sessionActions.stopMessage,
    onSelectFiles: sessionActions.onSelectFiles,
    removePendingFile: sessionActions.removePendingFile,
    onPlanToggle: store.togglePlanMode,
    onApprovalModeChange,
  })

  const tools = reactive({
    toolDetailVisible: toolDetailState.toolDetailVisible,
    toolDetailDialogWidth: toolDetailState.toolDetailDialogWidth,
    toolDetailItems: toolDetailState.toolDetailItems,
    toolDetailToolTimeline: toolDetailState.toolDetailToolTimeline,
    getReplyToolCount: toolDetailState.getReplyToolCount,
    getReplyToolSummary: toolDetailState.getReplyToolSummary,
    getReplyTimeline: toolDetailState.getReplyTimeline,
    getVisibleReplyTimeline: toolDetailState.getVisibleReplyTimeline,
    getReplyToolItem: toolDetailState.getReplyToolItem,
    getSubagentChildTools: toolDetailState.getSubagentChildTools,
    shouldShowInlineToolCall: toolDetailState.shouldShowInlineToolCall,
    isReplyToolCollapsed: toolDetailState.isReplyToolCollapsed,
    toggleReplyCollapsed: toolDetailState.toggleReplyCollapsed,
    getReplyElapsedMs: toolDetailState.getReplyElapsedMs,
    shouldShowReplyCollapseBar: toolDetailState.shouldShowReplyCollapseBar,
    isEmptyPlaceholder: toolDetailState.isEmptyPlaceholder,
    openToolDetail: toolDetailState.openToolDetail,
  })

  const network = reactive({
    networkStatusText: networkState.networkStatusText,
  })

  const scroll = reactive({
    showScrollToBottom: scrollState.showScrollToBottom,
    setMessagesRef: scrollState.setMessagesRef,
    scrollToBottomByButton: scrollState.scrollToBottomByButton,
    jumpToMessage: scrollState.jumpToMessage,
  })

  return {
    t,
    store,
    ui,
    models,
    sessions,
    composer,
    tools,
    network,
    scroll,
  }
}
