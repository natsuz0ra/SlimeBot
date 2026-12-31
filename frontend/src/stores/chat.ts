import { defineStore } from 'pinia'
import { computed, ref, shallowReactive, shallowRef, type Ref } from 'vue'
import { sessionAPI, type ChatSearchHit, type MessageAttachmentItem, type MessageItem, type SessionHistoryPayload, type SessionItem, type UploadedAttachmentItem } from '@/api/chat'
import { isMessagePlatformSessionId, isRoutedPlatformSessionId } from '@/utils/messagePlatformSessions'
import { i18n } from '@/i18n'
import { createClientId } from '@/utils/uuid'
import { isImageFile } from '@/utils/chatAttachments'
import { withAttachmentPreviews } from '@/utils/attachmentPreviews'
import { reconcilePersistedUserMessages } from '@/utils/messageEditing'
import { getToolCallLabel } from '@/composables/chat/useToolCallDisplay'
import { buildToolCallSummary } from '@/utils/toolDisplay'
import { renderMarkdown } from '@/utils/markdown'
import { stripContentMarkers } from '../../../shared/chat-protocol/timeline.js'
import { markToolApprovalDecision } from '@/utils/toolApprovals'
import { parseAskQuestionsQuestions } from '@/utils/toolDisplay'
import { parseSecretRequest, SECRET_TOOL, type SecretValues } from '../../../shared/chat-protocol/secretRequest.js'
import { acpAgentIdFromEngine } from '@/utils/acp'
import { prefetchHistoryHtml } from '@/utils/htmlRender'
import { measureSessionOpen, scheduleHistoryFill } from '@/utils/sessionOpen'
import { clampOlderHistoryPageSize } from '@/utils/historyPagination'
import { saveCompletedCompactions } from '@/utils/contextCompactionTimeline'
import { createChatSessionRuntime } from './chatSessionRuntime'

const FIRST_PAINT_MESSAGES = 6
const INITIAL_HISTORY_PAGE_SIZE = 20
const MAX_SESSION_PAGE_SIZE = 100

export const useChatStore = defineStore('chat', () => {
  const sessions = ref<SessionItem[]>([])
  const sessionPageSize = ref(30)
  const hasMoreSessions = ref(false)
  const loadingMoreSessions = ref(false)
  const searchSelection = ref<SessionItem>()
  const sessionMetadata = new Map<string, SessionItem>()
  const currentSessionId = ref<string>()
  const liveManualApproval = shallowRef<{ sessionId: string; toolCallId: string }>()
  let historyGeneration = 0
  const recentHistoryFill = ref<'idle' | 'pending' | 'complete'>('idle')
  let historyViewportNeedsFill: (() => boolean) | null = null
  let historyController = new AbortController()

  function setHistoryViewportNeedsFill(check: (() => boolean) | null) {
    historyViewportNeedsFill = check
  }

  function beginHistorySelection() {
    historyController.abort()
    recentHistoryFill.value = 'idle'
    historyController = new AbortController()
    return ++historyGeneration
  }
  const creatingSession = ref(false)
  const draftWorkingDirectory = ref(typeof window !== 'undefined' ? window.localStorage.getItem('slimebot:last-working-directory') || '' : '')
  const currentWorkingDirectory = computed(() => currentSessionId.value
    ? (sessions.value.find((item) => item.id === currentSessionId.value) ?? (searchSelection.value?.id === currentSessionId.value ? searchSelection.value : undefined))?.workingDirectory || ''
    : draftWorkingDirectory.value)

  function setDraftWorkingDirectory(path: string) {
    if (currentSessionId.value || creatingSession.value) return
    rememberDraftWorkingDirectory(path)
  }

  function rememberDraftWorkingDirectory(path: string) {
    draftWorkingDirectory.value = path
    if (path) window.localStorage.setItem('slimebot:last-working-directory', path)
    else window.localStorage.removeItem('slimebot:last-working-directory')
  }
  function notifyDesktop(
    sessionId: string,
    kind: DesktopFocusSession['kind'],
    body: string,
    titleKey?: 'notifyToolApproval' | 'notifyAskQuestions' | 'notifyReplyDone',
  ) {
    const desktop = typeof window !== 'undefined' ? window.slimebotDesktop : undefined
    if (!desktop?.notify) return
    const name = sessionMetadata.get(sessionId)?.name || sessions.value.find(session => session.id === sessionId)?.name
      || i18n.global.t('newSession')
    const key = titleKey ?? (kind === 'approval' ? 'notifyToolApproval' : 'notifyReplyDone')
    const title = i18n.global.t(key, { name })
    const summary = [...body.replace(/\s+/g, ' ').trim()]
    void desktop.notify({ title, body: summary.length > 80 ? summary.slice(0, 80).join('') + '…' : summary.join(''), sessionId, kind }).catch(() => {})
  }

  function createSessionRuntime(id?: string) {
    return createChatSessionRuntime(id, {
      onCompleted: completeSession,
      onTitle: (sessionId, title) => {
        const item = sessions.value.find((session) => session.id === sessionId)
        if (item) item.name = title
        const selected = sessionMetadata.get(sessionId)
        if (selected) selected.name = title
      },
      onSessionsChanged: loadSessions,
      onManualApproval: (sessionId, tool) => {
        if (!tool.teamRunId && isSessionVisible(sessionId)) liveManualApproval.value = { sessionId, toolCallId: tool.toolCallId }
        if (tool.toolName === 'ask_questions') {
          const questions = parseAskQuestionsQuestions(tool.params?.questions)
          const firstQuestion = questions?.[0]?.question || i18n.global.t('qaStepQuestions')
          notifyDesktop(sessionId, 'approval', firstQuestion, 'notifyAskQuestions')
          return
        }
        const label = getToolCallLabel(tool.toolName, key => i18n.global.t(key))
        const summary = buildToolCallSummary(tool)
        notifyDesktop(sessionId, 'approval', [label, summary || tool.command].filter(Boolean).join(' · '))
      },
      onLiveReply: (sessionId, answer) => {
        if (typeof window === 'undefined' || !window.slimebotDesktop?.notify) return
        const html = renderMarkdown(stripContentMarkers(answer))
        // Parse the renderer output in an inert document to get the visible reply text.
        const text = new DOMParser().parseFromString(html, 'text/html').body.textContent ?? ''
        notifyDesktop(sessionId, 'completion', text)
      },
      onBackgroundSnapshot: (id) => {
        if (currentSessionId.value === id) void loadNewMessagesForSession(id, true).catch(() => {})
      },
      onBackgroundIdle: (id) => {
        if (currentSessionId.value !== id) sessionRuntimes.get(id)?.closeSocket()
      },
      onReconnect: (id) => {
        historyReloads.add(id)
        void reloadSessionHistory(id, true)
      },
      onSessionSync: (id) => {
        const runtime = sessionRuntimes.get(id)
        if (!runtime) return
        runtime.historyRollbackRevision.value++
        historyReloads.add(id)
        void reloadSessionHistory(id)
      },
    })
  }

  const planMode = ref(false)
  const chatViewActive = ref(false)
  const appClosing = ref(false)
  let socketEnabled = false
  const unreadSessionIds = ref(new Set<string>())
  const historyReloads = new Set<string>()
  const sessionRuntimes = shallowReactive(new Map<string, ReturnType<typeof createSessionRuntime>>())
  const suspendedRuntimes = new Set<ReturnType<typeof createSessionRuntime>>()
  const draftRuntime = shallowRef(createSessionRuntime())
  const activeRuntime = computed(() => {
    const id = currentSessionId.value
    if (!id) return draftRuntime.value
    let runtime = sessionRuntimes.get(id)
    if (!runtime) {
      runtime = createSessionRuntime(id)
      sessionRuntimes.set(id, runtime)
    }
    return runtime
  })
  const runningSessionIds = computed(() => new Set(
    [...sessionRuntimes].filter(([, runtime]) => runtime.waiting.value).map(([id]) => id),
  ))

  function isSessionVisible(id: string) {
    return currentSessionId.value === id && chatViewActive.value && (typeof document === 'undefined' || document.visibilityState !== 'hidden')
  }

  function markSessionRead(id?: string) {
    if (id && isSessionVisible(id)) unreadSessionIds.value.delete(id)
  }

  function setChatViewActive(active: boolean) {
    chatViewActive.value = active
    if (active) markSessionRead(currentSessionId.value)
  }

  function completeSession(id: string) {
    if (isSessionVisible(id)) unreadSessionIds.value.delete(id)
    else unreadSessionIds.value.add(id)
    if (historyReloads.has(id)) void reloadSessionHistory(id)
    else void refreshHistoryNav(id)
    if (currentSessionId.value !== id && !sessionRuntimes.get(id)?.backgroundTaskCount.value) {
      sessionRuntimes.get(id)?.closeSocket()
    }
  }

  async function reloadSessionHistory(id: string, afterReconnect = false) {
    const runtime = sessionRuntimes.get(id)
    if (!runtime || runtime.rollingBackMessage.value || (runtime.waiting.value && !afterReconnect)) return
    const revision = ++runtime.historyRollbackRevision.value
    const messagesBefore = runtime.messages.value
    const history = await sessionAPI.history(id, { limit: INITIAL_HISTORY_PAGE_SIZE }).catch(() => undefined)
    if (sessionRuntimes.get(id) !== runtime || runtime.historyRollbackRevision.value !== revision || runtime.rollingBackMessage.value) return
    if (runtime.waiting.value || runtime.messages.value !== messagesBefore) {
      if (afterReconnect && history) {
        if (mergeLiveSessionHistory(runtime, id, history)) runtime.hasMoreHistory.value = history.hasMore
        void refreshHistoryNav(id)
      }
      return
    }
    historyReloads.delete(id)
    if (!history) return
    runtime.messages.value = materializeHistory(id, history.messages)
    runtime.resetSessionRuntimeState(true)
    runtime.resetHistoryState()
    runtime.clearContextUsage()
    runtime.hasMoreHistory.value = history.hasMore
    runtime.rebuildReplyBatchesFromHistory(id, history)
    void refreshHistoryNav(id)
  }

  function mergeLiveSessionHistory(runtime: ReturnType<typeof createSessionRuntime>, id: string, history: SessionHistoryPayload) {
    const existing = runtime.messages.value
    const existingIDs = new Set(existing.map(item => item.id))
    const merged = [...existing]
    const batch = runtime.replyBatches.value.find(item => item.id === runtime.currentBatchId.value)
    for (const item of materializeHistory(id, history.messages)) {
      if (existingIDs.has(item.id)) continue
      existingIDs.add(item.id)
      const index = merged.findIndex(message =>
        message.id === batch?.assistantMessageId || (message.seq !== undefined && item.seq !== undefined && message.seq > item.seq))
      merged.splice(index === -1 ? merged.length : index, 0, item)
    }
    if (merged.length !== existing.length) runtime.messages.value = merged
    const previousBatches = runtime.replyBatches.value
    runtime.mergeReplyBatchesFromHistory(id, history, 'prepend')
    if (runtime.replyBatches.value !== previousBatches) {
      const messageOrder = new Map(merged.map((item, index) => [item.id, index]))
      runtime.replyBatches.value.sort((left, right) =>
        (messageOrder.get(left.assistantMessageId) ?? merged.length) - (messageOrder.get(right.assistantMessageId) ?? merged.length))
    }
    return merged[0]?.id !== existing[0]?.id
  }

  async function refreshHistoryNav(id: string, signal?: AbortSignal) {
    if (!id) return
    const runtime = sessionRuntimes.get(id)
    if (!runtime) return
    const revision = runtime.historyRollbackRevision.value
    try {
      const items = await sessionAPI.historyNav(id, signal)
      if (sessionRuntimes.get(id) !== runtime || runtime.historyRollbackRevision.value !== revision) return
      runtime.historyNavItems.value = items
      reconcilePersistedUserMessages(runtime.messages.value, items, runtime.failedUserMessageIds.value, runtime.replaceCompactionAnchor)
      return
    } catch {
      if (signal?.aborted) return
      // Fall through to lightweight recent-messages reconciliation if history-nav is unavailable.
    }
    const hasOptimisticUser = runtime.messages.value.some(
      (msg) => msg.role === 'user' && typeof msg.seq !== 'number' && !runtime.failedUserMessageIds.value.has(msg.id),
    )
    if (!hasOptimisticUser) return
    try {
      const payload = await sessionAPI.history(id, { limit: 6 }, signal)
      if (sessionRuntimes.get(id) !== runtime || runtime.historyRollbackRevision.value !== revision) return
      const persistedUsers = (payload.messages || []).filter((msg) => msg.role === 'user')
      reconcilePersistedUserMessages(runtime.messages.value, persistedUsers, runtime.failedUserMessageIds.value, runtime.replaceCompactionAnchor)
    } catch {
      // Non-fatal.
    }
  }

  function connectSocket() {
    socketEnabled = true
    if (!appClosing.value) activeRuntime.value.connectSocket()
  }

  function setAppClosing(closing: boolean) {
    if (appClosing.value === closing) return
    appClosing.value = closing
    if (closing) {
      for (const runtime of [draftRuntime.value, ...sessionRuntimes.values()]) {
        if (!runtime.connectionRequested.value) continue
        suspendedRuntimes.add(runtime)
        runtime.closeSocket(true)
      }
      return
    }
    for (const runtime of sessionRuntimes.values()) {
      if (suspendedRuntimes.has(runtime)) runtime.connectSocket()
    }
    suspendedRuntimes.clear()
    if (socketEnabled) connectSocket()
  }

  function releaseIdleSocket(nextSessionId?: string) {
    const leavingSession = !nextSessionId || nextSessionId !== currentSessionId.value
    if (leavingSession && !activeRuntime.value.waiting.value && !activeRuntime.value.backgroundTaskCount.value) {
      activeRuntime.value.closeSocket()
    }
    if (sessionRuntimes.size <= 20) return
    for (const [id, runtime] of sessionRuntimes) {
      if (sessionRuntimes.size <= 20) break
      const latest = runtime.messages.value[runtime.messages.value.length - 1]
      if (id === currentSessionId.value || runtime.waiting.value || runtime.contextCompacting.value || runtime.rollingBackMessage.value || runtime.backgroundTaskCount.value > 0 || runtime.pendingPlanConfirmation.value || unreadSessionIds.value.has(id) || (latest && runtime.assistantErrorIds.value.has(latest.id))) continue
      runtime.closeSocket()
      sessionRuntimes.delete(id)
      sessionMetadata.delete(id)
      historyReloads.delete(id)
    }
  }

  async function deleteSession(id: string) {
    await sessionAPI.remove(id)
    saveCompletedCompactions(id, [])
    const runtime = sessionRuntimes.get(id)
    if (currentSessionId.value === id) resetToNewSession()
    if (runtime?.waiting.value) runtime.ws.sendStop(id)
    runtime?.closeSocket()
    sessionRuntimes.delete(id)
    sessionMetadata.delete(id)
    historyReloads.delete(id)
    unreadSessionIds.value.delete(id)
    sessions.value = sessions.value.filter(session => session.id !== id)
  }

  // The public store exposes the selected session; event reducers retain their own runtime refs.
  function bindRuntimeRef<T>(select: (runtime: ReturnType<typeof createSessionRuntime>) => Ref<T>) {
    return computed({
      get: () => select(activeRuntime.value).value,
      set: (value) => { select(activeRuntime.value).value = value },
    })
  }

  const messages = bindRuntimeRef((runtime) => runtime.messages)
  const historyNavItems = bindRuntimeRef((runtime) => runtime.historyNavItems)
  const waiting = bindRuntimeRef((runtime) => runtime.waiting)
  const streamingStarted = bindRuntimeRef((runtime) => runtime.streamingStarted)
  const modelRetry = computed(() => activeRuntime.value.modelRetry.value)
  const mcpWarnings = computed(() => activeRuntime.value.mcpWarnings.value)
  const hasMoreHistory = bindRuntimeRef((runtime) => runtime.hasMoreHistory)
  const loadingOlderHistory = bindRuntimeRef((runtime) => runtime.loadingOlderHistory)
  const loadingNewerMessages = bindRuntimeRef((runtime) => runtime.loadingNewerMessages)
  const focusedMessageId = bindRuntimeRef((runtime) => runtime.focusedMessageId)
  const hasNewerHistory = bindRuntimeRef((runtime) => runtime.hasNewerHistory)
  const connectionStatus = bindRuntimeRef((runtime) => runtime.connectionStatus)
  const connectionRequested = computed(() => activeRuntime.value.connectionRequested.value)
  const connectionError = bindRuntimeRef((runtime) => runtime.connectionError)
  const planGenerating = bindRuntimeRef((runtime) => runtime.planGenerating)
  const runtimeTodos = bindRuntimeRef((runtime) => runtime.runtimeTodos)
  const runtimeTodoNote = bindRuntimeRef((runtime) => runtime.runtimeTodoNote)
  const runtimeTodoUpdatedAt = bindRuntimeRef((runtime) => runtime.runtimeTodoUpdatedAt)
  const todoPanelOpen = bindRuntimeRef((runtime) => runtime.todoPanelOpen)
  const promptSuggestion = bindRuntimeRef((runtime) => runtime.promptSuggestion)
  const contextUsage = bindRuntimeRef((runtime) => runtime.contextUsage)
  const contextCompacting = bindRuntimeRef((runtime) => runtime.contextCompacting)
  const contextCompactionActivities = computed(() => activeRuntime.value.contextCompactionActivities.value)
  const replyBatches = bindRuntimeRef((runtime) => runtime.replyBatches)
  const learnedSkills = computed(() => activeRuntime.value.learnedSkills.value)
  const currentBatchId = bindRuntimeRef((runtime) => runtime.currentBatchId)
  const pendingPlanConfirmation = bindRuntimeRef((runtime) => runtime.pendingPlanConfirmation)
  const pendingEditMessageId = bindRuntimeRef((runtime) => runtime.pendingEditMessageId)
  const pendingQuestions = bindRuntimeRef((runtime) => runtime.pendingQuestions)
  const pendingSecret = computed(() => {
    for (const batch of replyBatches.value) {
      for (const item of batch.toolCalls) {
        if (item.toolName !== SECRET_TOOL || item.status !== 'pending') continue
        const request = parseSecretRequest(item.params)
        if (request) return { toolCallId: item.toolCallId, request }
      }
    }
    return null
  })
  const isSocketReady = computed(() => activeRuntime.value.isSocketReady.value)
  const pendingApprovalToolCallIds = computed(() => activeRuntime.value.pendingApprovalToolCallIds.value)
  const latestEditableUserMessageId = computed(() => activeRuntime.value.latestEditableUserMessageId.value)
  const rollingBackMessage = computed(() => activeRuntime.value.rollingBackMessage.value)
  const isEditableUserMessage = (message: MessageItem) => activeRuntime.value.isEditableUserMessage(message)
  const resetSessionRuntimeState = (...args: Parameters<ReturnType<typeof createSessionRuntime>['resetSessionRuntimeState']>) => activeRuntime.value.resetSessionRuntimeState(...args)
  const clearPromptSuggestion = (...args: Parameters<ReturnType<typeof createSessionRuntime>['clearPromptSuggestion']>) => activeRuntime.value.clearPromptSuggestion(...args)
  const clearContextUsage = (...args: Parameters<ReturnType<typeof createSessionRuntime>['clearContextUsage']>) => activeRuntime.value.clearContextUsage(...args)
  const refreshContextUsage = (...args: Parameters<ReturnType<typeof createSessionRuntime>['refreshContextUsage']>) => activeRuntime.value.refreshContextUsage(...args)
  const compactContext = (...args: Parameters<ReturnType<typeof createSessionRuntime>['compactContext']>) => activeRuntime.value.compactContext(...args)
  const clearRuntimeTodos = (...args: Parameters<ReturnType<typeof createSessionRuntime>['clearRuntimeTodos']>) => activeRuntime.value.clearRuntimeTodos(...args)
  const applyRuntimeTodoUpdate = (...args: Parameters<ReturnType<typeof createSessionRuntime>['applyRuntimeTodoUpdate']>) => activeRuntime.value.applyRuntimeTodoUpdate(...args)
  const toggleTodoPanel = (...args: Parameters<ReturnType<typeof createSessionRuntime>['toggleTodoPanel']>) => activeRuntime.value.toggleTodoPanel(...args)
  const resetHistoryState = (...args: Parameters<ReturnType<typeof createSessionRuntime>['resetHistoryState']>) => activeRuntime.value.resetHistoryState(...args)
  const materializeMessages = (...args: Parameters<ReturnType<typeof createSessionRuntime>['materializeMessages']>) => activeRuntime.value.materializeMessages(...args)
  // History attachments only carry metadata; point their images at the retained bytes.
  const materializeHistory = (sessionId: string, items: Parameters<ReturnType<typeof createSessionRuntime>['materializeMessages']>[0]) =>
    withAttachmentPreviews(sessionId, materializeMessages(items))
  const rebuildReplyBatchesFromHistory = (...args: Parameters<ReturnType<typeof createSessionRuntime>['rebuildReplyBatchesFromHistory']>) => activeRuntime.value.rebuildReplyBatchesFromHistory(...args)
  const mergeReplyBatchesFromHistory = (...args: Parameters<ReturnType<typeof createSessionRuntime>['mergeReplyBatchesFromHistory']>) => activeRuntime.value.mergeReplyBatchesFromHistory(...args)
  const isStreamingMessage = (...args: Parameters<ReturnType<typeof createSessionRuntime>['isStreamingMessage']>) => activeRuntime.value.isStreamingMessage(...args)
  const isAssistantErrorMessage = (...args: Parameters<ReturnType<typeof createSessionRuntime>['isAssistantErrorMessage']>) => activeRuntime.value.isAssistantErrorMessage(...args)
  const isFailedUserMessage = (...args: Parameters<ReturnType<typeof createSessionRuntime>['isFailedUserMessage']>) => activeRuntime.value.isFailedUserMessage(...args)

  function setSessionPageSize(size: number) {
    sessionPageSize.value = Math.min(Math.max(size, 10), MAX_SESSION_PAGE_SIZE)
  }

  async function loadSessions(keepLoadedWindow = false) {
    const limit = keepLoadedWindow ? Math.max(sessionPageSize.value, sessions.value.length) : sessionPageSize.value
    hasMoreSessions.value = false
    const res = await sessionAPI.list({ limit, offset: 0 })
    sessions.value = res.sessions
    hasMoreSessions.value = res.hasMore
  }

  async function setSessionPinned(id: string, pinned: boolean) {
    const value = await sessionAPI.pin(id, pinned)
    sessionMetadata.set(id, value)
    if (searchSelection.value?.id === id) searchSelection.value = value
    sessions.value = sessions.value.map(session => session.id === id ? value : session)
    await loadSessions()
  }

  async function setSessionArchived(id: string, archived: boolean) {
    const value = await sessionAPI.archive(id, archived)
    sessionMetadata.set(id, value)
    if (searchSelection.value?.id === id) searchSelection.value = value
    sessions.value = sessions.value.map(session => session.id === id ? value : session)
    await loadSessions()
  }

  async function loadMoreSessions() {
    if (loadingMoreSessions.value || !hasMoreSessions.value) return
    loadingMoreSessions.value = true
    try {
      const res = await sessionAPI.list({
        limit: sessionPageSize.value,
        offset: sessions.value.length,
      })
      const existing = new Set(sessions.value.map((s) => s.id))
      const next = res.sessions.filter((s) => !existing.has(s.id))
      sessions.value = [...sessions.value, ...next]
      hasMoreSessions.value = res.hasMore
    } finally {
      loadingMoreSessions.value = false
    }
  }

  function appendUniqueMessages(items: MessageItem[]) {
    if (items.length === 0) return
    const existingIDs = new Set(messages.value.map((item) => item.id))
    const next = items.filter((item) => !existingIDs.has(item.id))
    if (next.length > 0) {
      messages.value = [...messages.value, ...next]
    }
  }

  function prependUniqueMessages(items: MessageItem[]) {
    if (items.length === 0) return
    const existingIDs = new Set(messages.value.map((item) => item.id))
    const next = items.filter((item) => !existingIDs.has(item.id))
    if (next.length > 0) {
      messages.value = [...next, ...messages.value]
    }
  }

  function resetToNewSession(workingDirectory?: string) {
    beginHistorySelection()
    searchSelection.value = undefined
    const alreadyDraft = !currentSessionId.value
    if (!alreadyDraft || draftRuntime.value.waiting.value || !socketEnabled) {
      releaseIdleSocket()
      draftRuntime.value.closeSocket()
      draftRuntime.value = createSessionRuntime()
    }
    currentSessionId.value = undefined
    if (socketEnabled && connectionStatus.value === 'disconnected') connectSocket()
    if (connectionStatus.value === 'connected') connectionError.value = ''
    if (workingDirectory !== undefined) rememberDraftWorkingDirectory(workingDirectory)
    else draftWorkingDirectory.value = window.localStorage.getItem('slimebot:last-working-directory') ?? ''
    messages.value = []
    clearContextUsage()
    resetSessionRuntimeState()
    resetHistoryState()
  }

  async function createSession() {
    const generation = beginHistorySelection()
    const runtime = draftRuntime.value
    searchSelection.value = undefined
    creatingSession.value = true
    try {
      const item = await sessionAPI.create(i18n.global.t('newSession') as string, draftWorkingDirectory.value)
      sessions.value = [item, ...sessions.value]
      sessionMetadata.set(item.id, item)
      if (generation !== historyGeneration) return undefined
      const browser = window.slimebotDesktop?.browser
      if (browser?.adoptDraft) {
        await browser.adoptDraft(item.id).catch(() => {})
        if (generation !== historyGeneration) {
          if (currentSessionId.value !== item.id) void browser.close(item.id).catch(() => {})
          return undefined
        }
      }
      runtime.sessionId.value = item.id
      sessionRuntimes.set(item.id, runtime)
      draftRuntime.value = createSessionRuntime()
      currentSessionId.value = item.id
      connectSocket()
      messages.value = []
      clearContextUsage()
      resetSessionRuntimeState()
      resetHistoryState()
      return item.id
    } finally {
      creatingSession.value = false
    }
  }

  async function selectSession(id: string, target?: ChatSearchHit, stillRequested = () => true): Promise<boolean> {
    const generation = beginHistorySelection()
    const { signal } = historyController
    loadingOlderHistory.value = false
    loadingNewerMessages.value = false
    const cached = sessionRuntimes.get(id)
    const rollbackRevision = cached?.historyRollbackRevision.value
    const latestCachedMessage = cached?.messages.value[cached.messages.value.length - 1]
    const preserveRuntime = () => cached && (cached.waiting.value || cached.contextCompacting.value || cached.backgroundTaskCount.value > 0 || cached.pendingPlanConfirmation.value || (latestCachedMessage && cached.assistantErrorIds.value.has(latestCachedMessage.id)))
    if (preserveRuntime() && cached && cached.messages.value.length > 0 &&
        (target?.messageId ? cached.messages.value.some(item => item.id === target.messageId) : !cached.hasNewerHistory.value)) {
      releaseIdleSocket(id)
      currentSessionId.value = id
      focusedMessageId.value = target?.messageId || ''
      searchSelection.value = sessionMetadata.get(id)
      connectSocket()
      markSessionRead(id)
      void refreshHistoryNav(id, signal)
      return true
    }
    try {
      const timing = measureSessionOpen()
      const progressive = !target?.messageId && !isMessagePlatformSessionId(id) && !preserveRuntime()
      const includeSession = !isMessagePlatformSessionId(id) || isRoutedPlatformSessionId(id)
      const [history, newer] = await Promise.all([
        sessionAPI.history(id, {
          includeSession: includeSession || undefined,
          compactTools: progressive || undefined,
          ...(target?.messageId
            ? { limit: INITIAL_HISTORY_PAGE_SIZE, before: target.createdAt, beforeSeq: target.seq! + 1 }
            : { limit: progressive ? FIRST_PAINT_MESSAGES : INITIAL_HISTORY_PAGE_SIZE }),
        }, signal),
        target?.messageId ? sessionAPI.history(id, {
          limit: INITIAL_HISTORY_PAGE_SIZE, after: target.createdAt, afterSeq: target.seq,
        }, signal) : undefined,
      ])
      if (signal.aborted) return false
      // Older local hosts ignore includeSession.
      const selected = includeSession ? history.session ?? await sessionAPI.get(id, signal) : undefined
      if (generation !== historyGeneration || !stillRequested()) return false
      if (rollbackRevision !== cached?.historyRollbackRevision.value) return selectSession(id, target, stillRequested)
      if (target?.messageId && !history.messages.some((item) => item.id === target.messageId)) {
        throw new Error('Search result no longer exists')
      }
      timing.received()
      if (progressive) prefetchHistoryHtml(id, history, sessionAPI.getHtmlRender)
      releaseIdleSocket(id)
      if (selected) {
        sessionMetadata.set(id, selected)
        const listItem = sessions.value.find((session) => session.id === id)
        if (listItem) listItem.acpAgentId = selected.acpAgentId
      }
      currentSessionId.value = id
      // Search may load an older page while the live reply continues. Keep its runtime intact.
      if (preserveRuntime() && cached) {
        if (!target?.messageId) {
          if (cached.hasNewerHistory.value) {
            const firstSeq = history.messages[0]?.seq
            if (firstSeq !== undefined) {
              cached.messages.value = cached.messages.value.filter(item => item.seq === undefined || item.seq >= firstSeq)
              const retained = new Set(cached.messages.value.map(item => item.id))
              cached.replyBatches.value = cached.replyBatches.value.filter(batch => retained.has(batch.assistantMessageId))
            }
          }
          mergeLiveSessionHistory(cached, id, history)
          hasNewerHistory.value = false
        }
        else {
          prependUniqueMessages(materializeHistory(id, history.messages))
          mergeReplyBatchesFromHistory(id, history, 'prepend')
        }
        if (newer) {
          prependUniqueMessages(materializeHistory(id, newer.messages))
          mergeReplyBatchesFromHistory(id, newer, 'prepend')
        }
        hasMoreHistory.value = history.hasMore
        focusedMessageId.value = target?.messageId || ''
        searchSelection.value = selected
        connectSocket()
        markSessionRead(id)
        return true
      }
      messages.value = materializeHistory(id, history.messages)
      clearContextUsage()
      resetHistoryState()
      hasMoreHistory.value = history.hasMore
      focusedMessageId.value = target?.messageId || ''
      hasNewerHistory.value = newer?.hasMore || false
      searchSelection.value = selected
      resetSessionRuntimeState(true)
      rebuildReplyBatchesFromHistory(id, history)
      const runtime = activeRuntime.value
      const revision = runtime.historyRollbackRevision.value
      if (progressive && history.hasMore && history.messages.length) recentHistoryFill.value = 'pending'
      if (history.messages.length) timing.render(signal, () => {
        if (recentHistoryFill.value !== 'pending') return
        scheduleHistoryFill(signal, () => {
          if (currentSessionId.value !== id || runtime.historyRollbackRevision.value !== revision ||
              runtime.waiting.value || !hasMoreHistory.value || loadingOlderHistory.value ||
              focusedMessageId.value || hasNewerHistory.value) return 0
          if (historyViewportNeedsFill && !historyViewportNeedsFill()) return 0
          return INITIAL_HISTORY_PAGE_SIZE - messages.value.length
        }, loadOlderMessages, () => {
          if (!signal.aborted) recentHistoryFill.value = 'complete'
        })
      })
      connectSocket()
      markSessionRead(id)
      void refreshHistoryNav(id, signal)
      if (newer) {
        appendUniqueMessages(materializeHistory(id, newer.messages))
        mergeReplyBatchesFromHistory(id, newer, 'append')
      }
      return true
    } catch (error) {
      if (generation !== historyGeneration || !stillRequested()) return false
      // Message-platform session may have no DB row before the first platform message; show read-only empty state first.
      if (isMessagePlatformSessionId(id) && !target?.messageId) {
        releaseIdleSocket(id)
        currentSessionId.value = id
        messages.value = []
        clearContextUsage()
        resetSessionRuntimeState()
        resetHistoryState()
        return true
      }
      throw Object.assign(new Error('load session history failed'), { cause: error })
    }
  }

  async function loadOlderMessages(limit?: number) {
    const generation = historyGeneration
    const runtime = activeRuntime.value
    const revision = runtime.historyRollbackRevision.value
    const sessionId = currentSessionId.value
    const first = messages.value[0]
    const loading = activeRuntime.value.loadingOlderHistory
    if (!sessionId || !first || typeof first.seq !== 'number' || !hasMoreHistory.value || loading.value)
      return false
    loading.value = true
    try {
      const history = await sessionAPI.history(sessionId, {
        limit: clampOlderHistoryPageSize(limit),
        compactTools: !isMessagePlatformSessionId(sessionId) || undefined,
        before: first.createdAt,
        beforeSeq: first.seq,
      }, historyController.signal)
      if (currentSessionId.value !== sessionId || generation !== historyGeneration || revision !== runtime.historyRollbackRevision.value || messages.value[0]?.id !== first.id) return false
      prependUniqueMessages(materializeHistory(sessionId, history.messages))
      hasMoreHistory.value = history.hasMore
      mergeReplyBatchesFromHistory(sessionId, history, 'prepend')
      return messages.value[0]?.id !== first.id
    } catch (error) {
      if (generation !== historyGeneration) return false
      throw error
    } finally {
      if (generation === historyGeneration && revision === runtime.historyRollbackRevision.value) loading.value = false
    }
  }

  async function loadNewMessagesForSession(sessionId: string, fromBackgroundSnapshot = false) {
    const generation = historyGeneration
    const runtime = activeRuntime.value
    const revision = runtime.historyRollbackRevision.value
    const activeSessionID = currentSessionId.value
    if (!activeSessionID || activeSessionID !== sessionId || loadingNewerMessages.value) return false
    loadingNewerMessages.value = true
    try {
      const latest = messages.value[messages.value.length - 1]
      if (latest && typeof latest.seq !== 'number') return false
      if (!latest && !fromBackgroundSnapshot) return false
      const history = await sessionAPI.history(sessionId, latest
        ? { limit: 50, after: latest.createdAt, afterSeq: latest.seq }
        : { limit: INITIAL_HISTORY_PAGE_SIZE }, historyController.signal)
      if (currentSessionId.value !== sessionId || generation !== historyGeneration || revision !== runtime.historyRollbackRevision.value) return false
      if (latest) hasNewerHistory.value = history.hasMore
      else hasMoreHistory.value = history.hasMore
      if (fromBackgroundSnapshot && (runtime.waiting.value || messages.value[messages.value.length - 1]?.id !== latest?.id)) {
        mergeLiveSessionHistory(runtime, sessionId, history)
      } else {
        appendUniqueMessages(materializeHistory(sessionId, history.messages))
        mergeReplyBatchesFromHistory(sessionId, history, 'append')
      }
      void refreshHistoryNav(sessionId)
      return history.messages.length > 0
    } catch (error) {
      if (generation !== historyGeneration) return false
      throw error
    } finally {
      if (generation === historyGeneration && revision === runtime.historyRollbackRevision.value) loadingNewerMessages.value = false
    }
  }

  async function ensureSessionReady() {
    if (currentSessionId.value) return currentSessionId.value
    if (creatingSession.value) return undefined
    return createSession()
  }

  function setSessionACPBinding(sessionId: string, agentId?: string) {
    const item = sessions.value.find((session) => session.id === sessionId)
    if (item) item.acpAgentId = agentId || undefined
    const metadata = sessionMetadata.get(sessionId)
    if (metadata) metadata.acpAgentId = agentId || undefined
  }

  function toMessageAttachments(items: UploadedAttachmentItem[], sourceFiles: File[] = []): MessageAttachmentItem[] {
    return items.map((item, idx) => {
      const source = sourceFiles[idx]
      const previewUrl = source && isImageFile(source) && typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function'
        ? URL.createObjectURL(source)
        : undefined
      return {
        id: item.id,
        name: item.name,
        ext: item.ext,
        sizeBytes: item.sizeBytes,
        mimeType: item.mimeType,
        category: item.category,
        iconType: item.iconType,
        ...(item.contentHash ? { contentHash: item.contentHash } : {}),
        ...(item.path ? { path: item.path } : {}),
        ...(previewUrl ? { previewUrl } : {}),
      }
    })
  }

  async function sendMessage(content: string, modelId: string, files: File[] = [], thinkingLevel: string = 'off', subagentModelId: string = '') {
    const trimmed = content.trim()
    if (!trimmed && files.length === 0) return false
    const current = activeRuntime.value
    if (current.rollingBackMessage.value) return false
    if (current.waiting.value) {
      const sessionId = currentSessionId.value
      if (!sessionId || !current.activeTurnId.value || files.length > 0) return false
      return current.ws.sendSteering(trimmed, sessionId, current.activeTurnId.value, createClientId())
    }
    if (!modelId) {
      activeRuntime.value.connectionError.value = 'modelId is required'
      activeRuntime.value.pushFailedUserMessage(trimmed)
      return false
    }
    if (!currentSessionId.value && !draftRuntime.value.isSocketReady.value) {
      draftRuntime.value.connectionError.value = 'socket is not connected'
      draftRuntime.value.pushFailedUserMessage(trimmed)
      return false
    }
    const sessionId = await ensureSessionReady()
    if (!sessionId) return false
    const runtime = sessionRuntimes.get(sessionId)
    if (!runtime) return false
    if (runtime.waiting.value || runtime.rollingBackMessage.value) return false
    if (runtime.hasNewerHistory.value) {
      const revision = runtime.historyRollbackRevision.value
      await selectSession(sessionId)
      if (runtime.waiting.value || runtime.rollingBackMessage.value || revision !== runtime.historyRollbackRevision.value) return false
    }
    runtime.focusedMessageId.value = ''
    if (!runtime.isSocketReady.value) {
      runtime.connectionError.value = 'socket is not connected'
      runtime.pushFailedUserMessage(trimmed)
      return false
    }
    const usePlanMode = planMode.value
    runtime.clearPromptSuggestion()
    runtime.waiting.value = true
    unreadSessionIds.value.delete(sessionId)
    try {
      const uploaded = files.length > 0 ? (await sessionAPI.uploadAttachments(sessionId, files)).items || [] : []
      const acpAgentId = acpAgentIdFromEngine(modelId)
      const submissionId = createClientId()
      const sent = runtime.ws.send(trimmed, sessionId, modelId, uploaded.map((item) => item.id), thinkingLevel, usePlanMode, subagentModelId, acpAgentId, submissionId)
      if (!sent) {
        runtime.waiting.value = false
        runtime.connectionError.value = 'socket is not connected'
        runtime.pushFailedUserMessage(trimmed)
        return false
      }
      runtime.messages.value.push({
        id: submissionId, clientSubmissionId: submissionId, sessionId, role: 'user', content: trimmed,
        attachments: toMessageAttachments(uploaded, files), createdAt: new Date().toISOString(),
      })
      runtime.beginAwaitingReply(sessionId)
      setSessionACPBinding(sessionId, acpAgentId)
      return true
    } catch (error) {
      runtime.waiting.value = false
      throw error
    }
  }

  async function sendEditedMessage(messageId: string, content: string, modelId: string, thinkingLevel: string = 'off', subagentModelId: string = '') {
    const sessionId = currentSessionId.value
    const trimmed = content.trim()
    if (rollingBackMessage.value || isMessagePlatformSessionId(sessionId) || !trimmed || !messageId || messageId !== latestEditableUserMessageId.value) {
      return false
    }
    if (!modelId) {
      connectionError.value = 'modelId is required'
      return false
    }
    if (!sessionId || !isSocketReady.value) {
      connectionError.value = 'socket is not connected'
      return false
    }
    const acpAgentId = acpAgentIdFromEngine(modelId)
    const sent = activeRuntime.value.ws.sendEdit(messageId, trimmed, sessionId, modelId, thinkingLevel, planMode.value, subagentModelId, acpAgentId)
    if (!sent) {
      connectionError.value = 'socket is not connected'
      return false
    }
    setSessionACPBinding(sessionId, acpAgentId)
    activeRuntime.value.clearPromptSuggestion()
    pendingEditMessageId.value = messageId
    activeRuntime.value.beginAwaitingReply(sessionId)
    streamingStarted.value = false
    return true
  }

  async function rollbackMessageForEdit(messageId: string) {
    const sessionId = currentSessionId.value
    if (!sessionId || !messageId || isMessagePlatformSessionId(sessionId)) return null
    const result = await activeRuntime.value.rollbackMessageForEdit(messageId)
    if (!result) return null
    void refreshHistoryNav(sessionId)
    void loadSessions(true).catch(() => {})
    return result
  }

  function stopBackgroundTasks() {
    return !!currentSessionId.value && activeRuntime.value.ws.cancelBackground(currentSessionId.value)
  }

  async function stopBackgroundTask(taskId: string) {
    if (!taskId) return false
    const runtime = activeRuntime.value
    try {
      await sessionAPI.stopBackgroundTask(taskId)
      runtime.removeBackgroundTask(taskId)
      return true
    } catch {
      return false
    }
  }

  function stopCurrentResponse() {
    const sessionId = currentSessionId.value
    if (!sessionId || !waiting.value) return false
    return activeRuntime.value.ws.sendStop(sessionId)
  }

  function approveToolCall(toolCallId: string, approved: boolean) {
    const batch = replyBatches.value.find((group) => group.toolCalls.some((tc) => tc.toolCallId === toolCallId))
    if (!batch || !activeRuntime.value.ws.sendToolApproval(toolCallId, approved, undefined, currentSessionId.value)) return
    markToolApprovalDecision(batch.toolCalls, toolCallId, approved)
  }

  function approveAllPendingToolCalls() {
    for (const toolCallId of pendingApprovalToolCallIds.value) {
      approveToolCall(toolCallId, true)
    }
  }

  function rejectAllPendingToolCalls() {
    for (const toolCallId of pendingApprovalToolCallIds.value) {
      approveToolCall(toolCallId, false)
    }
  }

  function submitQuestionAnswers(toolCallId: string, answers: string) {
    const batch = replyBatches.value.find((group) => group.toolCalls.some((tc) => tc.toolCallId === toolCallId))
    const item = batch?.toolCalls.find((tc) => tc.toolCallId === toolCallId)
    if (item) {
      item.status = 'executing'
    }
    activeRuntime.value.ws.sendToolApproval(toolCallId, true, answers, currentSessionId.value)
    pendingQuestions.value = null
  }

  function submitSecret(toolCallId: string, values: SecretValues | null) {
    const item = replyBatches.value.flatMap((batch) => batch.toolCalls)
      .find((call) => call.toolCallId === toolCallId && call.toolName === SECRET_TOOL && call.status === 'pending')
    const sessionId = currentSessionId.value
    if (!item || !sessionId || !activeRuntime.value.ws.sendSecret(toolCallId, sessionId, values)) return false
    item.status = 'executing'
    return true
  }

  function cancelQuestionAnswers(toolCallId: string) {
    const batch = replyBatches.value.find((group) => group.toolCalls.some((tc) => tc.toolCallId === toolCallId))
    const item = batch?.toolCalls.find((tc) => tc.toolCallId === toolCallId)
    if (item) {
      item.status = 'executing'
    }
    const questions = pendingQuestions.value?.questions ?? parseAskQuestionsQuestions(item?.params?.questions) ?? []
    const nullAnswers = JSON.stringify(
      questions.map((q) => ({ questionId: q.id, selectedOption: -2, customAnswer: '' })),
    )
    activeRuntime.value.ws.sendToolApproval(toolCallId, true, nullAnswers, currentSessionId.value)
    pendingQuestions.value = null
  }

  function disconnectSocket() {
    beginHistorySelection()
    socketEnabled = false
    suspendedRuntimes.clear()
    for (const runtime of sessionRuntimes.values()) runtime.closeSocket()
    sessionRuntimes.clear()
    sessionMetadata.clear()
    historyReloads.clear()
    draftRuntime.value.closeSocket()
    draftRuntime.value = createSessionRuntime()
    unreadSessionIds.value.clear()
  }

  function togglePlanMode() {
    planMode.value = !planMode.value
  }

  function approvePlan(modelId: string, displayContent: string) {
    if (rollingBackMessage.value || !pendingPlanConfirmation.value || !isSocketReady.value) return
    const { planId } = pendingPlanConfirmation.value
    const sessionId = currentSessionId.value
    if (!sessionId) return
    if (pendingPlanConfirmation.value.sessionId !== sessionId) return
    planMode.value = false
    const visibleContent = displayContent.trim() || (i18n.global.t('planExecuteUserMessage') as string)
    if (activeRuntime.value.ws.sendPlanApprove(planId, sessionId, modelId, visibleContent)) {
      activeRuntime.value.clearPromptSuggestion()
      activeRuntime.value.beginAwaitingReply(sessionId)
      unreadSessionIds.value.delete(sessionId)
      pendingPlanConfirmation.value = null
    }
  }

  function rejectPlan() {
    if (rollingBackMessage.value || !pendingPlanConfirmation.value || !isSocketReady.value) return
    const { planId } = pendingPlanConfirmation.value
    const sessionId = currentSessionId.value
    if (!sessionId) return
    if (pendingPlanConfirmation.value.sessionId !== sessionId) return
    activeRuntime.value.ws.sendPlanReject(planId, sessionId)
    pendingPlanConfirmation.value = null
  }

  function dismissPlanConfirmation() {
    pendingPlanConfirmation.value = null
  }

  return {
    sessions,
    runningSessionIds,
    unreadSessionIds,
    setChatViewActive,
    markSessionRead,
    deleteSession,
    draftWorkingDirectory,
    currentWorkingDirectory,
    creatingSession,
    setDraftWorkingDirectory,
    sessionPageSize,
    setSessionPageSize,
    currentSessionId,
    liveManualApproval,
    isSessionVisible,
    messages,
    pendingAssistantMessage: bindRuntimeRef((runtime) => runtime.pendingAssistantMessage),
    historyNavItems,
    waiting,
    streamingStarted,
    modelRetry,
    mcpWarnings,
    dismissMCPWarning: () => activeRuntime.value.dismissMCPWarning(),
    hasMoreHistory,
    recentHistoryFill,
    setHistoryViewportNeedsFill,
    loadingOlderHistory,
    connectionStatus,
    connectionRequested,
    appClosing,
    setAppClosing,
    isSocketReady,
    isAssistantErrorMessage,
    isStreamingMessage,
    latestEditableUserMessageId,
    isEditableUserMessage,
    rollingBackMessage,
    isFailedUserMessage,
    replyBatches,
    learnedSkills,
    currentBatchId,
    loadSessions,
    setSessionPinned,
    setSessionArchived,
    loadMoreSessions,
    hasMoreSessions,
    loadingMoreSessions,
    searchSelection,
    focusedMessageId,
    hasNewerHistory,
    loadingNewerMessages,
    resetToNewSession,
    createSession,
    selectSession,
    loadOlderMessages,
    loadNewMessagesForSession,
    connectSocket,
    ensureSessionReady,
    activeTurnId: computed(() => activeRuntime.value.activeTurnId.value),
    backgroundTasks: computed(() => activeRuntime.value.backgroundTaskList.value),
    backgroundTaskCount: computed(() => activeRuntime.value.backgroundTaskCount.value),
    stopBackgroundTasks,
    stopBackgroundTask,
    sendMessage,
    sendEditedMessage,
    rollbackMessageForEdit,
    stopCurrentResponse,
    approveToolCall,
    disconnectSocket,
    planMode,
    planGenerating,
    togglePlanMode,
    pendingPlanConfirmation,
    pendingApprovalToolCallIds,
    approvePlan,
    rejectPlan,
    dismissPlanConfirmation,

    pendingQuestions,
    approveAllPendingToolCalls,
    rejectAllPendingToolCalls,
    submitQuestionAnswers,
    pendingSecret,
    submitSecret,
    cancelQuestionAnswers,
    runtimeTodos,
    runtimeTodoNote,
    runtimeTodoUpdatedAt,
    todoPanelOpen,
    promptSuggestion,
    clearPromptSuggestion,
    contextUsage,
    contextCompacting,
    contextCompactionActivities,
    refreshContextUsage,
    clearContextUsage,
    compactContext,
    applyRuntimeTodoUpdate,
    clearRuntimeTodos,
    toggleTodoPanel,
  }
})
