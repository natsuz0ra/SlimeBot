import { computed, ref } from 'vue'

import { ChatSocket, type BackgroundTaskData, type ConnectionStatus, type ContextUsageData, type RuntimeTodoItem, type TodoUpdateData } from '@/api/chatSocket'
import { sessionAPI } from '@/api/chat'
import { isMessagePlatformSessionId } from '@/utils/messagePlatformSessions'
import type { HistoryNavItem, MessageItem, SessionHistoryPayload } from '@/api/chat'
import { i18n } from '@/i18n'
import { buildReplyBatchesFromHistory, type AssistantReplyBatch } from '@/utils/replyBatchBuilder'
import { describeChatWSDiagnostic, type SkillLearningActivity, type TurnMetrics } from '../../../shared/chat-protocol/events.js'
import { isModelRetryScope } from '../../../shared/chat-protocol/dispatch.js'
import { getBatchApprovalToolCallIds, isNewManualApproval } from '@/utils/toolApprovals'
import { materializeStoppedMessages } from '@/utils/chatMessages'
import { withAttachmentPreviews } from '@/utils/attachmentPreviews'
import { canEditUserMessage, findLatestEditableUserMessageId, rollbackMessagesFromUserMessage } from '@/utils/messageEditing'
import { createClientId } from '@/utils/uuid'
import { useToast } from '@/composables/useToast'
import { captureReplyPosition, loadCompletedCompactions, saveCompletedCompactions, type ContextCompactionActivity } from '@/utils/contextCompactionTimeline'
import { omitTodoUpdateTimeline } from '@/utils/replyActivity'
import {
  reduceChatRuntimeChunks,
  reduceChatRuntimeEvent,
  type ChatRuntimeChunkEvent,
  type ChatRuntimeEvent,
  type ChatRuntimeReducerDeps,
  type ChatRuntimeState,
} from './chatSessionReducer'

export function createChatSessionRuntime(sessionId: string | undefined, callbacks: {
  onCompleted: (id: string) => void
  onTitle: (id: string, title: string) => void
  onSessionsChanged: () => Promise<void>
  onBackgroundSnapshot: (id: string) => void
  onBackgroundIdle: (id: string) => void
  onReconnect: (id: string) => void
  onSessionSync: (id: string) => void
  onManualApproval: (sessionId: string, tool: import('@/api/chat').ToolCallItem) => void
  onLiveReply?: (sessionId: string, answer: string) => void
}) {
  const currentSessionId = ref(sessionId)
  const focusedMessageId = ref('')
  const hasNewerHistory = ref(false)
  const connectionRequested = ref(false)
  const messages = ref<MessageItem[]>([])
  const learnedSkills = ref(new Map<string, SkillLearningActivity>())
  const historyNavItems = ref<HistoryNavItem[]>([])
  const TERMINAL_BACKGROUND_STATUSES = new Set(['completed', 'finished', 'failed', 'stopped', 'interrupted'])
  const backgroundTasks = ref<Record<string, BackgroundTaskData>>({})
  const backgroundTaskList = computed(() => Object.values(backgroundTasks.value))
  const backgroundTaskCount = computed(() => backgroundTaskList.value.length)
  const turnBatches = new Map<string, string>()
  const completedMetrics = new Map<string, TurnMetrics>()
  const notifiedApprovals = new Set<string>()
  let approvalTurnId = ''
  const activeTurnId = ref('')
  const waiting = ref(false)
  const streamingStarted = ref(false)
  const modelRetries = ref<ChatRuntimeState['modelRetries']>([])
  const mcpWarnings = ref<ChatRuntimeState['mcpWarnings']>([])
  const modelRetry = computed(() => modelRetries.value[modelRetries.value.length - 1] ?? null)
  const hasMoreHistory = ref(false)
  const loadingOlderHistory = ref(false)
  const loadingNewerMessages = ref(false)
  const connectionStatus = ref<ConnectionStatus>('disconnected')
  const connectionError = ref('')
  const planGenerating = ref(false)
  const isSocketReady = computed(() => connectionStatus.value === 'connected')
  const runtimeTodos = ref<RuntimeTodoItem[]>([])
  const runtimeTodoNote = ref('')
  const runtimeTodoUpdatedAt = ref<number>()
  const todoPanelOpen = ref(false)
  const promptSuggestion = ref('')
  const contextUsage = ref<ContextUsageData | null>(null)
  const compactedUntilSeq = ref(0)
  const contextCompacting = ref(false)
  const contextCompactionActivities = ref(loadCompletedCompactions(sessionId))
  let pendingCompactionCompletion: ContextCompactionActivity | undefined
  let manualCompactionActivity: ContextCompactionActivity | undefined
  const toast = useToast()

  const replyBatches = ref<AssistantReplyBatch[]>([])
  const currentBatchId = ref<string>('')
  const assistantErrorIds = ref(new Set<string>())
  const failedUserMessageIds = ref(new Set<string>())
  const pendingPlanConfirmation = ref<ChatRuntimeState['pendingPlanConfirmation']>(null)
  const pendingApprovalToolCallIds = computed(() => replyBatches.value.flatMap((batch) => getBatchApprovalToolCallIds(batch.toolCalls)))
  const pendingEditMessageId = ref('')
  const pendingAssistantMessage = ref<MessageItem | null>(null)
  const rollingBackMessage = ref(false)
  const historyRollbackRevision = ref(0)
  const latestEditableUserMessageId = computed(() => {
    if (isMessagePlatformSessionId(currentSessionId.value) || pendingEditMessageId.value || hasNewerHistory.value) return ''
    return findLatestEditableUserMessageId(messages.value, waiting.value, failedUserMessageIds.value, compactedUntilSeq.value)
  })
  const pendingQuestions = ref<ChatRuntimeState['pendingQuestions']>(null)

  const ws = new ChatSocket()
  let reconnecting = false
  let watchedSince = 0
  let bufferedChunks: ChatRuntimeChunkEvent[] = []
  let bufferedChunkFrame: number | null = null

  function flushBufferedChunks() {
    if (bufferedChunkFrame !== null && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(bufferedChunkFrame)
    }
    bufferedChunkFrame = null
    if (bufferedChunks.length === 0) return
    const pending = bufferedChunks
    bufferedChunks = []
    applyRuntimeState(reduceChatRuntimeChunks(runtimeState(), pending, reducerDeps))
  }

  function queueChunk(event: ChatRuntimeChunkEvent) {
    if (event.type === 'chunk' && !event.chunk) return
    const resumesRetry = modelRetries.value.some(retry => isModelRetryScope(retry, 'data' in event ? event.data : {}))
    if (resumesRetry || typeof requestAnimationFrame !== 'function') {
      applyRuntimeEvent(event)
      return
    }
    // Only merge adjacent chunks, since text and plan chunks can close an open thinking entry.
    const last = bufferedChunks[bufferedChunks.length - 1]
    if (last?.type === event.type && 'chunk' in last && 'chunk' in event) {
      last.chunk += event.chunk
    } else if (last?.type === event.type && 'data' in last && 'data' in event
      && last.data.parentToolCallId === event.data.parentToolCallId && last.data.subagentRunId === event.data.subagentRunId) {
      if (event.data.content) {
        last.data = last.data.content
          ? { ...last.data, content: last.data.content + event.data.content }
          : event.data
      }
    } else {
      bufferedChunks.push(event)
    }
    if (bufferedChunkFrame !== null) return
    bufferedChunkFrame = requestAnimationFrame(() => {
      bufferedChunkFrame = null
      flushBufferedChunks()
    })
  }

  function resetSessionRuntimeState(preserveCompletedCompactions = false) {
    flushBufferedChunks()
    turnBatches.clear()
    replyBatches.value = []
    currentBatchId.value = ''
    modelRetries.value = []
    mcpWarnings.value = []
    assistantErrorIds.value.clear()
    failedUserMessageIds.value.clear()
    pendingQuestions.value = null
    pendingEditMessageId.value = ''
    pendingAssistantMessage.value = null
    contextCompactionActivities.value = preserveCompletedCompactions
      ? contextCompactionActivities.value.filter(activity => activity.state === 'completed')
      : []
    pendingCompactionCompletion = undefined
    manualCompactionActivity = undefined
    clearRuntimeTodos()
    clearPromptSuggestion()
  }

  function clearPromptSuggestion() {
    promptSuggestion.value = ''
  }

  function beginAwaitingReply(sessionId: string) {
    pendingAssistantMessage.value = {
      id: createClientId(), sessionId, role: 'assistant', content: '', createdAt: new Date().toISOString(),
    }
    waiting.value = true
  }

  function isEditableUserMessage(message: MessageItem) {
    const sessionId = currentSessionId.value
    return !!sessionId && message.id === latestEditableUserMessageId.value && canEditUserMessage(message, {
      sessionId,
      waiting: waiting.value,
      compactedUntilSeq: compactedUntilSeq.value,
      failedUserMessageIds: failedUserMessageIds.value,
    })
  }

  async function rollbackMessageForEdit(messageId: string) {
    const sessionId = currentSessionId.value
    const target = messages.value.find((item) => item.id === messageId)
    if (!sessionId || rollingBackMessage.value || !target || !isEditableUserMessage(target)) return null

    rollingBackMessage.value = true
    try {
      const result = await sessionAPI.rollbackMessage(sessionId, messageId)
      flushBufferedChunks()
      historyRollbackRevision.value++
      const rolledBack = rollbackMessagesFromUserMessage(messages.value, replyBatches.value, result.messageId)
      const keptMessages = rolledBack?.messages ?? messages.value.filter((item) => typeof item.seq === 'number' && item.seq < result.seq)
      const keptIds = new Set(keptMessages.map((item) => item.id))
      const removedIds = new Set(messages.value.filter(item => !keptIds.has(item.id)).map(item => item.persistedId ?? item.id))
      messages.value = keptMessages
      contextCompactionActivities.value = contextCompactionActivities.value.filter(activity =>
        !activity.afterMessageId || !removedIds.has(activity.afterMessageId))
      saveCompletedCompactions(sessionId, contextCompactionActivities.value)
      replyBatches.value = rolledBack?.replyBatches ?? replyBatches.value.filter((batch) => keptIds.has(batch.assistantMessageId))
      currentBatchId.value = ''
      turnBatches.clear()
      pendingEditMessageId.value = ''
      pendingPlanConfirmation.value = null
      pendingQuestions.value = null
      planGenerating.value = false
      clearRuntimeTodos()
      clearPromptSuggestion()
      clearContextUsage()
      hasNewerHistory.value = false
      focusedMessageId.value = ''
      loadingOlderHistory.value = false
      loadingNewerMessages.value = false
      assistantErrorIds.value = new Set([...assistantErrorIds.value].filter(id => keptIds.has(id)))
      failedUserMessageIds.value = new Set([...failedUserMessageIds.value].filter(id => keptIds.has(id)))
      historyNavItems.value = historyNavItems.value.filter((item) => item.seq < result.seq)
      if (keptMessages.length === 0 && result.seq > 1) {
        // The target may be the first item of a paginated history window.
        const history = await sessionAPI.history(sessionId).catch(() => null)
        if (history && messages.value.length === 0) {
          messages.value = withAttachmentPreviews(sessionId, materializeMessages(history.messages))
          hasMoreHistory.value = history.hasMore
          rebuildReplyBatchesFromHistory(sessionId, history)
        }
      }
      return { content: result.content }
    } finally {
      rollingBackMessage.value = false
    }
  }

  function clearContextUsage() {
    contextUsage.value = null
  }

  function updateCompactedUntilSeq(seq = 0) {
    // Editing cannot truncate compressed history. An older response may arrive after live compaction.
    compactedUntilSeq.value = Math.max(compactedUntilSeq.value, seq)
  }

  function applyContextUsage(usage: ContextUsageData, sessionId?: string) {
    const targetSessionId = sessionId || usage.sessionId
    if (!targetSessionId || targetSessionId !== currentSessionId.value) return
    updateCompactedUntilSeq(usage.compactedUntilSeq)
    if (usage.state === 'compacting') {
      startContextCompactionActivity()
    } else {
      const active = activeContextCompactionActivity()
      // The server publishes usage before the matching completion event.
      if (active && usage.compactedAt && usage.compactedAt !== contextUsage.value?.compactedAt) {
        pendingCompactionCompletion = { ...active, compactedAt: usage.compactedAt }
      }
      removeContextCompactionActivity(active)
    }
    contextUsage.value = { ...usage, sessionId: targetSessionId }
  }

  function activeContextCompactionActivity() {
    return contextCompactionActivities.value.find(activity => activity.state === 'compacting')
  }

  function newContextCompactionActivity(inTurn: boolean): ContextCompactionActivity {
    flushBufferedChunks()
    const batch = inTurn ? getCurrentBatch() : undefined
    const assistantIndex = batch ? messages.value.findIndex(message => message.id === batch.assistantMessageId) : -1
    const replyPosition = batch && assistantIndex >= 0
      ? captureReplyPosition(omitTodoUpdateTimeline(batch.timeline, batch.toolCalls))
      : undefined
    const index = assistantIndex < 0 ? messages.value.length - 1 : assistantIndex - (replyPosition ? 0 : 1)
    const message = messages.value[index]
    return { id: createClientId(), afterMessageId: message?.persistedId ?? message?.id, state: 'compacting',
      ...(replyPosition ? { replyPosition } : {}) }
  }

  function startContextCompactionActivity() {
    const active = activeContextCompactionActivity()
    if (active) return active
    if (!contextCompacting.value) manualCompactionActivity = undefined
    const activity = newContextCompactionActivity(!contextCompacting.value)
    contextCompactionActivities.value.push(activity)
    return activity
  }

  function removeContextCompactionActivity(activity = activeContextCompactionActivity()) {
    if (!activity) return
    const index = contextCompactionActivities.value.findIndex(item => item.id === activity.id && item.state === 'compacting')
    if (index >= 0) contextCompactionActivities.value.splice(index, 1)
  }

  function completeContextCompactionActivity(usage: ContextUsageData, started?: ContextCompactionActivity) {
    const activities = contextCompactionActivities.value
    const compactedAt = usage.compactedAt
    if (compactedAt && activities.some(item => item.compactedAt === compactedAt)) return
    const priorCompletion = activities.find(item => item.id === started?.id && item.state === 'completed')
    if (priorCompletion && (!compactedAt || !priorCompletion.compactedAt)) {
      priorCompletion.compactedAt ||= compactedAt
      saveCompletedCompactions(currentSessionId.value, activities)
      return
    }

    const pending = pendingCompactionCompletion
    const activity = started ?? (pending && pending.compactedAt === compactedAt ? pending : activeContextCompactionActivity())
    if (pending?.id === activity?.id) pendingCompactionCompletion = undefined
    const completed: ContextCompactionActivity = {
      ...(activity ?? newContextCompactionActivity(usage.compactionReason !== 'manual' && usage.compactionReason !== 'idle')),
      ...(priorCompletion ? { id: createClientId() } : {}),
      state: 'completed', compactedAt,
    }
    const index = activities.findIndex(item => item.id === completed.id)
    if (index >= 0) activities[index] = completed
    else activities.push(completed)
    saveCompletedCompactions(currentSessionId.value, activities)
  }

  function replaceCompactionAnchor(previousId: string | undefined, persistedId: string) {
    if (!previousId || previousId === persistedId) return
    let updatedCompletion = false
    for (const activity of [...contextCompactionActivities.value, pendingCompactionCompletion, manualCompactionActivity]) {
      if (activity?.afterMessageId !== previousId) continue
      activity.afterMessageId = persistedId
      if (activity.state === 'completed') updatedCompletion = true
    }
    if (updatedCompletion) saveCompletedCompactions(currentSessionId.value, contextCompactionActivities.value)
  }

  function clearContextCompactionStatus() {
    pendingCompactionCompletion = undefined
    removeContextCompactionActivity()
    if (contextUsage.value?.state === 'compacting') contextUsage.value = { ...contextUsage.value, state: 'ready' }
  }

  async function refreshContextUsage(modelId: string) {
    const sessionId = currentSessionId.value
    const revision = historyRollbackRevision.value
    if (!sessionId || !modelId || isMessagePlatformSessionId(sessionId)) {
      clearContextUsage()
      return
    }
    try {
      const usage = await sessionAPI.contextUsage(sessionId, modelId)
      if (currentSessionId.value === sessionId && revision === historyRollbackRevision.value) {
        updateCompactedUntilSeq(usage.compactedUntilSeq)
        contextUsage.value = usage
      }
    } catch {
      if (revision === historyRollbackRevision.value) clearContextUsage()
    }
  }

  async function compactContext(modelId: string) {
    const sessionId = currentSessionId.value
    if (!sessionId || !modelId || isMessagePlatformSessionId(sessionId) || contextCompacting.value || waiting.value) return false
    contextCompacting.value = true
    const activity = startContextCompactionActivity()
    manualCompactionActivity = activity
    if (contextUsage.value) contextUsage.value = { ...contextUsage.value, state: 'compacting' }
    try {
      const { compacted, ...usage } = await sessionAPI.compactContext(sessionId, modelId)
      if (!compacted) manualCompactionActivity = undefined
      if (currentSessionId.value === sessionId) {
        updateCompactedUntilSeq(usage.compactedUntilSeq)
        contextUsage.value = { ...usage, state: 'ready' }
        if (compacted) {
          completeContextCompactionActivity(usage, activity)
          toast.success(i18n.global.t('contextCompactSuccess') as string)
        } else {
          toast.info(i18n.global.t('contextCompactNoop') as string)
        }
      }
      return compacted
    } catch {
      manualCompactionActivity = undefined
      if (currentSessionId.value === sessionId) {
        if (contextUsage.value) contextUsage.value = { ...contextUsage.value, state: 'ready' }
        toast.error(i18n.global.t('contextCompactFailed') as string)
      }
      return false
    } finally {
      removeContextCompactionActivity(activity)
      contextCompacting.value = false
    }
  }

  function clearRuntimeTodos() {
    runtimeTodos.value = []
    runtimeTodoNote.value = ''
    runtimeTodoUpdatedAt.value = undefined
    todoPanelOpen.value = false
  }

  function applyRuntimeTodoUpdate(update: TodoUpdateData, sessionId?: string) {
    if (!sessionId || sessionId !== currentSessionId.value) return
    const wasEmpty = runtimeTodos.value.length === 0
    runtimeTodos.value = update.items.map((item) => ({ ...item }))
    runtimeTodoNote.value = update.note || ''
    runtimeTodoUpdatedAt.value = parseSocketTimestamp(update.updatedAt)
    if (wasEmpty || runtimeTodos.value.length === 0) todoPanelOpen.value = runtimeTodos.value.length > 0
  }

  function toggleTodoPanel() {
    todoPanelOpen.value = !todoPanelOpen.value
  }

  function resetHistoryState() {
    hasMoreHistory.value = false
    hasNewerHistory.value = false
    focusedMessageId.value = ''
    loadingOlderHistory.value = false
    loadingNewerMessages.value = false
  }

  function getStoppedPlaceholderText() {
    return i18n.global.t('assistantStopped') as string
  }

  function materializeMessages(items: MessageItem[]): MessageItem[] {
    return materializeStoppedMessages(items, getStoppedPlaceholderText())
  }

  function historyBatches(sessionId: string, history: SessionHistoryPayload) {
    updateCompactedUntilSeq(history.compactedUntilSeq)
    return buildReplyBatchesFromHistory(sessionId, history).map(batch => ({
      ...batch, metrics: completedMetrics.get(batch.assistantMessageId),
    }))
  }

  function rebuildReplyBatchesFromHistory(sessionId: string, history: SessionHistoryPayload) {
    replyBatches.value = historyBatches(sessionId, history)
    currentBatchId.value = ''
  }

  function mergeReplyBatchesFromHistory(sessionId: string, history: SessionHistoryPayload, position: 'prepend' | 'append') {
    const incoming = historyBatches(sessionId, history)
    if (incoming.length === 0) return
    const existingAssistantIDs = new Set(replyBatches.value.map((item) => item.assistantMessageId))
    const filtered = incoming.filter((item) => !existingAssistantIDs.has(item.assistantMessageId))
    if (filtered.length === 0) return
    replyBatches.value = position === 'prepend' ? [...filtered, ...replyBatches.value] : [...replyBatches.value, ...filtered]
  }

  function getCurrentBatch() {
    if (!currentBatchId.value) return undefined
    return replyBatches.value.find((item) => item.id === currentBatchId.value)
  }

  function parseSocketTimestamp(value: string | undefined, fallback = Date.now()) {
    if (!value) return fallback
    const parsed = Date.parse(value)
    return Number.isFinite(parsed) ? parsed : fallback
  }

  function isStreamingMessage(messageId: string): boolean {
    return getCurrentBatch()?.assistantMessageId === messageId
  }

  function formatAssistantError(rawError: string) {
    return rawError.trim() || i18n.global.t('assistantReplyUnknownError')
  }

  function isAssistantErrorMessage(messageId: string) {
    return assistantErrorIds.value.has(messageId)
  }

  function markFailedUserMessage(messageId: string) {
    failedUserMessageIds.value.add(messageId)
  }

  function isFailedUserMessage(messageId: string) {
    return failedUserMessageIds.value.has(messageId)
  }

  function pushFailedUserMessage(content: string) {
    const sessionId = currentSessionId.value
    if (!sessionId) return
    const messageId = createClientId()
    messages.value.push({
      id: messageId,
      sessionId,
      role: 'user',
      content,
      createdAt: new Date().toISOString(),
    })
    markFailedUserMessage(messageId)
  }

  const reducerDeps: ChatRuntimeReducerDeps = {
    createId: createClientId,
    now: Date.now,
    formatAssistantError,
    stoppedPlaceholder: getStoppedPlaceholderText,
  }

  function runtimeState(): ChatRuntimeState {
    return {
      messages: messages.value,
      replyBatches: replyBatches.value,
      currentBatchId: currentBatchId.value,
      activeTurnId: activeTurnId.value,
      waiting: waiting.value,
      streamingStarted: streamingStarted.value,
      modelRetries: modelRetries.value,
      mcpWarnings: mcpWarnings.value,
      planGenerating: planGenerating.value,
      assistantErrorIds: assistantErrorIds.value,
      failedUserMessageIds: failedUserMessageIds.value,
      pendingQuestions: pendingQuestions.value,
      pendingPlanConfirmation: pendingPlanConfirmation.value,
      pendingEditMessageId: pendingEditMessageId.value,
    }
  }

  function applyRuntimeState(next: ChatRuntimeState) {
    if (messages.value !== next.messages) messages.value = next.messages
    if (replyBatches.value !== next.replyBatches) replyBatches.value = next.replyBatches
    if (currentBatchId.value !== next.currentBatchId) currentBatchId.value = next.currentBatchId
    if (activeTurnId.value !== next.activeTurnId) activeTurnId.value = next.activeTurnId
    if (waiting.value !== next.waiting) waiting.value = next.waiting
    if (!next.waiting) pendingAssistantMessage.value = null
    if (streamingStarted.value !== next.streamingStarted) streamingStarted.value = next.streamingStarted
    if (modelRetries.value !== next.modelRetries) modelRetries.value = next.modelRetries
    if (mcpWarnings.value !== next.mcpWarnings) mcpWarnings.value = next.mcpWarnings
    if (planGenerating.value !== next.planGenerating) planGenerating.value = next.planGenerating
    if (assistantErrorIds.value !== next.assistantErrorIds) assistantErrorIds.value = next.assistantErrorIds
    if (failedUserMessageIds.value !== next.failedUserMessageIds) failedUserMessageIds.value = next.failedUserMessageIds
    if (pendingQuestions.value !== next.pendingQuestions) pendingQuestions.value = next.pendingQuestions
    if (pendingPlanConfirmation.value !== next.pendingPlanConfirmation) pendingPlanConfirmation.value = next.pendingPlanConfirmation
    if (pendingEditMessageId.value !== next.pendingEditMessageId) pendingEditMessageId.value = next.pendingEditMessageId
  }

  function applyRuntimeEvent(event: ChatRuntimeEvent): boolean {
    flushBufferedChunks()
    const previous = runtimeState()
    const next = reduceChatRuntimeEvent(previous, event, reducerDeps)
    if (next === previous) return false
    applyRuntimeState(next)
    if (event.type === 'tool_call_start' || event.type === 'tool_approval_required') {
      const turnId = activeTurnId.value || currentBatchId.value
      if (turnId !== approvalTurnId) {
        notifiedApprovals.clear()
        approvalTurnId = turnId
      }
      const { toolCallId } = event.data
      const session = currentSessionId.value
      if (session && !notifiedApprovals.has(toolCallId)) {
        const prior = previous.replyBatches.find(batch => batch.id === previous.currentBatchId)
          ?.toolCalls.find(tool => tool.toolCallId === toolCallId)
        const current = getCurrentBatch()?.toolCalls.find(tool => tool.toolCallId === toolCallId)
        if (current && isNewManualApproval(prior, current)) {
          notifiedApprovals.add(toolCallId)
          const stamp = event.type === 'tool_call_start' ? event.data.startedAt : event.data.requiredAt
          // Replayed approval events carry their original server timestamps.
          if (!stamp || Date.parse(stamp) >= watchedSince) callbacks.onManualApproval(session, current)
        }
      }
    }
    return true
  }

  function connectSocket() {
    if (connectionRequested.value) return
    connectionRequested.value = true
    ws.connect({
      onSession: (id) => {
        if (!currentSessionId.value) currentSessionId.value = id
      },
      onUserMessage: (data, sessionId) => {
        if (sessionId !== currentSessionId.value) return
        const local = [...messages.value].reverse().find(message => message.role === 'user')
        applyRuntimeEvent({ type: 'user_message', data, sessionId })
        if (local && !messages.value.some(message => message.id === local.id)) replaceCompactionAnchor(local.id, data.messageId)
        if (!historyNavItems.value.some(item => item.id === data.messageId)) {
          const message = messages.value.find(item => item.id === data.messageId)
          historyNavItems.value.push({
            id: data.messageId, content: data.content, seq: data.seq, createdAt: data.createdAt, attachments: message?.attachments,
          })
        }
      },
      onSessionSync: (_reason, sessionId) => {
        if (sessionId !== currentSessionId.value || rollingBackMessage.value) return
        pendingPlanConfirmation.value = null
        callbacks.onSessionSync(sessionId)
      },
      onStart: (sessionId, meta) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        const knownBatchId = meta?.turnId ? turnBatches.get(meta.turnId) : undefined
        const knownBatch = knownBatchId ? replyBatches.value.find(batch => batch.id === knownBatchId) : undefined
        const reuseBatchId = knownBatch && messages.value.some(message => message.id === knownBatch.assistantMessageId) ? knownBatchId : undefined
        const assistantMessageId = pendingAssistantMessage.value?.id
        if (!applyRuntimeEvent({ type: 'start', sessionId, meta, reuseBatchId, assistantMessageId })) return
        pendingAssistantMessage.value = null
        clearPromptSuggestion()
        if (!reuseBatchId) clearRuntimeTodos()
        if (meta?.turnId) turnBatches.set(meta.turnId, currentBatchId.value)
      },
      onMCPWarning: (warnings, sessionId) => {
        if (sessionId === currentSessionId.value) applyRuntimeEvent({ type: 'mcp_warning', warnings })
      },
      onModelRetry: (data, sessionId) => {
        if (sessionId === currentSessionId.value) applyRuntimeEvent({ type: 'model_retry', data })
      },
      onStopping: (sessionId) => {
        if (sessionId === currentSessionId.value) applyRuntimeEvent({ type: 'stopping' })
      },
      onBackgroundError: (error, sessionId) => {
        if (sessionId === currentSessionId.value) connectionError.value = error
      },
      onSkillLearned: ({ messageId: savedId, turnId, ...activity }, sessionId) => {
        if (sessionId !== currentSessionId.value) return
        const messageId = (turnId && messages.value.find(message => message.assistantTurnId === turnId)?.id) || savedId
        if (learnedSkills.value.has(messageId)) return
        learnedSkills.value.set(messageId, activity)
        if (learnedSkills.value.size > 200) {
          const oldest = learnedSkills.value.keys().next().value
          if (oldest) learnedSkills.value.delete(oldest)
        }
      },
      onBackgroundTasks: (tasks, sessionId) => {
        if (sessionId !== currentSessionId.value) return
        backgroundTasks.value = Object.fromEntries(
          tasks
            .filter(task => !TERMINAL_BACKGROUND_STATUSES.has(task.status))
            .map(task => [task.taskId, task]),
        )
        if (sessionId && reconnecting) callbacks.onReconnect(sessionId)
        else if (sessionId && !waiting.value) callbacks.onBackgroundSnapshot(sessionId)
        reconnecting = false
      },
      onBackgroundTask: (task, sessionId) => {
        if (sessionId !== currentSessionId.value) return
        if (TERMINAL_BACKGROUND_STATUSES.has(task.status)) {
          delete backgroundTasks.value[task.taskId]
        } else {
          const prev = backgroundTasks.value[task.taskId]
          backgroundTasks.value[task.taskId] = { ...prev, ...task, command: task.command || prev?.command }
        }
        if (sessionId && !waiting.value && !backgroundTaskCount.value) callbacks.onBackgroundIdle(sessionId)
      },
      onSteering: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        if (data.error) {
          connectionError.value = data.error
          if (data.content) pushFailedUserMessage(data.content)
          return
        }
        applyRuntimeEvent({ type: 'steering', sessionId, data })
      },
      onSteeringApplied: (data, sessionId) => {
        if (sessionId && sessionId === currentSessionId.value) applyRuntimeEvent({ type: 'steering_applied', sessionId, data })
      },
      onMessageEdited: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        if (applyRuntimeEvent({ type: 'message_edited', data })) {
          const navIndex = historyNavItems.value.findIndex(item => item.id === data.messageId)
          const navItem = historyNavItems.value[navIndex]
          if (navItem) {
            historyNavItems.value = [...historyNavItems.value.slice(0, navIndex), {
              ...navItem, content: data.content, createdAt: data.createdAt || navItem.createdAt,
            }]
          }
          clearContextUsage()
          clearRuntimeTodos()
          clearPromptSuggestion()
        }
      },
      onChunk: (chunk, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        queueChunk({ type: 'chunk', chunk })
      },
      onSessionTitle: (title, sessionId) => {
        if (!sessionId || !title) return
        callbacks.onTitle(sessionId, title)
      },
      onPromptSuggestion: (suggestion, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        if (waiting.value || pendingPlanConfirmation.value) return
        promptSuggestion.value = suggestion.trim()
      },
      onDone: async (sessionId, answer, meta) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        clearContextCompactionStatus()
        turnBatches.delete(activeTurnId.value)
        const batchId = currentBatchId.value
        if (meta?.assistantMessageId) replaceCompactionAnchor(getCurrentBatch()?.assistantMessageId, meta.assistantMessageId)
        applyRuntimeEvent({ type: 'done', sessionId, answer, meta })
        const completed = replyBatches.value.find(batch => batch.id === batchId)
        if (completed && !meta?.isInterrupted && !meta?.isStopPlaceholder &&
          (!meta?.finishedAt || Date.parse(meta.finishedAt) >= watchedSince)) {
          const content = messages.value.find(message => message.id === completed.assistantMessageId)?.content
          callbacks.onLiveReply?.(sessionId, answer || content || '')
        }
        if (meta?.assistantMessageId && completed?.metrics) completedMetrics.set(meta.assistantMessageId, completed.metrics)
        if (meta?.skillLearning) {
          const key = meta.skillLearning.status === 'completed' ? 'skillLearningCompleted' : 'skillLearningFailed'
          const message = i18n.global.t(key) as string
          if (meta.skillLearning.status === 'completed') toast.success(message)
          else toast.error(message)
        }
        callbacks.onCompleted(sessionId)
        void callbacks.onSessionsChanged().catch(() => {})
      },
      onError: (error, sessionId, rejection) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        if (rejection) {
          if (rejection.submissionId) markFailedUserMessage(rejection.submissionId)
          if (activeTurnId.value) {
            connectionError.value = error
            return
          }
        }
        clearContextCompactionStatus()
        turnBatches.delete(activeTurnId.value)
        applyRuntimeEvent({ type: 'error', sessionId, error })
        clearPromptSuggestion()
        connectionError.value = error
        callbacks.onCompleted(sessionId)
      },
      onToolCallStart: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'tool_call_start', data })
      },
      onToolCallReview: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'tool_call_review', data })
      },
      onToolApprovalRequired: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'tool_approval_required', data })
      },
      onToolCallResult: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'tool_call_result', data })
      },
      onPlanStatus: (planId, status, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'plan_status', sessionId, planId, status })
      },
      onSubagentStart: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'subagent_start', data })
      },
      onSubagentChunk: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        queueChunk({ type: 'subagent_chunk', data })
      },
      onSubagentDone: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'subagent_done', data })
      },
      onTeamStart: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'team_start', data })
      },
      onTeamMemberQueued: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'team_member_queued', data })
      },
      onTeamDone: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'team_done', data })
      },
      onThinkingStart: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'thinking_start', data })
      },
      onThinkingChunk: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        queueChunk({ type: 'thinking_chunk', data })
      },
      onThinkingDone: (data, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'thinking_done', data })
      },
      onTodoUpdate: applyRuntimeTodoUpdate,
      onContextUsage: applyContextUsage,
      onContextCompacted: (usage, sessionId) => {
        const targetSessionId = sessionId || usage.sessionId
        if (!targetSessionId || targetSessionId !== currentSessionId.value) return
        updateCompactedUntilSeq(usage.compactedUntilSeq)
        contextUsage.value = { ...usage, sessionId: targetSessionId, state: 'ready' }
        const manual = !usage.compactionReason || usage.compactionReason === 'manual' ? manualCompactionActivity : undefined
        completeContextCompactionActivity(usage, manual)
        if (manual) manualCompactionActivity = undefined
      },
      onPlanStart: (sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'plan_start' })
      },
      onPlanChunk: (chunk, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        queueChunk({ type: 'plan_chunk', chunk })
      },
      onPlanBody: (content, sessionId) => {
        if (!sessionId || sessionId !== currentSessionId.value) return
        applyRuntimeEvent({ type: 'plan_body', content })
      },
      onProtocolError: (diagnostic) => {
        console.warn(describeChatWSDiagnostic(diagnostic))
      },
      onSocketError: (error) => {
        if (!contextCompacting.value) clearContextCompactionStatus()
        applyRuntimeEvent({ type: 'connection_closed', error })
        pendingEditMessageId.value = ''
        connectionError.value = error
        clearRuntimeTodos()
      },
      onClose: () => {
        if (!connectionRequested.value) return
        prepareReconnect()
      },
      onStatusChange: (status, error) => {
        connectionStatus.value = status
        if (error) connectionError.value = error
        else if (status === 'connected') {
          watchedSince = Date.now()
          ws.watchSession(currentSessionId.value || '')
          connectionError.value = ''
        }
      },
    })
  }

  function prepareReconnect() {
    if (!contextCompacting.value) clearContextCompactionStatus()
    reconnecting = true
    applyRuntimeEvent({ type: 'connection_closed' })
    clearRuntimeTodos()
  }

  function closeSocket(reconnectOnResume = false) {
    flushBufferedChunks()
    if (reconnectOnResume) prepareReconnect()
    else if (pendingAssistantMessage.value) applyRuntimeEvent({ type: 'connection_closed' })
    connectionRequested.value = false
    ws.close()
  }

  function removeBackgroundTask(taskId: string) {
    if (!(taskId in backgroundTasks.value)) return
    delete backgroundTasks.value[taskId]
    const sid = currentSessionId.value
    if (sid && !waiting.value && !backgroundTaskCount.value) callbacks.onBackgroundIdle(sid)
  }

  return {
    sessionId: currentSessionId, ws, connectSocket, closeSocket, connectionRequested, modelRetry, mcpWarnings,
    dismissMCPWarning: () => applyRuntimeEvent({ type: 'dismiss_mcp_warning' }),
    messages, learnedSkills, historyNavItems, activeTurnId, backgroundTaskList, backgroundTaskCount, removeBackgroundTask, waiting, streamingStarted, hasMoreHistory, loadingOlderHistory, loadingNewerMessages, focusedMessageId, hasNewerHistory, connectionStatus, connectionError, planGenerating, runtimeTodos, runtimeTodoNote, runtimeTodoUpdatedAt, todoPanelOpen, promptSuggestion, contextUsage, contextCompacting, contextCompactionActivities, replyBatches, currentBatchId, assistantErrorIds, failedUserMessageIds, pendingPlanConfirmation, pendingEditMessageId, pendingQuestions,
    resetSessionRuntimeState, clearPromptSuggestion, clearContextUsage, refreshContextUsage, compactContext, replaceCompactionAnchor, clearRuntimeTodos, applyRuntimeTodoUpdate, toggleTodoPanel, resetHistoryState, materializeMessages, rebuildReplyBatchesFromHistory, mergeReplyBatchesFromHistory, isStreamingMessage, isAssistantErrorMessage, isFailedUserMessage, pushFailedUserMessage,
    isSocketReady, pendingApprovalToolCallIds, latestEditableUserMessageId,
    pendingAssistantMessage, beginAwaitingReply,
    rollingBackMessage, historyRollbackRevision, isEditableUserMessage, rollbackMessageForEdit,
  }
}
