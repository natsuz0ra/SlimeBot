<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertCircle, Check, Copy, CornerUpLeft, GitFork, Loader2 } from 'lucide-vue-next'
import ReplyToolSegment from '@/components/chat/ReplyToolSegment.vue'
import ChatCollapse from '@/components/chat/ChatCollapse.vue'
import HtmlRenderCard from '@/components/chat/HtmlRenderCard.vue'
import ThinkingBlock from '@/components/chat/ThinkingBlock.vue'
import PlanBlock from '@/components/chat/PlanBlock.vue'
import TypingDots from '@/components/chat/TypingDots.vue'
import AgentTeamBlock from '@/components/chat/AgentTeamBlock.vue'
import MessageImagePreviews from '@/components/chat/MessageImagePreviews.vue'
import ContextCompactionNotice from '@/components/chat/ContextCompactionNotice.vue'
import WebCitationsBar from '@/components/chat/WebCitationsBar.vue'
import { getAssistantMessageImages, renderMarkdown } from '@/utils/markdown'
import { vMarkdownHighlight } from '@/utils/markdownHighlight'
import { formatMessageTime } from '@/utils/messageTime'
import type { MessageItem, ToolCallItem } from '@/api/chat'
import type { ReplyTimelineEntry } from '@/types/chat'
import { useChatContext } from '@/composables/chat/useChatContext'
import { buildReplyDisplayRows, getReplyRows, getReplyTimestampVisibility, isCollapsibleActivityRow, splitReplyActivity, type ReplyToolSegmentStep } from '@/utils/replyActivity'
import { embedAgentTeamsInTimeline } from '@/utils/agentTeam'
import { shouldAutoExpandToolCall } from '@/utils/toolApprovalExpansion'
import { useChatStore } from '@/stores/chat'
import { useMarkdownCodeCopy } from '@/composables/chat/useMarkdownCodeCopy'
import { collectHtmlRenders } from '@/utils/htmlRender'
import { collectWebCitations } from '@/utils/toolDisplay'
import { useToast } from '@/composables/useToast'
import { copyTextToClipboard } from '@/utils/clipboard'
import { cleanAssistantReply } from '@/utils/composerReply'
import { getBatchApprovalToolCallIds, getSegmentApprovals } from '@/utils/toolApprovals'
import { placeReplyCompactions } from '@/utils/contextCompactionTimeline'

const props = defineProps<{
  item: MessageItem
  searchActive?: boolean
}>()

const ctx = useChatContext()
const store = useChatStore()
const { t } = useI18n()
const toast = useToast()
const { handleMarkdownClick, handleMarkdownLoad, handleMarkdownError, sendToTerminal } = useMarkdownCodeCopy()
const timelineId = useId()
const elapsedTick = ref(0)
let elapsedTimer: ReturnType<typeof setInterval> | undefined

const isStreaming = computed(() => ctx.isStreamingMessage(props.item.id))
const modelRetry = computed(() => isStreaming.value ? store.modelRetry : null)
const modelRetryLabel = computed(() => {
  const retry = modelRetry.value
  if (!retry) return ''
  elapsedTick.value
  const { attempt, maxAttempts, reason, nextRetryAt } = retry
  const deadline = nextRetryAt ? Date.parse(nextRetryAt) : 0
  const seconds = Math.max(0, Math.ceil((deadline - Date.now()) / 1000))
  return seconds > 0
    ? t('modelRetryWaiting', { attempt, maxAttempts, reason, seconds })
    : t('modelRetryRunning', { attempt, maxAttempts })
})
const isExpanded = computed(() => isStreaming.value || props.searchActive || !ctx.isReplyToolCollapsed(props.item.id))
const replyBatch = computed(() => store.replyBatches.find((batch) => batch.assistantMessageId === props.item.id))
const agentTeams = computed(() => replyBatch.value?.teamRuns ?? [])
const fullTimeline = computed(() => {
  const { id, content } = props.item
  const timeline = ctx.getReplyTimeline(id)
  if (timeline.length === 0 && ctx.isAssistantErrorMessage(id)) {
    const notice: ReplyTimelineEntry = { id, kind: 'notice', tone: 'error', content }
    return placeReplyCompactions([notice], store.contextCompactionActivities ?? [], props.item)
  }
  return embedAgentTeamsInTimeline(placeReplyCompactions(timeline, store.contextCompactionActivities ?? [], props.item), agentTeams.value)
})
const htmlRenders = computed(() => collectHtmlRenders(replyBatch.value?.toolCalls ?? [], props.item.sessionId))
const webCitations = computed(() => collectWebCitations(replyBatch.value?.toolCalls ?? []))
const nativeSearchIds = computed(() => new Set((replyBatch.value?.toolCalls ?? [])
  .filter(tool => tool.toolName === 'web_search' && tool.params?.native === true)
  .map(tool => tool.toolCallId)))
const sections = computed(() => splitReplyActivity(fullTimeline.value, htmlRenders.value, nativeSearchIds.value))
const showCollapseBar = computed(() => sections.value.activity.some(isCollapsibleActivityRow))
const expandedSegments = reactive(new Set<string>())
const toggledGroups = reactive(new Set<string>())
const toolSegments = computed(() => new Map(sections.value.activity.flatMap(row => {
  if (row.kind !== 'tools') return []
  const items: ToolCallItem[] = []
  const steps = row.steps.flatMap<ReplyToolSegmentStep>(step => {
    if (step.kind === 'thinking') return [step]
    const item = ctx.getReplyToolItem(props.item.id, step.toolCallId)
    if (!item) return []
    items.push(item)
    return [{ kind: 'tool', id: step.id, item }]
  })
  const needsApproval = items.some(tool => shouldAutoExpandToolCall(tool, ctx.getSubagentChildTools(props.item.id, tool.toolCallId)))
  return [[row.id, { items, steps, needsApproval }] as const]
})))
function isGroupExpanded(groupId: string) {
  if (isStreaming.value || props.searchActive) return true
  if (groupId === 'default') return isExpanded.value
  return toggledGroups.has(groupId) ? !isExpanded.value : isExpanded.value
}
function toggleCollapseGroup(groupId: string) {
  if (isStreaming.value || props.searchActive) return
  if (groupId === 'default') {
    ctx.toggleReplyCollapsed(props.item.id)
    return
  }
  if (!toggledGroups.delete(groupId)) toggledGroups.add(groupId)
}
function getSteeringTimestamp(messageId: string): number | undefined {
  const msg = store.messages.find(item => item.id === messageId)
  if (!msg?.createdAt) return undefined
  const parsed = Date.parse(msg.createdAt)
  return Number.isFinite(parsed) ? parsed : undefined
}
const baseRows = computed(() => getReplyRows(sections.value, {
  isExpanded: isExpanded.value,
  toolSegments: toolSegments.value,
  tools: replyBatch.value?.toolCalls ?? [],
}))
const renderedRows = computed(() => {
  if (isStreaming.value) elapsedTick.value
  const batch = replyBatch.value
  const turnStartedAt = typeof batch?.startedAt === 'number' ? batch.startedAt : undefined
  const turnFinishedAt = typeof batch?.finishedAt === 'number'
    ? batch.finishedAt
    : isStreaming.value
      ? Date.now()
      : (typeof turnStartedAt === 'number' && typeof batch?.durationMs === 'number'
          ? turnStartedAt + Math.max(0, batch.durationMs)
          : undefined)
  const rows = buildReplyDisplayRows(sections.value, {
    isExpanded: isExpanded.value,
    isGroupExpanded,
    toolSegments: toolSegments.value,
    tools: batch?.toolCalls ?? [],
    turnStartedAt,
    turnFinishedAt,
    getSteeringTimestamp,
  })
  let previous: { kind: string; activity: boolean } | undefined
  return rows.map(row => {
    const kind = row.kind === 'collapse_bar' ? 'collapse_bar' : row.kind === 'tools' ? 'tools' : row.entry.kind
    // Hidden rows do not contribute to the spacing of their visible neighbors.
    let spacing = 0
    if (row.visible) {
      if (!previous) {
        spacing = 0
      } else if (previous.kind === 'collapse_bar' || kind === 'collapse_bar') {
        spacing = 6
      } else if (previous.kind === 'html_render' || kind === 'html_render') {
        spacing = 6
      } else if ((previous.activity && kind === 'plan') || (row.activity && previous.kind === 'plan')) {
        spacing = 6
      } else if (previous.activity && row.activity) {
        spacing = previous.kind === 'text' || kind === 'text' ? 6 : 4
      } else {
        spacing = 6
      }
      previous = { kind, activity: row.activity }
    }
    return { ...row, segmentKind: kind, spacing }
  })
})
type TimelineRow = (typeof renderedRows.value)[number]
type TimelinePart =
  | { kind: 'row'; id: string; rows: [TimelineRow] }
  | { kind: 'fold'; id: string; groupId: string; open: boolean; rows: TimelineRow[] }

const timeline = computed(() => {
  const parts: TimelinePart[] = []
  const controls = new Map<string, string[]>()
  for (const row of renderedRows.value) {
    if (row.kind === 'collapse_bar') controls.set(row.groupId, [])
    if (!row.groupId || row.alwaysVisible) {
      parts.push({ kind: 'row', id: row.id, rows: [row] })
      continue
    }

    // Keep approvals, plans and notices at their original timeline positions.
    const previousPart = parts[parts.length - 1]
    if (previousPart?.kind === 'fold' && previousPart.groupId === row.groupId) {
      previousPart.rows.push(row)
      continue
    }

    const id = `${timelineId}-activity-${encodeURIComponent(row.id)}`
    parts.push({ kind: 'fold', id, groupId: row.groupId, open: row.visible, rows: [row] })
    controls.get(row.groupId)?.push(id)
  }
  return { parts, controls }
})

function settleCollapse() {
  if (!props.searchActive) ctx.settleToolExpansion?.()
}

function isLastFold(part: Extract<TimelinePart, { kind: 'fold' }>) {
  const ids = timeline.value.controls.get(part.groupId)
  return ids?.[ids.length - 1] === part.id
}

const markdownOptions = computed(() => ({
  codeCopyButton: true,
  deferHighlight: !isStreaming.value,
  terminalLabel: sendToTerminal ? t('terminalStage') : undefined,
  sessionId: props.item.sessionId,
  streaming: isStreaming.value,
}))
const replyMarkdownCache = new Map<string, string>()
watch([sections, markdownOptions, () => props.item.id], () => replyMarkdownCache.clear())

function renderReplyMarkdown(content: string) {
  const options = markdownOptions.value
  if (options.streaming) return renderMarkdown(content, options)
  const cached = replyMarkdownCache.get(content)
  if (cached !== undefined) return cached
  const html = renderMarkdown(content, options)
  replyMarkdownCache.set(content, html)
  return html
}

const assistantImages = computed(() => getAssistantMessageImages(
  renderedRows.value.flatMap(row => row.visible && row.kind === 'entry' && row.entry.kind === 'text' ? [row.entry.content] : []),
  props.item.sessionId,
))
const pendingApprovalIds = computed(() => getBatchApprovalToolCallIds(
  replyBatch.value?.toolCalls ?? [],
))
const showBatchApprovalActions = computed(() => {
  if (pendingApprovalIds.value.length < 2) return false
  const hasApprovals = (items: ToolCallItem[]) => getSegmentApprovals(
    items, id => ctx.getSubagentChildTools(props.item.id, id),
  ).length > 0
  const segments = [...toolSegments.value.values()].filter(segment => hasApprovals(segment.items))
  const teams = agentTeams.value.filter(team => hasApprovals((replyBatch.value?.toolCalls ?? [])
    .filter(tool => team.members.some(member => member.toolCallId === tool.toolCallId))))
  return segments.length + teams.length > 1
})
const isAwaitingStart = computed(() => store.pendingAssistantMessage?.id === props.item.id)
const isEmptyPlaceholder = computed(() => isAwaitingStart.value || ctx.isEmptyPlaceholder(props.item.id))
const isTypingPlaceholder = computed(() => isEmptyPlaceholder.value && ctx.waiting.value
  && (store.pendingAssistantMessage ? isAwaitingStart.value : isStreaming.value))
const persistedMessageId = computed(() => {
  if (!props.item.sessionId) return undefined
  return props.item.persistedId ?? (typeof props.item.seq === 'number' ? props.item.id : undefined)
})
const replyText = computed(() => cleanAssistantReply(props.item.content, ctx.getReplyTimeline(props.item.id)))
const showWebCitations = computed(() => (
  !isStreaming.value
  && webCitations.value.length > 0
  && !ctx.isAssistantErrorMessage(props.item.id)
  && !fullTimeline.value.some(entry => entry.kind === 'notice' && entry.tone === 'error')
  && sections.value.output.some(
    row => row.kind === 'entry' && (row.entry.kind === 'text' || row.entry.kind === 'plan' || row.entry.kind === 'html_render'),
  )
))
const showMessageActions = computed(() => !isStreaming.value && !isEmptyPlaceholder.value && Boolean(replyText.value))
const copied = ref(false)
let copyTimer: ReturnType<typeof setTimeout> | undefined

async function copyReply() {
  if (!await copyTextToClipboard(replyText.value)) {
    toast.error(t('messageCopyFailed'))
    return
  }
  toast.success(t('messageCopySuccess'))
  copied.value = true
  clearTimeout(copyTimer)
  copyTimer = setTimeout(() => { copied.value = false }, 1500)
}

const messageTime = computed(() => formatMessageTime(props.item.createdAt))
const timestampVisibility = computed(() => getReplyTimestampVisibility(baseRows.value, {
  showCollapseBar: showCollapseBar.value,
  hasMessageTime: Boolean(messageTime.value),
  isEmptyPlaceholder: isEmptyPlaceholder.value,
  isStreaming: isStreaming.value,
  showBottomActions: showMessageActions.value,
}))
const currentSessionHasPendingPlanConfirmation = computed(() => (
  !!store.pendingPlanConfirmation &&
  store.pendingPlanConfirmation.sessionId === store.currentSessionId
))
const lastReadyPlanId = computed(() => {
  const entries = fullTimeline.value
  for (let index = entries.length - 1; index >= 0; index--) {
    const entry = entries[index]
    if (entry?.kind === 'plan' && !entry.generating) return entry.id
  }
  return undefined
})
const elapsedMs = computed(() => {
  elapsedTick.value
  return ctx.getReplyElapsedMs(props.item.id)
})

function formatDuration(ms: number | undefined) {
  if (typeof ms !== 'number') return '--'
  const safeMs = Math.max(0, ms)
  if (safeMs < 1000) return `${safeMs}ms`
  if (safeMs < 60_000) return `${(safeMs / 1000).toFixed(1)}s`
  const minutes = Math.floor(safeMs / 60_000)
  const seconds = Math.floor((safeMs % 60_000) / 1000)
  return `${minutes}m ${seconds}s`
}

const elapsedLabel = computed(() => elapsedMs.value === undefined
  ? t('replyProcess')
  : t('replyProcessElapsed', { duration: formatDuration(elapsedMs.value) }))

function collapseBarLabel(row: { useTotalElapsed: boolean; durationMs?: number }) {
  if (row.useTotalElapsed) return elapsedLabel.value
  if (typeof row.durationMs === 'number') {
    return t('replyProcessElapsed', { duration: formatDuration(row.durationMs) })
  }
  return t('replyProcess')
}

function toggleToolSegment(id: string) {
  if (!expandedSegments.delete(id)) expandedSegments.add(id)
}

function stopElapsedTimer() {
  if (!elapsedTimer) return
  clearInterval(elapsedTimer)
  elapsedTimer = undefined
}

watch(
  isStreaming,
  (active) => {
    stopElapsedTimer()
    if (!active) return
    elapsedTimer = setInterval(() => {
      elapsedTick.value += 1
    }, 250)
  },
  { immediate: true },
)

watch(
  () => props.item.id,
  () => {
    toggledGroups.clear()
    expandedSegments.clear()
  },
)

onUnmounted(() => {
  stopElapsedTimer()
  clearTimeout(copyTimer)
})
</script>

<template>
  <div class="assistant-reply-body min-w-0 text-sm leading-relaxed w-full">
    <div v-if="renderedRows.length > 0" class="assistant-reply-timeline">
      <component
        :is="part.kind === 'fold' ? ChatCollapse : 'div'"
        v-for="part in timeline.parts"
        :key="part.id"
        class="assistant-reply-part"
        v-bind="part.kind === 'fold' ? {
          id: part.id,
          open: part.open,
          animate: !searchActive && !isStreaming,
          onSettled: isLastFold(part) ? settleCollapse : undefined,
        } : {}"
      >
        <div
          v-for="row in part.rows"
          :key="row.id"
          class="assistant-reply-segment"
          :class="[`assistant-reply-segment--${row.segmentKind}`, { 'assistant-reply-segment--activity': row.activity }]"
          :style="{ '--reply-segment-spacing': `${row.spacing}px` }"
        >
          <button
            v-if="row.kind === 'collapse_bar'"
            type="button"
            class="reply-collapse-bar"
            :aria-expanded="row.expanded ? 'true' : 'false'"
            :aria-controls="timeline.controls.get(row.groupId)?.join(' ') || undefined"
            :disabled="isStreaming || searchActive"
            @click="toggleCollapseGroup(row.groupId)"
          >
            <span class="reply-collapse-time">{{ collapseBarLabel(row) }}</span>
            <svg
              class="reply-collapse-arrow"
              :class="{ 'reply-collapse-arrow--open': row.expanded }"
              viewBox="0 0 16 16"
              width="14"
              height="14"
              fill="none"
              stroke="currentColor"
              stroke-width="2"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M4 6l4 4 4-4" />
            </svg>
            <time
              v-if="row.useTotalElapsed && timestampVisibility.showCollapseBarTimestamp && messageTime"
              class="reply-collapse-timestamp"
              :datetime="item.createdAt"
              v-tooltip="messageTime.full"
            >{{ messageTime.label }}</time>
          </button>

          <ReplyToolSegment
            v-else-if="row.kind === 'tools'"
            :message-id="item.id"
            :items="toolSegments.get(row.id)?.items ?? []"
            :steps="toolSegments.get(row.id)?.steps ?? []"
            :expanded="expandedSegments.has(row.id)"
            :pending-questions="replyBatch?.id === store.currentBatchId ? store.pendingQuestions : null"
            @submit-answers="store.submitQuestionAnswers"
            @cancel-answers="store.cancelQuestionAnswers"
            @toggle="toggleToolSegment(row.id)"
            @expanded="ctx.settleToolExpansion?.()"
          />

          <AgentTeamBlock
            v-else-if="row.entry.kind === 'agent_team'"
            :team="row.entry.team"
            :tool-calls="replyBatch?.toolCalls ?? []"
            @approve="ctx.approveToolCall($event, true)"
            @reject="ctx.approveToolCall($event, false)"
          />

          <HtmlRenderCard
            v-else-if="row.entry.kind === 'html_render'"
            :session-id="item.sessionId"
            :render="row.entry.render"
            :streaming="isStreaming"
          />

          <ThinkingBlock
            v-else-if="row.entry.kind === 'thinking'"
            :content="row.entry.content"
            :done="row.entry.done"
            :duration-ms="row.entry.durationMs"
          />

          <div
            v-else-if="row.entry.kind === 'text'"
            class="bubble-markdown sb-text-primary"
            :class="{ 'assistant-process-text sb-scrollbar': row.activity }"
            v-markdown-highlight="!isStreaming"
            v-html="renderReplyMarkdown(row.entry.content)"
            @click="handleMarkdownClick"
            @load.capture="handleMarkdownLoad"
            @error.capture="handleMarkdownError"
          />

          <template v-else-if="row.entry.kind === 'notice'">
            <div v-if="row.entry.tone === 'error'" class="assistant-error-card" role="alert">
              <AlertCircle class="assistant-error-icon" :size="16" aria-hidden="true" />
              <div class="min-w-0">
                <div class="assistant-error-title">{{ t('assistantReplyFailed') }}</div>
                <div class="assistant-error-detail">{{ row.entry.content }}</div>
              </div>
            </div>
            <div v-else class="assistant-context-notice">{{ row.entry.content }}</div>
          </template>

          <ContextCompactionNotice v-else-if="row.entry.kind === 'context_compaction'" :state="row.entry.state" />

          <PlanBlock
            v-else-if="row.entry.kind === 'plan'"
            :content="row.entry.content"
            :generating="row.entry.generating ?? false"
            :active-target="currentSessionHasPendingPlanConfirmation && row.entry.id === lastReadyPlanId"
          />

          <slot v-else-if="row.entry.kind === 'steering'" name="steering" :message-id="row.entry.messageId" />
        </div>
      </component>
    </div>
    <MessageImagePreviews :key="item.id" :images="assistantImages" />

    <div v-if="showBatchApprovalActions" class="reply-approval-actions">
      <button type="button" class="reply-approval-btn reply-approval-btn--approve" @click="ctx.approveAllPendingToolCalls()">
        <span class="control-label">{{ t('toolCallApproveAll') }}</span>
      </button>
      <button type="button" class="reply-approval-btn reply-approval-btn--reject" @click="ctx.rejectAllPendingToolCalls()">
        <span class="control-label">{{ t('toolCallRejectAll') }}</span>
      </button>
    </div>

    <div v-if="modelRetry" class="assistant-model-retry" role="status">
      <Loader2 :size="14" class="animate-spin-icon" aria-hidden="true" />
      <span>{{ modelRetryLabel }}</span>
    </div>
    <div v-else-if="isTypingPlaceholder" class="assistant-typing-placeholder">
      <TypingDots />
    </div>

    <WebCitationsBar v-if="showWebCitations" :key="item.id" :sources="webCitations" />

    <div v-if="showMessageActions || (timestampVisibility.showBottomTimestamp && messageTime)" class="assistant-message-meta">
      <div v-if="showMessageActions" class="assistant-message-actions" role="group" :aria-label="t('messageActions')">
        <button type="button" class="assistant-message-action" :disabled="!replyText"
          :aria-label="t('copyMessage')" v-tooltip="t('copyMessage')" @click="copyReply">
          <component :is="copied ? Check : Copy" :size="14" aria-hidden="true" />
        </button>
        <button v-if="persistedMessageId && ctx.forkFromMessage && !ctx.forkingSession?.value"
          type="button" class="assistant-message-action"
          :aria-label="t('messageForkFromHere')" v-tooltip="t('messageForkFromHere')"
          @click="ctx.forkFromMessage(persistedMessageId)">
          <GitFork :size="14" aria-hidden="true" />
        </button>
        <button v-if="ctx.replyToMessage && !ctx.isMessagePlatformSession?.value"
          type="button" class="assistant-message-action" :disabled="!replyText"
          :aria-label="t('messageReplyAction')" v-tooltip="t('messageReplyAction')"
          @click="ctx.replyToMessage(item)">
          <CornerUpLeft :size="14" aria-hidden="true" />
        </button>
      </div>
      <time v-if="timestampVisibility.showBottomTimestamp && messageTime" class="assistant-message-timestamp"
        :datetime="item.createdAt" v-tooltip="messageTime.full">{{ messageTime.label }}</time>
    </div>
  </div>
</template>

<style scoped>
.assistant-reply-body {
  position: relative;
  display: flex;
  flex-direction: column;
  max-width: 100%;
}

.assistant-reply-body > :is(.reply-approval-actions, .assistant-typing-placeholder, .assistant-model-retry):not(:first-child) {
  margin-top: 6px;
}

.assistant-model-retry {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--text-secondary);
  font-size: 12px;
  overflow-wrap: anywhere;
}

.assistant-model-retry svg { flex-shrink: 0; }

.assistant-reply-timeline {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.assistant-typing-placeholder {
  min-height: 40px;
  display: flex;
  align-items: center;
}

.reply-approval-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  width: min(100%, 680px);
}

.reply-approval-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 28px;
  padding: 0 12px;
  border-radius: 7px;
  font-size: 13px;
  font-weight: 500;
  line-height: 1.25;
  cursor: pointer;
  transition: background-color 130ms ease, border-color 130ms ease, color 130ms ease, opacity 130ms ease, transform 90ms ease;
}

.reply-approval-btn:active {
  transform: scale(0.98);
}

.reply-approval-btn--approve {
  color: #ffffff;
  background: var(--sb-brand);
  border: 1px solid var(--sb-brand);
}

.reply-approval-btn--approve:hover {
  background: var(--sb-brand-hover);
  border-color: var(--sb-brand-hover);
}

.reply-approval-btn--locate {
  color: var(--text-secondary);
  background: transparent;
  border: 1px solid var(--border-subtle);
}

.reply-approval-btn--locate:hover {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.reply-approval-btn--reject {
  color: var(--text-secondary);
  background: var(--input-bg);
  border: 1px solid var(--border-default, var(--border-subtle));
}

.reply-approval-btn--reject:hover {
  color: var(--color-danger);
  background: var(--danger-alpha-04);
  border-color: var(--danger-alpha-24);
}

.assistant-reply-part {
  display: flow-root;
  min-width: 0;
}

.assistant-reply-segment {
  display: flow-root;
  margin-top: var(--reply-segment-spacing);
  overflow: clip;
}

.reply-collapse-bar {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-height: 26px;
  padding: 3px 6px;
  border-bottom: 1px solid var(--border-subtle);
  color: var(--text-muted);
  cursor: pointer;
  text-align: left;
  transition: background-color 150ms ease, border-color 150ms ease, color 150ms ease;
}

.reply-collapse-bar:hover {
  border-color: var(--tool-card-border-hover);
  background: var(--bg-hover);
  color: var(--text-primary);
}

.reply-collapse-bar:disabled {
  cursor: default;
}

.reply-collapse-bar:disabled:hover {
  color: var(--text-secondary);
}

.reply-collapse-bar:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
}

.reply-collapse-time {
  min-width: 0;
  color: inherit;
  font-size: 13px;
  font-weight: 550;
  line-height: 1.2;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.reply-collapse-arrow {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  color: var(--tool-summary-text);
  font-size: 0;
  flex-shrink: 0;
  transition: transform 150ms ease;
  transform: rotate(-90deg);
}

.reply-collapse-arrow--open {
  transform: rotate(0deg);
}

.reply-collapse-timestamp {
  margin-left: auto;
  flex-shrink: 0;
  font-size: 11px;
  line-height: 1;
  font-weight: 400;
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  user-select: none;
  letter-spacing: 0.01em;
  opacity: 0;
  transition: opacity 0.2s ease;
}

.assistant-reply-body:hover .reply-collapse-timestamp,
.assistant-reply-body:focus-within .reply-collapse-timestamp {
  opacity: 1;
}

.assistant-message-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 26px;
  margin-top: 4px;
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.2s ease;
}

.assistant-reply-body:hover .assistant-message-meta,
.assistant-reply-body:focus-within .assistant-message-meta {
  opacity: 1;
  pointer-events: auto;
}

.assistant-message-actions {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  height: 26px;
}

.assistant-message-action {
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border-radius: 8px;
  color: var(--text-muted);
  cursor: pointer;
}

.assistant-message-action:not(:disabled):is(:hover, :focus-visible) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.assistant-message-action:disabled {
  opacity: 0.45;
  cursor: default;
}

.assistant-message-timestamp {
  display: inline-flex;
  align-items: center;
  height: 26px;
  font-size: 11px;
  line-height: 1;
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  user-select: none;
  letter-spacing: 0.01em;
}

@media (hover: none), (pointer: coarse) {
  .reply-collapse-timestamp,
  .assistant-message-meta {
    opacity: 0.72;
    pointer-events: auto;
  }
}

.assistant-reply-segment--thinking,
.assistant-reply-segment--tools,
.assistant-reply-segment--agent_team,
.assistant-reply-segment--notice,
.assistant-reply-segment--plan {
  max-width: 100%;
}

.assistant-context-notice {
  display: inline-flex;
  max-width: 100%;
  border: 1px solid var(--tool-section-border);
  border-radius: 8px;
  background: var(--tool-section-bg);
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 560;
  line-height: 1.35;
  padding: 6px 9px;
}

.assistant-error-card {
  display: inline-flex;
  align-items: flex-start;
  gap: 8px;
  max-width: 100%;
  border: 1px solid var(--tool-error-border);
  border-radius: 10px;
  background: var(--tool-error-bg);
  padding: 10px 12px;
  font-size: 13px;
  line-height: 1.4;
}

.assistant-error-icon,
.assistant-error-title {
  color: var(--tool-error-text);
}

.assistant-error-icon {
  flex-shrink: 0;
  margin-top: 1px;
}

.assistant-error-title {
  font-weight: 600;
}

.assistant-error-detail {
  margin-top: 2px;
  color: var(--text-primary);
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.assistant-reply-segment--activity .assistant-process-text {
  max-height: min(280px, 36dvh);
  overflow-y: auto;
  scrollbar-gutter: stable;
  color: var(--text-secondary);
}

.assistant-reply-segment--thinking.assistant-reply-segment--activity :deep(.thinking-block) {
  border: 0;
  border-radius: 6px;
  background: transparent;
}

.assistant-reply-segment--thinking.assistant-reply-segment--activity :deep(.thinking-summary) {
  min-height: 24px;
  padding: 3px 6px;
  gap: 6px;
  font-size: 12px;
  border-radius: 6px;
}

.assistant-reply-segment--thinking.assistant-reply-segment--activity :deep(.thinking-dot) {
  margin-inline: 2.5px;
}

.assistant-reply-segment--thinking.assistant-reply-segment--activity :deep(.thinking-content) {
  margin: 2px 8px 6px 10px;
  padding: 4px 8px;
}

.assistant-reply-segment--steering { overflow: visible; }

@media (prefers-reduced-motion: reduce) {
  .reply-collapse-bar,
  .reply-collapse-arrow,
  .reply-collapse-timestamp,
  .assistant-message-meta {
    transition: none;
  }
}
</style>
