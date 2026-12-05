<script setup lang="ts">
import { computed, inject, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { cooperativeAPI } from '@/api/cooperative'
import type { MessageItem, SessionHistoryPayload, ToolCallItem } from '@/api/chat'
import type { ToolTimelineEntry } from '@/types/chat'
import ChatMessageItem from '@/components/chat/ChatMessageItem.vue'
import ToolExecutionDetailDialog from '@/components/chat/ToolExecutionDetailDialog.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { CHAT_CONTEXT_KEY, provideChatContext } from '@/composables/chat/useChatContext'
import { buildReplyBatchesFromHistory, getCollapsedReplyTimeline, hasCollapsibleReplyContent, type AssistantReplyBatch } from '@/utils/replyBatchBuilder'
import { isTodoUpdateTool, omitTodoUpdateTimeline } from '@/utils/replyActivity'
import { materializeStoppedMessages } from '@/utils/chatMessages'

const props = defineProps<{
  agentId: string
  status?: string
  activity?: string
  fallbackTask?: string
  fallbackAnswer?: string
  fallbackError?: string
  refreshSignal?: string
}>()

const { t, locale } = useI18n()
const english = computed(() => locale.value.startsWith('en'))
const parentChatContext = inject(CHAT_CONTEXT_KEY, null)

const messages = ref<MessageItem[]>([])
const replyBatches = ref<AssistantReplyBatch[]>([])
const hasMore = ref(false)
const loading = ref(false)
const loadingOlder = ref(false)
const loadFailed = ref(false)
const toolDetailVisible = ref(false)
const toolDetailBatchId = ref('')
const toolDetailDialogWidth = 'min(688px, calc(100vw - 36px))'
let abortController: AbortController | undefined
let loadSeq = 0

const isRunning = computed(() => ['running', 'waiting', 'stopping'].includes(props.status || ''))

const renderedMessages = computed<MessageItem[]>(() => {
  if (messages.value.length > 0) return messages.value
  const synthetic: MessageItem[] = []
  if (props.fallbackTask?.trim()) {
    synthetic.push({
      id: `fallback-task-${props.agentId}`,
      sessionId: props.agentId,
      role: 'user',
      content: props.fallbackTask,
      createdAt: '',
    })
  }
  if (props.fallbackAnswer?.trim()) {
    synthetic.push({
      id: `fallback-answer-${props.agentId}`,
      sessionId: props.agentId,
      role: 'assistant',
      content: props.fallbackAnswer,
      createdAt: '',
    })
  }
  return synthetic
})

function findBatch(messageId: string) {
  return replyBatches.value.find(batch => batch.assistantMessageId === messageId)
}

function topLevelToolCalls(batch: { toolCalls: ToolCallItem[] }) {
  return batch.toolCalls.filter(tc => !tc.parentToolCallId)
}

function getReplyToolCount(messageId: string) {
  const batch = findBatch(messageId)
  return batch ? topLevelToolCalls(batch).length : 0
}

function getReplyToolSummary(messageId: string) {
  const batch = findBatch(messageId)
  if (!batch) return ''
  const calls = topLevelToolCalls(batch)
  const count = calls.length
  if (count === 0) return ''
  if (batch.collapsed) return t('toolExecutionCount', { count })
  const latest = calls[count - 1]
  if (!latest) return t('toolExecutionCount', { count })
  if (latest.status === 'completed') return t('toolExecutionSuccess', { command: latest.toolName })
  if (latest.status === 'error') return t('toolExecutionFailed', { command: latest.toolName })
  return t('toolExecutionCount', { count })
}

function getReplyTimeline(messageId: string) {
  const batch = findBatch(messageId)
  return batch ? omitTodoUpdateTimeline(batch.timeline, batch.toolCalls) : []
}

function getVisibleReplyTimeline(messageId: string) {
  const batch = findBatch(messageId)
  if (!batch) return []
  const timeline = getReplyTimeline(messageId)
  return batch.collapsed ? getCollapsedReplyTimeline(timeline) : timeline
}

function getReplyToolItem(messageId: string, toolCallId: string) {
  return findBatch(messageId)?.toolCalls.find(item => item.toolCallId === toolCallId)
}

function getSubagentChildTools(messageId: string, parentToolCallId: string) {
  return findBatch(messageId)?.toolCalls.filter(tc => tc.parentToolCallId === parentToolCallId && !isTodoUpdateTool(tc)) || []
}

function shouldShowInlineToolCall(messageId: string, toolCallId: string) {
  const item = getReplyToolItem(messageId, toolCallId)
  if (!item || item.parentToolCallId) return false
  if (item.requiresApproval) return true
  return item.toolName === 'run_subagent'
}

function isReplyToolCollapsed(messageId: string) {
  return findBatch(messageId)?.collapsed ?? false
}

function toggleReplyCollapsed(messageId: string) {
  const batch = findBatch(messageId)
  if (batch) batch.collapsed = !batch.collapsed
}

function getReplyElapsedMs(messageId: string) {
  const batch = findBatch(messageId)
  if (!batch) return undefined
  if (typeof batch.durationMs === 'number') return batch.durationMs
  if (typeof batch.startedAt === 'number' && typeof batch.finishedAt === 'number') {
    return Math.max(0, batch.finishedAt - batch.startedAt)
  }
  return undefined
}

function shouldShowReplyCollapseBar(messageId: string) {
  const batch = findBatch(messageId)
  if (!batch) return false
  return hasCollapsibleReplyContent(batch.timeline, batch.toolCalls)
}

function isEmptyPlaceholder(messageId: string) {
  const batch = findBatch(messageId)
  if (!batch || batch.collapsed) return false
  const msg = renderedMessages.value.find(m => m.id === messageId)
  return !!msg && msg.content === '' && batch.timeline.length === 0
}

function openToolDetail(messageId: string) {
  const batch = findBatch(messageId)
  if (!batch || batch.toolCalls.length === 0) return
  toolDetailBatchId.value = batch.id
  toolDetailVisible.value = true
}

const toolDetailItems = computed(() => replyBatches.value.find(b => b.id === toolDetailBatchId.value)?.toolCalls.filter(tool => !isTodoUpdateTool(tool)) || [])
const toolDetailToolTimeline = computed<ToolTimelineEntry[]>(() => {
  const batch = replyBatches.value.find(b => b.id === toolDetailBatchId.value)
  return (batch ? omitTodoUpdateTimeline(batch.timeline, batch.toolCalls) : [])
    .filter((entry): entry is ToolTimelineEntry => entry.kind === 'thinking' || 'toolCallId' in entry)
})

provideChatContext({
  sendToTerminal: parentChatContext?.sendToTerminal,
  openWorkspaceDiff: parentChatContext?.openWorkspaceDiff,
  waiting: computed(() => isRunning.value),
  planGenerating: computed(() => false),
  canEditUserMessage: () => false,
  rollingBackMessage: computed(() => false),
  isStreamingMessage: () => false,
  getReplyToolCount,
  getReplyToolSummary,
  getReplyTimeline,
  getVisibleReplyTimeline,
  getReplyToolItem,
  getSubagentChildTools,
  shouldShowInlineToolCall,
  isReplyToolCollapsed,
  toggleReplyCollapsed,
  getReplyElapsedMs,
  shouldShowReplyCollapseBar,
  isEmptyPlaceholder,
  openToolDetail,
  approveToolCall: () => {},
  approveAllPendingToolCalls: () => {},
  rejectAllPendingToolCalls: () => {},
  rollbackMessageForEdit: async () => {},
  isFailedUserMessage: () => false,
  isAssistantErrorMessage: () => false,
  isChatAssistantAvatarAnimated: () => false,
  sendBlockedOfflineText: computed(() => ''),
  toolExecutionDetailTitle: computed(() => t('toolExecutionDetail')),
})

function applyHistoryPage(agentId: string, payload: SessionHistoryPayload, prepend: boolean) {
  const stoppedText = t('assistantStopped')
  const materialized = materializeStoppedMessages(payload.messages || [], stoppedText)
  const incomingBatches = buildReplyBatchesFromHistory(agentId, payload)
  // Keep collapsed state for already expanded/collapsed messages across background refreshes.
  const collapsedByMsg = new Map(replyBatches.value.map(b => [b.assistantMessageId, b.collapsed]))
  for (const batch of incomingBatches) {
    if (collapsedByMsg.has(batch.assistantMessageId)) {
      batch.collapsed = collapsedByMsg.get(batch.assistantMessageId)!
    } else {
      // In subagent detail view, default to expanded so tools & thinking are immediately visible like the chat view.
      batch.collapsed = false
    }
  }
  if (prepend) {
    const existingIds = new Set(messages.value.map(m => m.id))
    messages.value = [...materialized.filter(m => !existingIds.has(m.id)), ...messages.value]
    const existingBatchIds = new Set(replyBatches.value.map(b => b.assistantMessageId))
    replyBatches.value = [...incomingBatches.filter(b => !existingBatchIds.has(b.assistantMessageId)), ...replyBatches.value]
  } else {
    messages.value = materialized
    replyBatches.value = incomingBatches
  }
  hasMore.value = Boolean(payload.hasMore)
}

async function fetchMessages(older = false, silent = false) {
  const id = props.agentId
  if (!id) return
  if (older && (loadingOlder.value || !hasMore.value)) return
  if (!older) abortController?.abort()
  const controller = new AbortController()
  if (!older) abortController = controller
  const seq = ++loadSeq
  if (older) loadingOlder.value = true
  else if (!silent) loading.value = true
  loadFailed.value = false
  try {
    const first = older ? messages.value[0] : undefined
    const payload = await cooperativeAPI.messages(
      id,
      older && first && typeof first.seq === 'number'
        ? { limit: 50, before: first.createdAt, beforeSeq: first.seq }
        : { limit: 50 },
      controller.signal,
    )
    if (controller.signal.aborted || seq !== loadSeq || props.agentId !== id) return
    applyHistoryPage(id, payload, older)
  } catch {
    if (!controller.signal.aborted && seq === loadSeq && !silent) loadFailed.value = true
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      loadingOlder.value = false
    }
  }
}

watch(() => props.agentId, () => {
  abortController?.abort()
  messages.value = []
  replyBatches.value = []
  hasMore.value = false
  loadFailed.value = false
  void fetchMessages(false, false)
}, { immediate: true })

watch(() => props.refreshSignal, (next, prev) => {
  if (!props.agentId || next === prev) return
  void fetchMessages(false, true)
})

onUnmounted(() => {
  abortController?.abort()
})
</script>

<template>
  <div class="subagent-chat-timeline">
    <button
      v-if="hasMore"
      type="button"
      class="subagent-load-more"
      :disabled="loadingOlder"
      @click="fetchMessages(true)"
    >
      <LoadingSpinner v-if="loadingOlder" size-class="w-3.5 h-3.5" />
      <span>{{ english ? 'Load earlier messages' : '加载更早消息' }}</span>
    </button>

    <div v-if="loading && !renderedMessages.length" class="subagent-loading">
      <LoadingSpinner size-class="w-4 h-4" />
      <span>{{ t('loading') }}</span>
    </div>

    <div v-else-if="loadFailed && !renderedMessages.length" class="subagent-error-row">
      <span>{{ english ? 'Failed to load agent conversation.' : '加载子代理会话失败。' }}</span>
      <button type="button" class="subagent-retry-btn" @click="fetchMessages(false)">{{ english ? 'Retry' : '重试' }}</button>
    </div>

    <div v-if="renderedMessages.length" class="subagent-messages">
      <div v-for="item in renderedMessages" :key="item.id" class="min-w-0">
        <ChatMessageItem :item="item" />
      </div>
    </div>

    <div v-if="isRunning" class="subagent-live-bar">
      <LoadingSpinner size-class="w-3.5 h-3.5" />
      <span class="truncate">{{ activity || (english ? 'Agent is working…' : '子代理正在执行…') }}</span>
    </div>

    <div v-if="fallbackError" class="subagent-turn-error" role="alert">
      {{ fallbackError }}
    </div>

    <ToolExecutionDetailDialog
      :visible="toolDetailVisible"
      :width="toolDetailDialogWidth"
      :items="toolDetailItems"
      :tool-timeline="toolDetailToolTimeline"
      @update:visible="toolDetailVisible = $event"
    />
  </div>
</template>

<style scoped>
.subagent-chat-timeline {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
}

.subagent-messages {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
}

.subagent-load-more {
  align-self: center;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 12px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
  color: var(--text-secondary);
  font-size: 11px;
  cursor: pointer;
  transition: background 140ms ease, color 140ms ease;
}

.subagent-load-more:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.subagent-loading,
.subagent-error-row {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 28px 12px;
  color: var(--text-muted);
  font-size: 12px;
}

.subagent-retry-btn {
  padding: 3px 10px;
  border-radius: 6px;
  border: 1px solid var(--border-default);
  background: var(--bg-main);
  color: var(--text-primary);
  font-size: 12px;
  cursor: pointer;
}

.subagent-live-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 10px;
  border-radius: 9px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
  color: var(--text-secondary);
  font-size: 12px;
  min-width: 0;
}

.subagent-turn-error {
  padding: 10px 12px;
  border-radius: 9px;
  background: var(--danger-alpha-08);
  border: 1px solid var(--danger-alpha-20);
  color: var(--color-danger);
  font-size: 12px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
</style>
