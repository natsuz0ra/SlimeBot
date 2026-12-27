import type { MessageItem, SessionHistoryThinkingItem } from '@/api/chat'
import type {
  ChatDoneData,
  ChatStartData,
  MessageEditedData,
  MCPWarning,
  ModelRetryData,
  SteeringData,
  SubagentChunkData,
  SubagentDoneData,
  SubagentStartData,
  TeamMemberData,
  TeamRunData,
  ThinkingEventData,
  ToolApprovalRequiredData,
  ToolCallResultData,
  ToolCallReviewData,
  ToolCallStartData,
  UserMessageData,
} from '../../../shared/chat-protocol/dispatch.js'
import { finishTurnMetrics, pauseTurnMetrics, startTurnMetrics, trackTurnOutput } from '../../../shared/chat-protocol/turnMetrics.js'
import { clearModelRetryScope } from '../../../shared/chat-protocol/dispatch.js'
import { isOpenToolStatus, parseContentMarkers, stripContentMarkers } from '../../../shared/chat-protocol/timeline.js'
import {
  appendPlanBodyToBatch,
  appendPlanChunkToBatch,
  appendSubagentThinkingChunk,
  appendTextChunkToBatch,
  finalizeOpenReplyRuntimeState,
  finalizeReplyBatchTiming,
  finishOpenThinkingEntries,
  finishSubagentThinking,
  markLastThinkingDone,
  markToolCallError,
  startSubagentThinking,
} from '../utils/liveReplyTimeline'
import { applyEditedUserMessage } from '../utils/messageEditing'
import { withAttachmentPreviews } from '../utils/attachmentPreviews'
import {
  buildInterleavedTimeline,
  type AssistantReplyBatch,
  type AssistantReplyTimelineItem,
} from '../utils/replyBatchBuilder'
import { createAgentTeamState, mergeAgentTeamMember, mergeAgentTeamRun } from '../utils/agentTeam'

export interface RuntimeQuestionItem {
  id: string
  question: string
  options: string[]
  option_descriptions?: string[]
}

export interface PendingPlanConfirmation {
  sessionId: string
  planId: string
  content: string
}

export interface ChatRuntimeState {
  messages: MessageItem[]
  replyBatches: AssistantReplyBatch[]
  currentBatchId: string
  activeTurnId: string
  waiting: boolean
  streamingStarted: boolean
  modelRetries: ModelRetryData[]
  mcpWarnings: MCPWarning[]
  planGenerating: boolean
  assistantErrorIds: Set<string>
  failedUserMessageIds: Set<string>
  pendingQuestions: { toolCallId: string; questions: RuntimeQuestionItem[] } | null
  pendingPlanConfirmation: PendingPlanConfirmation | null
  pendingEditMessageId: string
}

export type ChatRuntimeChunkEvent =
  | { type: 'chunk'; chunk: string }
  | { type: 'thinking_chunk'; data: ThinkingEventData }
  | { type: 'subagent_chunk'; data: SubagentChunkData }
  | { type: 'plan_chunk'; chunk: string }

export type ChatRuntimeEvent =
  | ChatRuntimeChunkEvent
  | { type: 'start'; sessionId: string; meta?: ChatStartData; reuseBatchId?: string; assistantMessageId?: string }
  | { type: 'user_message'; sessionId: string; data: UserMessageData }
  | { type: 'steering' | 'steering_applied'; sessionId: string; data: SteeringData }
  | { type: 'message_edited'; data: MessageEditedData }
  | { type: 'done'; sessionId: string; answer?: string; meta?: ChatDoneData }
  | { type: 'error'; sessionId: string; error: string }
  | { type: 'connection_closed'; error?: string }
  | { type: 'model_retry'; data: ModelRetryData }
  | { type: 'mcp_warning'; warnings: MCPWarning[] }
  | { type: 'dismiss_mcp_warning' }
  | { type: 'stopping' }
  | { type: 'tool_call_start'; data: ToolCallStartData }
  | { type: 'tool_call_review'; data: ToolCallReviewData }
  | { type: 'tool_approval_required'; data: ToolApprovalRequiredData }
  | { type: 'tool_call_result'; data: ToolCallResultData }
  | { type: 'subagent_start'; data: SubagentStartData }
  | { type: 'subagent_done'; data: SubagentDoneData }
  | { type: 'team_start' | 'team_done'; data: TeamRunData }
  | { type: 'team_member_queued'; data: TeamMemberData }
  | { type: 'thinking_start' | 'thinking_done'; data: ThinkingEventData }
  | { type: 'plan_start' }
  | { type: 'plan_body'; content: string }
  | { type: 'plan_status'; sessionId: string; planId: string; status: string }

export interface ChatRuntimeReducerDeps {
  createId: () => string
  now: () => number
  formatAssistantError: (error: string) => string
  stoppedPlaceholder: () => string
}

export function createEmptyChatRuntimeState(): ChatRuntimeState {
  return {
    messages: [],
    replyBatches: [],
    currentBatchId: '',
    activeTurnId: '',
    waiting: false,
    streamingStarted: false,
    modelRetries: [],
    mcpWarnings: [],
    planGenerating: false,
    assistantErrorIds: new Set(),
    failedUserMessageIds: new Set(),
    pendingQuestions: null,
    pendingPlanConfirmation: null,
    pendingEditMessageId: '',
  }
}

function timestamp(value: string | undefined, deps: ChatRuntimeReducerDeps): number {
  if (!value) return deps.now()
  const parsed = Date.parse(value)
  return Number.isFinite(parsed) ? parsed : deps.now()
}

function cloneBatch(batch: AssistantReplyBatch): AssistantReplyBatch {
  return {
    ...batch,
    toolCalls: batch.toolCalls.map(tool => ({
      ...tool,
      subagentThinkings: tool.subagentThinkings?.map(thinking => ({ ...thinking })),
      subagentThinking: tool.subagentThinking ? { ...tool.subagentThinking } : undefined,
    })),
    teamRuns: batch.teamRuns.map(run => ({ ...run, members: run.members.map(member => ({ ...member })) })),
    timeline: batch.timeline.map(entry => ({ ...entry })),
  }
}

function mutableState(state: ChatRuntimeState, batchId = state.currentBatchId): ChatRuntimeState {
  return {
    ...state,
    replyBatches: state.replyBatches.map(batch => batch.id === batchId ? cloneBatch(batch) : batch),
  }
}

function cloneMessage(state: ChatRuntimeState, messageId: string): MessageItem | undefined {
  const index = state.messages.findIndex(message => message.id === messageId)
  if (index === -1) return undefined
  const message = { ...state.messages[index]! }
  state.messages = state.messages.slice()
  state.messages[index] = message
  return message
}

function clearAssistantError(state: ChatRuntimeState, messageId: string) {
  if (!state.assistantErrorIds.has(messageId)) return
  state.assistantErrorIds = new Set(state.assistantErrorIds)
  state.assistantErrorIds.delete(messageId)
}

function currentBatch(state: ChatRuntimeState): AssistantReplyBatch | undefined {
  return state.replyBatches.find(batch => batch.id === state.currentBatchId)
}

function withCurrentBatch(
  state: ChatRuntimeState,
  reduce: (state: ChatRuntimeState, batch: AssistantReplyBatch) => void,
): ChatRuntimeState {
  if (!currentBatch(state)) return state
  const next = mutableState(state)
  reduce(next, currentBatch(next)!)
  return next
}

function buildLiveThinkingHistory(content: string, timeline: AssistantReplyTimelineItem[]): SessionHistoryThinkingItem[] {
  const thinkingEntries = timeline.filter(entry => entry.kind === 'thinking')
  if (thinkingEntries.length === 0) return []
  const thinkingIds = parseContentMarkers(content)
    .flatMap(segment => segment.type === 'thinking_marker' ? [segment.thinkingId] : [])
  return thinkingEntries.map((entry, index) => ({
    thinkingId: thinkingIds[index] ?? entry.id,
    content: entry.content,
    status: entry.done ? 'completed' : 'streaming',
    startedAt: entry.startedAt === undefined ? undefined : new Date(entry.startedAt).toISOString(),
    durationMs: entry.durationMs,
  }))
}

function lastReplyText(timeline: AssistantReplyTimelineItem[]) {
  for (let index = timeline.length - 1; index >= 0; index--) {
    const entry = timeline[index]
    if (entry?.kind === 'text' && entry.content.trim()) return entry
  }
  return undefined
}

function reduceStart(state: ChatRuntimeState, event: Extract<ChatRuntimeEvent, { type: 'start' }>, deps: ChatRuntimeReducerDeps): ChatRuntimeState {
  if (event.meta?.turnId && state.activeTurnId === event.meta.turnId && state.currentBatchId) return state
  if (state.mcpWarnings.length) state = { ...state, mcpWarnings: [] }
  if (event.reuseBatchId) {
    const existing = state.replyBatches.find(batch => batch.id === event.reuseBatchId)
    const assistant = existing && state.messages.find(message => message.id === existing.assistantMessageId)
    if (existing && assistant) {
      const next = mutableState(state, existing.id)
      const batch = next.replyBatches.find(item => item.id === existing.id)!
      const nextAssistant = cloneMessage(next, assistant.id)!
      nextAssistant.content = ''
      nextAssistant.assistantTurnId = event.meta?.turnId
      batch.timeline = []
      batch.toolCalls = []
      batch.teamRuns = []
      batch.finishedAt = undefined
      batch.durationMs = undefined
      batch.metrics = undefined
      batch.metricsTracker = startTurnMetrics(deps.now())
      next.pendingQuestions = null
      clearAssistantError(next, nextAssistant.id)
      next.currentBatchId = batch.id
      next.activeTurnId = event.meta?.turnId || ''
      next.waiting = true
      next.streamingStarted = false
      return next
    }
  }

  const next = mutableState(state)
  const assistantMessageId = event.assistantMessageId ?? deps.createId()
  const batchId = deps.createId()
  next.messages = [...next.messages, {
    id: assistantMessageId,
    sessionId: event.sessionId,
    role: 'assistant',
    content: '',
    assistantTurnId: event.meta?.turnId,
    createdAt: new Date(deps.now()).toISOString(),
  }]
  clearAssistantError(next, assistantMessageId)
  next.replyBatches.push({
    id: batchId,
    sessionId: event.sessionId,
    assistantMessageId,
    toolCalls: [],
    teamRuns: [],
    timeline: [],
    collapsed: false,
    startedAt: timestamp(event.meta?.startedAt, deps),
    metricsTracker: startTurnMetrics(deps.now()),
  })
  next.currentBatchId = batchId
  next.activeTurnId = event.meta?.turnId || ''
  next.waiting = true
  next.streamingStarted = false
  return next
}

function reduceUserMessage(state: ChatRuntimeState, { sessionId, data }: Extract<ChatRuntimeEvent, { type: 'user_message' }>): ChatRuntimeState {
  const known = state.messages.find(message => message.id === data.messageId)
  if (known) {
    if (known.seq !== undefined && known.createdAt) return state
    return {
      ...state,
      messages: state.messages.map(message => message === known
        ? { ...message, seq: message.seq ?? data.seq, createdAt: message.createdAt || data.createdAt }
        : message),
    }
  }

  const latestUser = [...state.messages].reverse().find(message => message.role === 'user')
  const pending = latestUser && latestUser.seq === undefined && !state.failedUserMessageIds.has(latestUser.id) ? latestUser : undefined
  const optimistic = pending && (data.submissionId
    ? pending.clientSubmissionId === data.submissionId
    : !pending.clientSubmissionId && pending.content === data.content)
    ? pending
    : undefined
  const attachments = data.attachments?.map(file => ({
    ...file,
    previewUrl: optimistic?.attachments?.find(local => file.id && local.id === file.id)?.previewUrl,
  })) ?? optimistic?.attachments
  const persisted = withAttachmentPreviews<MessageItem>(sessionId, [{
    id: data.messageId, sessionId, role: 'user', content: data.content, seq: data.seq, createdAt: data.createdAt, attachments,
  }])[0]!
  const messages = state.messages.slice()
  const index = pending ? messages.indexOf(pending) : messages.length
  messages.splice(index, optimistic ? 1 : 0, persisted)
  return { ...state, messages }
}

function reduceDone(state: ChatRuntimeState, event: Extract<ChatRuntimeEvent, { type: 'done' }>, deps: ChatRuntimeReducerDeps): ChatRuntimeState {
  const next = mutableState(state)
  next.activeTurnId = ''
  next.waiting = false
  next.streamingStarted = false
  next.planGenerating = false
  const batch = currentBatch(next)
  if (batch) {
    const finishedAt = timestamp(event.meta?.finishedAt, deps)
    finalizeOpenReplyRuntimeState(batch, 'Execution cancelled.', finishedAt)
    const assistant = cloneMessage(next, batch.assistantMessageId)
    if (assistant) {
      if (event.meta?.assistantMessageId) assistant.persistedId = event.meta.assistantMessageId
      assistant.isInterrupted = !!event.meta?.isInterrupted
      assistant.isStopPlaceholder = !!event.meta?.isStopPlaceholder
    }
    const finalAnswer = typeof event.answer === 'string' && event.answer !== ''
      ? event.answer
      : (event.meta?.isStopPlaceholder ? deps.stoppedPlaceholder() : '')
    if (finalAnswer !== '') {
      if (assistant) {
        assistant.content = stripContentMarkers(finalAnswer)
        clearAssistantError(next, assistant.id)
      }
      const liveThinking = buildLiveThinkingHistory(finalAnswer, batch.timeline)
      const timeline = buildInterleavedTimeline(batch.toolCalls, finalAnswer, liveThinking)
      const liveText = lastReplyText(batch.timeline)
      const savedText = lastReplyText(timeline)
      // Reuse the streamed answer node when switching to the persisted timeline.
      if (liveText && savedText && liveText.content.trim() === savedText.content.trim()) savedText.id = liveText.id
      batch.timeline = timeline
    }
    batch.metrics = finishTurnMetrics(batch.metricsTracker, deps.now(), event.meta?.metrics)
    batch.metricsTracker = undefined
    finalizeReplyBatchTiming(batch, finishedAt, event.meta?.durationMs)
  }
  next.currentBatchId = ''
  if (event.meta?.planId) {
    next.pendingPlanConfirmation = {
      sessionId: event.sessionId,
      planId: event.meta.planId,
      content: event.meta.planBody || (event.answer ? stripContentMarkers(event.answer) : ''),
    }
  }
  return next
}

function reduceError(state: ChatRuntimeState, event: Extract<ChatRuntimeEvent, { type: 'error' }>, deps: ChatRuntimeReducerDeps): ChatRuntimeState {
  const next = mutableState(state)
  next.activeTurnId = ''
  next.waiting = false
  next.streamingStarted = false
  next.pendingEditMessageId = ''
  const errorMessage = deps.formatAssistantError(event.error)
  const batch = currentBatch(next)
  if (!batch) {
    const assistantMessageId = deps.createId()
    next.messages = [...next.messages, {
      id: assistantMessageId,
      sessionId: event.sessionId,
      role: 'assistant',
      content: errorMessage,
      createdAt: new Date(deps.now()).toISOString(),
    }]
    next.assistantErrorIds = new Set(next.assistantErrorIds).add(assistantMessageId)
    return next
  }

  const finishedAt = deps.now()
  finalizeOpenReplyRuntimeState(batch, event.error || 'Execution cancelled.', finishedAt)
  batch.metrics = finishTurnMetrics(batch.metricsTracker, finishedAt)
  batch.metricsTracker = undefined
  next.assistantErrorIds = new Set(next.assistantErrorIds).add(batch.assistantMessageId)
  batch.timeline.push({ id: deps.createId(), kind: 'notice', tone: 'error', content: errorMessage })
  finalizeReplyBatchTiming(batch, finishedAt)
  // Keep partial text visible even when a tool call followed it.
  batch.collapsed = false
  next.currentBatchId = ''
  return next
}

function reduceToolStart(state: ChatRuntimeState, data: ToolCallStartData, deps: ChatRuntimeReducerDeps): ChatRuntimeState {
  return withCurrentBatch(state, (next, batch) => {
    finishOpenThinkingEntries(batch, deps.now())
    if (data.toolName === 'ask_questions' && data.params?.questions) {
      try {
        const questions = JSON.parse(String(data.params.questions)) as RuntimeQuestionItem[]
        if (Array.isArray(questions) && questions.length > 0) {
          next.pendingQuestions = { toolCallId: data.toolCallId, questions }
        }
      } catch {
        // Malformed questions remain owned by the backend timeout path.
      }
    }
    const startedToolCall = {
      toolCallId: data.toolCallId,
      toolName: data.toolName,
      command: data.command,
      params: data.params,
      preamble: data.preamble,
      requiresApproval: data.requiresApproval,
      reviewStatus: data.reviewStatus,
      reviewRisk: data.reviewRisk,
      reviewReason: data.reviewReason,
      status: data.reviewStatus === 'reviewing' ? 'reviewing' as const : data.requiresApproval ? 'pending' as const : 'executing' as const,
      startedAt: timestamp(data.startedAt, deps),
      parentToolCallId: data.parentToolCallId,
      subagentRunId: data.subagentRunId,
      teamRunId: data.teamRunId,
      memberRunId: data.memberRunId,
    }
    const existing = batch.toolCalls.find(tool => tool.toolCallId === data.toolCallId)
    if (existing) Object.assign(existing, startedToolCall)
    else batch.toolCalls.push(startedToolCall)
    if (!data.parentToolCallId) {
      batch.timeline.push({ id: deps.createId(), kind: 'tool_start', toolCallId: data.toolCallId })
    }
  })
}

function reduceToolResult(state: ChatRuntimeState, data: ToolCallResultData, deps: ChatRuntimeReducerDeps): ChatRuntimeState {
  if (state.pendingQuestions?.toolCallId === data.toolCallId) state = { ...state, pendingQuestions: null }
  return withCurrentBatch(state, (_next, batch) => {
    const item = batch.toolCalls.find(tool => tool.toolCallId === data.toolCallId)
    if (item) {
      item.status = data.status
      item.output = data.output
      item.error = data.error
      item.metadata = data.metadata
      item.requiresApproval = data.requiresApproval
      item.finishedAt = timestamp(data.finishedAt, deps)
      if (data.parentToolCallId) item.parentToolCallId = data.parentToolCallId
      if (data.subagentRunId) item.subagentRunId = data.subagentRunId
      if (data.teamRunId) item.teamRunId = data.teamRunId
      if (data.memberRunId) item.memberRunId = data.memberRunId
    }
    if (!data.parentToolCallId) {
      batch.timeline.push({ id: deps.createId(), kind: 'tool_result', toolCallId: data.toolCallId })
    }
  })
}

function reduceThinking(state: ChatRuntimeState, event: Extract<ChatRuntimeEvent, { type: 'thinking_start' | 'thinking_done' }>, deps: ChatRuntimeReducerDeps): ChatRuntimeState {
  return withCurrentBatch(state, (_next, batch) => {
    const data = event.data
    if (event.type === 'thinking_start') {
      if (data.parentToolCallId && data.subagentRunId) {
        startSubagentThinking(batch, data.parentToolCallId, timestamp(data.startedAt, deps))
      } else {
        batch.timeline.push({
          id: deps.createId(), kind: 'thinking', content: '', done: false, startedAt: timestamp(data.startedAt, deps),
        })
      }
      return
    }
    if (data.parentToolCallId && data.subagentRunId) {
      finishSubagentThinking(batch, data.parentToolCallId, timestamp(data.finishedAt, deps))
    } else {
      batch.timeline = markLastThinkingDone(batch.timeline, timestamp(data.finishedAt, deps))
    }
  })
}

export function reduceChatRuntimeChunks(
  state: ChatRuntimeState,
  chunks: readonly ChatRuntimeChunkEvent[],
  deps: ChatRuntimeReducerDeps,
): ChatRuntimeState {
  return withCurrentBatch(state, (next, batch) => {
    let assistant: MessageItem | undefined
    for (const event of chunks) {
      next.modelRetries = clearModelRetryScope(next.modelRetries, 'data' in event ? event.data : {})
      if (batch.metricsTracker) {
        const text = 'chunk' in event ? event.chunk
          : event.type === 'thinking_chunk' && !event.data.parentToolCallId && !event.data.subagentRunId ? event.data.content : ''
        if (text) batch.metricsTracker = trackTurnOutput(batch.metricsTracker, text, deps.now())
      }
      switch (event.type) {
        case 'chunk':
          assistant ??= cloneMessage(next, batch.assistantMessageId)
          if (!assistant) break
          assistant.content += event.chunk
          appendTextChunkToBatch(batch, event.chunk)
          next.streamingStarted = true
          break
        case 'thinking_chunk': {
          const { content, parentToolCallId, subagentRunId, startedAt } = event.data
          if (parentToolCallId && subagentRunId) {
            appendSubagentThinkingChunk(batch, parentToolCallId, content || '', timestamp(startedAt, deps))
          } else {
            for (let index = batch.timeline.length - 1; index >= 0; index--) {
              const entry = batch.timeline[index]!
              if (entry.kind !== 'thinking' || entry.done) continue
              entry.content += content || ''
              break
            }
          }
          break
        }
        case 'subagent_chunk': {
          const parent = batch.toolCalls.find(tool => tool.toolCallId === event.data.parentToolCallId)
          if (parent) parent.subagentStream = (parent.subagentStream ?? '') + event.data.content
          break
        }
        case 'plan_chunk':
          appendPlanChunkToBatch(batch, event.chunk)
          break
      }
    }
  })
}

function reduceModelRetry(state: ChatRuntimeState, data: ModelRetryData): ChatRuntimeState {
  if (!state.waiting || !state.currentBatchId) return state
  const modelRetries = [...clearModelRetryScope(state.modelRetries, data), data]
  if (!data.resetStream) return { ...state, modelRetries }
  return withCurrentBatch(state, (next, batch) => {
    next.modelRetries = modelRetries
    let remaining = data.discardTextUtf16 ?? 0
    if (data.parentToolCallId || data.subagentRunId) {
      const parent = batch.toolCalls.find(tool => data.parentToolCallId
        ? tool.toolCallId === data.parentToolCallId && (!data.subagentRunId || !tool.subagentRunId || tool.subagentRunId === data.subagentRunId)
        : tool.subagentRunId === data.subagentRunId && !tool.parentToolCallId)
      if (!parent) return
      if (remaining && parent.subagentStream) {
        parent.subagentStream = parent.subagentStream.slice(0, Math.max(0, parent.subagentStream.length - remaining))
      }
      if (data.discardThinking) {
        parent.subagentThinkings = parent.subagentThinkings?.slice(0, -1) ?? []
        parent.subagentThinking = parent.subagentThinkings[parent.subagentThinkings.length - 1]
      }
      return
    }

    let discardThinking = data.discardThinking
    let discardedAssistantText = 0
    for (let i = batch.timeline.length - 1; i >= 0 && (remaining || discardThinking); i--) {
      const entry = batch.timeline[i]!
      if (entry.kind === 'thinking') {
        if (!discardThinking) break
        batch.timeline.splice(i, 1)
        discardThinking = false
      } else if (entry.kind === 'text' || (entry.kind === 'plan' && entry.generating)) {
        const discarded = Math.min(remaining, entry.content.length)
        if (entry.kind === 'text') discardedAssistantText += discarded
        remaining -= discarded
        entry.content = entry.content.slice(0, entry.content.length - discarded)
        if (!entry.content) batch.timeline.splice(i, 1)
      } else {
        break
      }
    }
    if (discardedAssistantText) {
      const assistant = cloneMessage(next, batch.assistantMessageId)
      if (assistant) {
        assistant.content = assistant.content.slice(0, Math.max(0, assistant.content.length - discardedAssistantText))
        next.streamingStarted = assistant.content.length > 0
      }
    }
  })
}

export function reduceChatRuntimeEvent(
  state: ChatRuntimeState,
  event: ChatRuntimeEvent,
  deps: ChatRuntimeReducerDeps,
): ChatRuntimeState {
  if (event.type === 'tool_call_start' || event.type === 'tool_approval_required' || event.type === 'model_retry') {
    if (!event.data.parentToolCallId && !event.data.subagentRunId && currentBatch(state)?.metricsTracker) {
      state = withCurrentBatch(state, (_next, batch) => {
        batch.metricsTracker = pauseTurnMetrics(batch.metricsTracker!, deps.now())
      })
    }
  }
  if (state.modelRetries.length) {
    switch (event.type) {
      case 'start':
      case 'done':
      case 'error':
      case 'stopping':
      case 'connection_closed':
        state = { ...state, modelRetries: [] }
        break
      case 'thinking_start':
      case 'tool_call_start':
      case 'subagent_done': {
        const modelRetries = clearModelRetryScope(state.modelRetries, event.data)
        if (modelRetries !== state.modelRetries) state = { ...state, modelRetries }
        break
      }
    }
  }
  switch (event.type) {
    case 'model_retry':
      return reduceModelRetry(state, event.data)
    case 'mcp_warning':
      return state.waiting ? { ...state, mcpWarnings: event.warnings } : state
    case 'dismiss_mcp_warning':
      return { ...state, mcpWarnings: [] }
    case 'stopping':
      return state
    case 'start':
      return reduceStart(state, event, deps)
    case 'user_message':
      return reduceUserMessage(state, event)
    case 'plan_status':
      return event.status !== 'pending' && state.pendingPlanConfirmation?.planId === event.planId &&
        state.pendingPlanConfirmation.sessionId === event.sessionId
        ? { ...state, pendingPlanConfirmation: null }
        : state
    case 'chunk':
    case 'thinking_chunk':
    case 'subagent_chunk':
    case 'plan_chunk':
      return reduceChatRuntimeChunks(state, [event], deps)
    case 'steering':
    case 'steering_applied': {
      const id = event.data.messageId
      if (!id) return state
      const batch = currentBatch(state)
      const targetsActiveTurn = !!batch && !!state.activeTurnId && state.activeTurnId === event.data.turnId
      const applied = event.type === 'steering_applied'
      if (applied && !targetsActiveTurn) return state
      if (targetsActiveTurn && batch.timeline.some(entry => entry.kind === 'steering' && entry.messageId === id)) return state
      const known = state.messages.find(message => message.id === id)
      if (!applied && known && (!targetsActiveTurn || known.steeringTurnId === state.activeTurnId)) return state
      const next = applied ? mutableState(state) : { ...state }
      if (known) {
        // On refresh, a persisted bubble can already exist when its acceptance is replayed.
        const message = cloneMessage(next, id)!
        if (applied) delete message.steeringTurnId
        else message.steeringTurnId = state.activeTurnId
      } else {
        const index = targetsActiveTurn ? next.messages.findIndex(message => message.id === batch.assistantMessageId) : -1
        next.messages = next.messages.slice()
        next.messages.splice(index < 0 ? next.messages.length : index, 0, {
          id,
          sessionId: event.sessionId,
          role: 'user',
          content: event.data.content || '',
          createdAt: event.data.createdAt || new Date(deps.now()).toISOString(),
          ...(targetsActiveTurn && !applied ? { steeringTurnId: state.activeTurnId } : {}),
        })
      }
      if (applied) {
        const liveBatch = currentBatch(next)!
        finishOpenThinkingEntries(liveBatch, deps.now())
        liveBatch.timeline.push({ id: `steering:${id}`, kind: 'steering', messageId: id })
      }
      return next
    }
    case 'message_edited':
      if (!event.data.messageId || (state.pendingEditMessageId && event.data.messageId !== state.pendingEditMessageId)) return state
      return {
        ...state,
        ...applyEditedUserMessage(state.messages, state.replyBatches, event.data.messageId, event.data.content, event.data.createdAt),
        currentBatchId: '',
        pendingPlanConfirmation: null,
        pendingEditMessageId: '',
      }
    case 'done':
      return reduceDone(state, event, deps)
    case 'error':
      return reduceError(state, event, deps)
    case 'connection_closed': {
      const next = mutableState(state)
      next.mcpWarnings = []
      if (state.activeTurnId && state.messages.some(message => message.steeringTurnId === state.activeTurnId)) {
        next.messages = state.messages.map(message => {
          if (message.steeringTurnId !== state.activeTurnId) return message
          const pending = { ...message }
          delete pending.steeringTurnId
          return pending
        })
      }
      next.activeTurnId = ''
      next.waiting = false
      next.streamingStarted = false
      next.pendingEditMessageId = ''
      const batch = currentBatch(next)
      if (batch) finalizeOpenReplyRuntimeState(batch, event.error || 'Execution cancelled.', deps.now())
      return next
    }
    case 'tool_call_start':
      return reduceToolStart(state, event.data, deps)
    case 'tool_call_review':
      return withCurrentBatch(state, (_next, batch) => {
        const item = batch.toolCalls.find(tool => tool.toolCallId === event.data.toolCallId)
        if (!item) return
        item.reviewStatus = event.data.reviewStatus
        item.reviewRisk = event.data.reviewRisk
        item.reviewReason = event.data.reviewReason
        if (event.data.reviewStatus === 'reviewing') item.status = 'reviewing'
        if (event.data.reviewStatus === 'approved') item.status = 'executing'
      })
    case 'tool_approval_required':
      return withCurrentBatch(state, (_next, batch) => {
        const item = batch.toolCalls.find(tool => tool.toolCallId === event.data.toolCallId)
        if (!item) return
        item.requiresApproval = event.data.requiresApproval
        item.reviewStatus = event.data.reviewStatus
        item.reviewRisk = event.data.reviewRisk
        item.reviewReason = event.data.reviewReason
        item.status = 'pending'
      })
    case 'tool_call_result':
      return reduceToolResult(state, event.data, deps)
    case 'subagent_start':
      return withCurrentBatch(state, (_next, batch) => {
        const parent = batch.toolCalls.find(tool => tool.toolCallId === event.data.parentToolCallId)
        if (parent) {
          parent.subagentRunId = event.data.subagentRunId
          parent.subagentTitle = event.data.title
          parent.subagentTask = event.data.task
          if (parent.subagentStream === undefined) parent.subagentStream = ''
          if (event.data.teamRunId) parent.teamRunId = event.data.teamRunId
          if (event.data.memberRunId) parent.memberRunId = event.data.memberRunId
        }
        if (event.data.teamRunId && event.data.memberRunId) {
          const teams = createAgentTeamState(batch.teamRuns)
          mergeAgentTeamMember(teams, {
            id: event.data.memberRunId,
            teamRunId: event.data.teamRunId,
            toolCallId: event.data.parentToolCallId,
            subagentRunId: event.data.subagentRunId,
            title: event.data.title,
            task: event.data.task,
            status: 'running',
            startedAt: new Date(deps.now()).toISOString(),
          })
          batch.teamRuns = teams.runs
        }
      })
    case 'subagent_done':
      return withCurrentBatch(state, (_next, batch) => {
        finishSubagentThinking(batch, event.data.parentToolCallId, deps.now())
        if (event.data.error) {
          const parent = batch.toolCalls.find(tool => tool.toolCallId === event.data.parentToolCallId)
          if (parent && isOpenToolStatus(parent.status)) {
            markToolCallError(batch, event.data.parentToolCallId, event.data.error, deps.now())
          }
        }
        if (event.data.teamRunId && event.data.memberRunId) {
          const teams = createAgentTeamState(batch.teamRuns)
          mergeAgentTeamMember(teams, {
            id: event.data.memberRunId,
            teamRunId: event.data.teamRunId,
            toolCallId: event.data.parentToolCallId,
            subagentRunId: event.data.subagentRunId,
            title: '',
            task: '',
            status: event.data.error ? 'failed' : 'succeeded',
            error: event.data.error,
            finishedAt: new Date(deps.now()).toISOString(),
          })
          batch.teamRuns = teams.runs
        }
      })
    case 'team_start':
    case 'team_done':
      return withCurrentBatch(state, (_next, batch) => {
        const teams = createAgentTeamState(batch.teamRuns)
        mergeAgentTeamRun(teams, event.data)
        batch.teamRuns = teams.runs
      })
    case 'team_member_queued':
      return withCurrentBatch(state, (_next, batch) => {
        const teams = createAgentTeamState(batch.teamRuns)
        mergeAgentTeamMember(teams, event.data)
        batch.teamRuns = teams.runs
      })
    case 'thinking_start':
    case 'thinking_done':
      return reduceThinking(state, event, deps)
    case 'plan_start':
      return withCurrentBatch(state, (next, batch) => {
        finishOpenThinkingEntries(batch, deps.now())
        next.planGenerating = true
      })
    case 'plan_body':
      return withCurrentBatch(state, (next, batch) => {
        appendPlanBodyToBatch(batch, event.content)
        next.planGenerating = false
      })
  }
}
