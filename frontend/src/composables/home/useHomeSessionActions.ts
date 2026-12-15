import { computed, nextTick, onMounted, onUnmounted, ref, watch, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { sessionAPI, type ChatSearchHit } from '@/api/chat'
import { canManageSession, isMessagePlatformSessionId, platformSessionTitle } from '@/utils/messagePlatformSessions'
import { isACPEngine } from '@/utils/acp'
import { useToast } from '@/composables/useToast'
import { useChatStore } from '@/stores/chat'
import { NEW_SESSION_DRAFT_ID, useSessionDrafts } from '@/composables/home/useSessionDrafts'
import { composeMessageWithReference } from '@/utils/composerReply'

type UiState = {
  drawerOpen: Ref<boolean>
  renameVisible: Ref<boolean>
  renameValue: Ref<string>
  renameTargetId: Ref<string>
  inputValue: Ref<string>
  pendingFiles: Ref<File[]>
  loading: Ref<boolean>
  activeSessionMenu: Ref<{ id: string; x: number; y: number } | null>
  topMenuVisible: Ref<boolean>
  deleteConfirmVisible: Ref<boolean>
  deleteTargetId: Ref<string>
}

type ModelState = {
  selectedModelId: Ref<string>
  thinkingLevel: Ref<string>
  subagentModelId: Ref<string>
  refreshModelOptions: (useRemembered?: boolean) => Promise<void>
}

type ScrollState = {
  autoStickToBottom: Ref<boolean>
  scrollMessagesToBottom: (force?: boolean) => void
  queueScrollMessagesToBottom: (force?: boolean) => void
  scrollToMessage: (id: string) => Promise<void>
}

export function useHomeSessionActions(options: {
  t: (key: string, params?: Record<string, unknown>) => string
  store: ReturnType<typeof useChatStore>
  toast: ReturnType<typeof useToast>
  uiState: UiState
  modelState: ModelState
  scrollState: ScrollState
  sendDisabled: Ref<boolean>
}) {
  const { t, store, toast, uiState, modelState, scrollState, sendDisabled } = options

  const router = useRouter()
  const route = useRoute()
  const messagePlatformPollingTimer = ref<number | null>(null)
  const MESSAGE_PLATFORM_POLLING_INTERVAL_MS = 5000

  const drafts = useSessionDrafts({ inputValue: uiState.inputValue, pendingFiles: uiState.pendingFiles })
  const forkingSession = ref(false)
  const isMessagePlatformSession = computed(() => isMessagePlatformSessionId(store.currentSessionId))
  const currentSession = computed(() => {
    const id = store.currentSessionId
    if (!id) return undefined
    const current = store.sessions.find((item) => item.id === id)
      ?? (store.searchSelection?.id === id ? store.searchSelection : undefined)
    if (isMessagePlatformSessionId(id)) {
      return {
        ...current,
        id,
        name: platformSessionTitle(id, t, current?.name),
        updatedAt: current?.updatedAt ?? '',
      }
    }
    return current
  })
  const canManageCurrentSession = computed(() => !store.currentSessionId || canManageSession(store.currentSessionId))

  function showWarning(message: string) {
    toast.warning(message)
  }

  function showError(message: string) {
    toast.error(message)
  }

  function stopMessagePlatformPolling() {
    if (messagePlatformPollingTimer.value !== null) {
      window.clearInterval(messagePlatformPollingTimer.value)
      messagePlatformPollingTimer.value = null
    }
  }

  function startMessagePlatformPolling() {
    if (messagePlatformPollingTimer.value !== null) return
    messagePlatformPollingTimer.value = window.setInterval(() => {
      if (!isMessagePlatformSessionId(store.currentSessionId)) return
      void store.loadNewMessagesForSession(store.currentSessionId!)
    }, MESSAGE_PLATFORM_POLLING_INTERVAL_MS)
  }

  async function boot() {
    uiState.loading.value = true
    try {
      await modelState.refreshModelOptions(true)

      await store.loadSessions()
      if (route.name === 'tasks') { store.connectSocket(); return }
      const routeSessionId = route.params.sessionId as string | undefined
      const isNewChatRoute = !routeSessionId || routeSessionId === 'new_chat'
      if (routeSessionId && routeSessionId !== 'new_chat') {
        try {
          await store.selectSession(routeSessionId)
        } catch {
          store.resetToNewSession()
          showError(t('chatSearchOpenFailed'))
        }
      } else if (isNewChatRoute || store.sessions.length === 0) {
        store.resetToNewSession()
      } else {
        const first = store.sessions[0]
        if (first) await store.selectSession(first.id)
      }
      await nextTick()
      scrollState.scrollMessagesToBottom(true)
      store.connectSocket()
    } finally {
      uiState.loading.value = false
    }
  }

  function openRename(sessionId: string, oldName: string) {
    if (!canManageSession(sessionId)) return
    uiState.renameTargetId.value = sessionId
    uiState.renameValue.value = oldName
    uiState.renameVisible.value = true
  }

  async function confirmRename() {
    const id = uiState.renameTargetId.value
    const name = uiState.renameValue.value.trim()
    if (!id || !name) return
    await sessionAPI.rename(id, name)
    if (store.searchSelection?.id === id) store.searchSelection.name = name
    await store.loadSessions(true)
    uiState.renameVisible.value = false
  }

  function removeSession(id: string) {
    if (!canManageSession(id)) return
    uiState.deleteTargetId.value = id
    uiState.deleteConfirmVisible.value = true
    uiState.activeSessionMenu.value = null
    uiState.topMenuVisible.value = false
  }

  async function confirmDeleteSession() {
    const id = uiState.deleteTargetId.value
    if (!id) return
    try {
      await store.deleteSession(id)
      drafts.clear(id)
      void window.slimebotDesktop?.browser?.close(id).catch(() => {})
      await store.loadSessions(true)
    } catch {
      showError(t('sessionDeleteFailed'))
    } finally {
      uiState.deleteConfirmVisible.value = false
      uiState.deleteTargetId.value = ''
    }
  }

  async function pickSession(id: string) {
    await store.selectSession(id)
    await nextTick()
    scrollState.scrollMessagesToBottom(true)
  }

  async function forkSession(sessionId: string, upToMessageId?: string) {
    if (!sessionId || forkingSession.value) return
    forkingSession.value = true
    uiState.activeSessionMenu.value = null
    try {
      const source = store.sessions.find(item => item.id === sessionId)
        ?? (currentSession.value?.id === sessionId ? currentSession.value : await sessionAPI.get(sessionId))
      const forked = await sessionAPI.fork(sessionId, {
        ...(upToMessageId ? { upToMessageId } : {}),
        name: t('sessionForkDefaultName', { name: source.name }),
      })
      await store.loadSessions(true)
      await pickSession(forked.id)
      toast.success(t('sessionForkSuccess'))
    } catch {
      toast.error(t('sessionForkFailed'))
    } finally {
      forkingSession.value = false
    }
  }

  async function pickSearchResult(hit: ChatSearchHit) {
    await store.selectSession(hit.sessionId, hit)
    await nextTick()
    if (hit.messageId) await scrollState.scrollToMessage(hit.messageId)
    else scrollState.scrollMessagesToBottom(true)
  }

  async function createSession(workingDirectory?: string) {
    store.resetToNewSession(workingDirectory)
    if (window.matchMedia('(width < 48rem)').matches) uiState.drawerOpen.value = false
    scrollState.autoStickToBottom.value = true
    scrollState.queueScrollMessagesToBottom(true)
    await router.push('/chat/new_chat')
  }

  async function sendMessage() {
    if (sendDisabled.value) return
    const owner = drafts.ownerId.value
    const content = composeMessageWithReference(uiState.inputValue.value.trim(), drafts.replyReference.value)
    const wasWaiting = store.waiting
    if (!wasWaiting) {
      store.focusedMessageId = ''
      scrollState.queueScrollMessagesToBottom(true)
    }
    let sent = false
    try {
      sent = await store.sendMessage(content, modelState.selectedModelId.value, uiState.pendingFiles.value, modelState.thinkingLevel.value, modelState.subagentModelId.value)
    } catch (error) {
      showError(error instanceof Error ? error.message : t('workspaceInvalid'))
      return
    }
    if (!sent) {
      showWarning(t('sendBlockedOffline'))
      return
    }
    if (!wasWaiting) scrollState.queueScrollMessagesToBottom(true)
    if (drafts.ownerId.value === owner || owner === NEW_SESSION_DRAFT_ID) {
      uiState.inputValue.value = ''
      uiState.pendingFiles.value = []
      drafts.clear(drafts.ownerId.value)
    }
    drafts.clear(owner)
    void store.loadSessions()
  }

  async function continueInterrupted() {
    if (store.waiting || store.hasNewerHistory || !modelState.selectedModelId.value || !store.isSocketReady) return
    store.focusedMessageId = ''
    scrollState.queueScrollMessagesToBottom(true)
    let sent = false
    try {
      sent = await store.sendMessage(
        t('continueInterruptedPrompt'),
        modelState.selectedModelId.value,
        [],
        modelState.thinkingLevel.value,
        modelState.subagentModelId.value,
      )
    } catch (error) {
      showError(error instanceof Error ? error.message : t('workspaceInvalid'))
      return
    }
    if (!sent) {
      showWarning(t('sendBlockedOffline'))
      return
    }
    scrollState.queueScrollMessagesToBottom(true)
    void store.loadSessions()
  }

  function stopMessage() {
    void store.stopCurrentResponse()
  }

  function onSelectFiles(files: File[]) {
    uiState.pendingFiles.value = files
  }

  function removePendingFile(index: number) {
    if (index < 0 || index >= uiState.pendingFiles.value.length) return
    uiState.pendingFiles.value.splice(index, 1)
  }

  function renameFromFloatingMenu() {
    const menu = uiState.activeSessionMenu.value
    if (!menu) return
    const name = store.sessions.find((s) => s.id === menu.id)?.name || ''
    openRename(menu.id, isMessagePlatformSessionId(menu.id) ? platformSessionTitle(menu.id, t, name) : name)
    uiState.activeSessionMenu.value = null
  }

  function deleteFromFloatingMenu() {
    const menu = uiState.activeSessionMenu.value
    if (!menu) return
    void removeSession(menu.id)
  }

  function onVisibilityChange() {
    if (document.visibilityState === 'visible') store.markSessionRead(store.currentSessionId)
  }

  watch(() => route.name, (name) => store.setChatViewActive(name === 'chat'), { immediate: true })

  // The composer always belongs to the session the store is showing; drafts follow that switch.
  watch(() => store.currentSessionId, (id) => drafts.switchTo(id || NEW_SESSION_DRAFT_ID), { immediate: true })
  watch(() => store.sessions.map(session => session.id), (ids) => {
    if (!store.hasMoreSessions) drafts.prune([...ids, drafts.ownerId.value])
  }, { flush: 'post' })

  onMounted(() => {
    document.addEventListener('visibilitychange', onVisibilityChange)
    void boot()
  })

  watch(() => route.params.sessionId, async (id) => {
    if (route.name !== 'chat' || uiState.loading.value) return
    if (!id || id === 'new_chat') {
      if (store.currentSessionId) store.resetToNewSession()
    } else if (typeof id === 'string' && id !== store.currentSessionId) {
      try { await pickSession(id) }
      catch { showError(t('chatSearchOpenFailed')) }
    }
  })

  watch(
    () => store.currentSessionId,
    (sessionId) => {
      if (isMessagePlatformSessionId(sessionId)) {
        startMessagePlatformPolling()
        return
      }
      stopMessagePlatformPolling()
    },
    { immediate: true },
  )

  watch(
    [() => store.currentSessionId, () => modelState.selectedModelId.value],
    ([sessionId, modelId]) => {
      if (!sessionId || !modelId || isMessagePlatformSessionId(sessionId)) return
      if (isACPEngine(modelId)) {
        store.clearContextUsage()
        return
      }
      void store.refreshContextUsage(modelId)
    },
    { immediate: true },
  )

  onUnmounted(() => {
    document.removeEventListener('visibilitychange', onVisibilityChange)
    stopMessagePlatformPolling()
    store.setChatViewActive(false)
  })

  return {
    currentSession,
    isMessagePlatformSession,
    canManageCurrentSession,
    draftSessionIds: drafts.draftSessionIds,
    openRename,
    confirmRename,
    removeSession,
    confirmDeleteSession,
    pickSession,
    forkSession,
    forkingSession,
    pickSearchResult,
    createSession,
    sendMessage,
    continueInterrupted,
    replyReference: drafts.replyReference,
    setReplyReference: drafts.setReplyReference,
    stopMessage,
    onSelectFiles,
    removePendingFile,
    renameFromFloatingMenu,
    deleteFromFloatingMenu,
    route,
    router,
  }
}
