<script setup lang="ts">
import { TransitionGroup, computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ToolCallInline from '@/components/chat/ToolCallInline.vue'
import LightweightToolGroup from '@/components/chat/LightweightToolGroup.vue'
import ThinkingBlock from '@/components/chat/ThinkingBlock.vue'
import PlanBlock from '@/components/chat/PlanBlock.vue'
import TypingDots from '@/components/chat/TypingDots.vue'
import AgentTeamBlock from '@/components/chat/AgentTeamBlock.vue'
import { renderMarkdown } from '@/utils/markdown'
import type { MessageItem } from '@/api/chat'
import { useChatContext } from '@/composables/chat/useChatContext'
import { getCollapsedReplyTimeline } from '@/utils/replyBatchBuilder'
import { embedAgentTeamsInTimeline, findAgentTeamPendingTool } from '@/utils/agentTeam'
import { buildLightweightToolTimelineRows } from '@/utils/toolDisplay'
import { useChatStore } from '@/stores/chat'
import { useMarkdownCodeCopy } from '@/composables/chat/useMarkdownCodeCopy'

const props = defineProps<{
  item: MessageItem
}>()

const ctx = useChatContext()
const store = useChatStore()
const { t } = useI18n()
const { handleMarkdownClick, handleMarkdownError, sendToTerminal } = useMarkdownCodeCopy()
const elapsedTick = ref(0)
let elapsedTimer: ReturnType<typeof setInterval> | undefined

const isStreaming = computed(() => ctx.isStreamingMessage(props.item.id))
const showCollapseBar = computed(() => ctx.shouldShowReplyCollapseBar(props.item.id))
const isExpanded = computed(() => isStreaming.value || !ctx.isReplyToolCollapsed(props.item.id))
const replyBatch = computed(() => store.replyBatches.find((batch) => batch.assistantMessageId === props.item.id))
const agentTeams = computed(() => replyBatch.value?.teamRuns ?? [])
const fullTimeline = computed(() => embedAgentTeamsInTimeline(ctx.getReplyTimeline(props.item.id), agentTeams.value))
const collapsedEntryIds = computed(() => {
  const baseTimeline = fullTimeline.value.filter((entry) => entry.kind !== 'agent_team')
  const keptIds = new Set(getCollapsedReplyTimeline(baseTimeline).map((entry) => entry.id))
  const tools = replyBatch.value?.toolCalls ?? []
  for (const entry of fullTimeline.value) {
    if (entry.kind === 'agent_team' && entry.team.members.some((member) => findAgentTeamPendingTool(member, tools))) {
      keptIds.add(entry.id)
    }
  }
  return keptIds
})
const renderedTimeline = computed(() => (
  isExpanded.value
    ? fullTimeline.value
    : fullTimeline.value.filter((entry) => collapsedEntryIds.value.has(entry.id))
))
const renderedRows = computed(() =>
  buildLightweightToolTimelineRows(renderedTimeline.value, (toolCallId) => ctx.getReplyToolItem(props.item.id, toolCallId)),
)
const pendingApprovalIds = computed(() => fullTimeline.value
  .filter((entry) => entry.kind === 'tool_start')
  .map((entry) => entry.kind === 'tool_start' ? ctx.getReplyToolItem(props.item.id, entry.toolCallId) : undefined)
  .filter((tool) => tool && tool.status === 'pending' && tool.toolName !== 'ask_questions')
  .map((tool) => tool!.toolCallId))
const showBatchApprovalActions = computed(() => pendingApprovalIds.value.length > 1)
const isTypingPlaceholder = computed(() => ctx.isEmptyPlaceholder(props.item.id) && ctx.waiting)
const currentSessionHasPendingPlanConfirmation = computed(() => (
  !!store.pendingPlanConfirmation &&
  store.pendingPlanConfirmation.sessionId === store.currentSessionId
))
const lastReadyPlanIndex = computed(() => {
  for (let index = renderedTimeline.value.length - 1; index >= 0; index -= 1) {
    const entry = renderedTimeline.value[index]
    if (entry?.kind !== 'plan') continue
    if (entry.generating) continue
    return index
  }
  return -1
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

const elapsedLabel = computed(() => t('replyElapsed', { duration: formatDuration(elapsedMs.value) }))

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

onUnmounted(() => {
  stopElapsedTimer()
})
</script>

<template>
  <div class="assistant-reply-body min-w-0 text-sm leading-relaxed w-full">
    <button
      v-if="showCollapseBar"
      type="button"
      class="reply-collapse-bar"
      :aria-expanded="isExpanded ? 'true' : 'false'"
      :disabled="isStreaming"
      @click="ctx.toggleReplyCollapsed(item.id)"
    >
      <span class="reply-collapse-time">{{ elapsedLabel }}</span>
      <svg
        class="reply-collapse-arrow"
        :class="{ 'reply-collapse-arrow--open': isExpanded }"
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
    </button>

    <TransitionGroup
      v-if="renderedTimeline.length > 0"
      name="reply-segment"
      tag="div"
      class="assistant-reply-timeline"
    >
      <div
        v-for="(row, index) in renderedRows"
        :key="row.kind === 'lightweight_tool_group' ? row.id : row.entry.id"
        class="assistant-reply-segment"
        :class="[
          `assistant-reply-segment--${row.kind === 'lightweight_tool_group' ? 'tool_start' : row.entry.kind}`,
          index === 0 ? 'assistant-reply-segment--first-visible' : '',
        ]"
      >
        <div class="assistant-reply-segment-inner">
          <LightweightToolGroup
            v-if="row.kind === 'lightweight_tool_group'"
            :items="row.items"
            :running-override="isStreaming && row.trailing"
          />

          <AgentTeamBlock
            v-else-if="row.entry.kind === 'agent_team'"
            :team="row.entry.team"
            :tool-calls="replyBatch?.toolCalls ?? []"
            @approve="ctx.approveToolCall($event, true)"
            @reject="ctx.approveToolCall($event, false)"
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
            v-html="renderMarkdown(row.entry.content, { codeCopyButton: true, terminalLabel: sendToTerminal ? t('terminalStage') : undefined, sessionId: item.sessionId })"
            @click="handleMarkdownClick"
            @error.capture="handleMarkdownError"
          />

          <div v-else-if="row.entry.kind === 'notice'" class="assistant-context-notice">
            {{ row.entry.content }}
          </div>

          <PlanBlock
            v-else-if="row.entry.kind === 'plan'"
            :content="row.entry.content"
            :generating="row.entry.generating ?? false"
            :active-target="currentSessionHasPendingPlanConfirmation && index === lastReadyPlanIndex"
          />

          <ToolCallInline
            v-else-if="row.entry.kind === 'tool_start' && ctx.getReplyToolItem(item.id, row.entry.toolCallId)"
            :message-id="item.id"
            :item="ctx.getReplyToolItem(item.id, row.entry.toolCallId)!"
            :nested-tools="ctx.getSubagentChildTools(item.id, row.entry.toolCallId)"
            @approve="ctx.approveToolCall($event, true)"
            @reject="ctx.approveToolCall($event, false)"
          />
        </div>
      </div>
    </TransitionGroup>

    <div v-if="showBatchApprovalActions" class="reply-approval-actions">
      <button type="button" class="reply-approval-btn reply-approval-btn--approve" @click="ctx.approveAllPendingToolCalls()">
        {{ t('toolCallApproveAll') }}
      </button>
      <button type="button" class="reply-approval-btn reply-approval-btn--reject" @click="ctx.rejectAllPendingToolCalls()">
        {{ t('toolCallRejectAll') }}
      </button>
    </div>

    <div v-if="isTypingPlaceholder" class="assistant-typing-placeholder">
      <TypingDots />
    </div>
  </div>
</template>

<style scoped>
.assistant-reply-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-width: 100%;
}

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
  align-items: center;
  gap: 8px;
  width: min(100%, 680px);
}

.reply-approval-btn {
  min-height: 30px;
  padding: 6px 12px;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 650;
  cursor: pointer;
}

.reply-approval-btn--approve {
  color: var(--tool-success-text);
  background: var(--tool-success-bg);
  border: 1px solid var(--tool-success-border);
}

.reply-approval-btn--reject {
  color: var(--tool-error-text);
  background: var(--tool-error-bg);
  border: 1px solid var(--tool-error-border);
}

.assistant-reply-segment {
  display: grid;
  grid-template-rows: 1fr;
  min-width: 0;
  margin-top: 10px;
  overflow: hidden;
}

.assistant-reply-segment:first-child,
.assistant-reply-segment--first-visible {
  margin-top: 0;
}

.assistant-reply-segment-inner {
  min-width: 0;
  overflow: hidden;
}

.reply-collapse-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-height: 32px;
  padding: 6px 10px;
  border: 1px solid var(--tool-card-border);
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.72);
  color: var(--text-secondary);
  cursor: pointer;
  text-align: left;
  transition: background-color 150ms ease, border-color 150ms ease, color 150ms ease;
}

.reply-collapse-bar:hover {
  border-color: var(--tool-card-border-hover);
  background: rgba(255, 255, 255, 0.92);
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
  outline-offset: 2px;
}

.reply-collapse-time {
  min-width: 0;
  flex: 1 1 auto;
  color: inherit;
  font-size: 13px;
  font-weight: 650;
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

.assistant-reply-segment--text + .assistant-reply-segment--text {
  margin-top: 8px;
}

.assistant-reply-segment--thinking,
.assistant-reply-segment--tool_start,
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

.reply-segment-enter-active,
.reply-segment-leave-active {
  transition:
    grid-template-rows 300ms cubic-bezier(0.22, 1, 0.36, 1),
    margin-top 300ms cubic-bezier(0.22, 1, 0.36, 1),
    opacity 220ms ease,
    transform 300ms cubic-bezier(0.22, 1, 0.36, 1);
}

.reply-segment-move {
  transition: transform 300ms cubic-bezier(0.22, 1, 0.36, 1);
}

.reply-segment-enter-from,
.reply-segment-leave-to {
  grid-template-rows: 0fr;
  margin-top: 0;
  opacity: 0;
  transform: translateY(-6px);
}

.reply-segment-leave-active {
  pointer-events: none;
}

.dark .reply-collapse-bar {
  background: rgba(255, 255, 255, 0.05);
  border-color: var(--tool-card-border);
}

.dark .reply-collapse-bar:hover {
  background: rgba(255, 255, 255, 0.08);
  border-color: var(--tool-card-border-hover);
}

@media (prefers-reduced-motion: reduce) {
  .reply-collapse-bar,
  .reply-collapse-arrow,
  .reply-segment-enter-active,
  .reply-segment-leave-active,
  .reply-segment-move {
    transition: none;
  }
}
</style>
