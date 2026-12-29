<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { ChevronRight, LoaderCircle, Terminal, TriangleAlert, Wrench } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { ToolCallItem } from '@/api/chat'
import { useChatContext } from '@/composables/chat/useChatContext'
import { getReplyToolSegmentActivity, summarizeReplyTools, type ReplyToolSegmentStep } from '@/utils/replyActivity'
import { buildLightweightToolGroupSummary, parseAskQuestionsQuestions } from '@/utils/toolDisplay'
import ThinkingBlock from '@/components/chat/ThinkingBlock.vue'
import ChatCollapse from '@/components/chat/ChatCollapse.vue'
import type { ChatRuntimeState } from '@/stores/chatSessionReducer'
import PendingQuestionDock from '@/components/chat/PendingQuestionDock.vue'
import PendingApprovalDock from '@/components/chat/PendingApprovalDock.vue'
import { getSegmentApprovals } from '@/utils/toolApprovals'
import ToolCallInline from '@/components/chat/ToolCallInline.vue'

const props = defineProps<{
  messageId: string
  items: ToolCallItem[]
  steps: ReplyToolSegmentStep[]
  expanded: boolean
  pendingQuestions?: ChatRuntimeState['pendingQuestions']
}>()
const emit = defineEmits<{
  toggle: []
  expanded: []
  submitAnswers: [id: string, answers: string]
  cancelAnswers: [id: string]
}>()
const ctx = useChatContext()
const { t, locale } = useI18n()
const id = useId()
const summaryButton = ref<HTMLButtonElement | null>(null)

function collapseFromEnd() {
  if (!summaryButton.value) return
  const button = summaryButton.value
  button.focus({ preventScroll: true })
  // Jumping to the summary releases the bottom lock, even when the viewport stays put.
  if (!ctx.isFollowingLatest?.()) {
    if (ctx.jumpToElement) ctx.jumpToElement(button)
    else button.scrollIntoView({ block: 'nearest', behavior: 'instant' })
  }
  emit('toggle')
}

const hasFailure = computed(() => props.items.some(tool => tool.status === 'error' || tool.status === 'rejected'))
const activity = computed(() => getReplyToolSegmentActivity(props.steps, t))
const activeHint = computed(() => activity.value.activeHint)
const pending = computed(() => getSegmentApprovals(props.items, id => ctx.getSubagentChildTools(props.messageId, id)))

const questionRequest = computed(() => {
  const pendingItem = props.items.find(item => item.toolName === 'ask_questions' && item.status === 'pending')
  if (!pendingItem) return null
  if (props.pendingQuestions?.toolCallId === pendingItem.toolCallId) return props.pendingQuestions
  const questions = parseAskQuestionsQuestions(pendingItem.params?.questions)
  return questions ? { toolCallId: pendingItem.toolCallId, questions } : null
})

function decide(ids: string[], approved: boolean) {
  for (const id of ids) ctx.approveToolCall(id, approved)
}
const counts = computed(() => summarizeReplyTools(props.items))
const summary = computed(() => {
  const { commands, edits, other, lightweight } = counts.value
  const thinkingCount = props.steps.filter(step => step.kind === 'thinking').length
  const parts: string[] = []
  if (commands) parts.push(t(activity.value.hasActiveTool ? 'replyToolCommands' : 'replyToolCommandsRan', commands))
  if (edits) parts.push(t('replyToolEdits', edits))
  if (lightweight.length) parts.push(buildLightweightToolGroupSummary(lightweight, locale.value.startsWith('zh') ? 'zh' : 'en'))
  if (other) parts.push(t('replyToolCalls', other))
  if (thinkingCount) parts.push(t('replyToolThoughts', thinkingCount))
  return parts.join(' · ')
})
</script>

<template>
  <section class="reply-tool-segment" :class="{ 'reply-tool-segment--expanded': expanded }">
    <button ref="summaryButton" type="button" class="reply-tool-segment-summary" :id="`${id}-label`" :aria-controls="id"
      :aria-expanded="expanded" @click="emit('toggle')">
      <component :is="counts.commands ? Terminal : Wrench" :size="13" aria-hidden="true" />
      <span class="reply-tool-segment-title" v-tooltip.truncate="summary">{{ summary }}</span>
      <span v-if="pending.length" class="reply-tool-state reply-tool-state--approval">{{ t('approvalDockCount', { count: pending.length }) }}</span>
      <span v-else-if="questionRequest" class="reply-tool-state reply-tool-state--approval">{{ t('qaStepQuestions') }}</span>
      <span v-else-if="activeHint" class="reply-tool-activity">
        <span v-if="!expanded" class="reply-tool-state" v-tooltip.truncate="activeHint">{{ activeHint }}</span>
        <LoaderCircle class="reply-tool-running" :size="13" :aria-hidden="!expanded" :aria-label="expanded ? activeHint : undefined" />
      </span>
      <TriangleAlert v-else-if="hasFailure" class="reply-tool-failed" :size="13" :aria-label="t('replyToolIssues')" />
      <ChevronRight class="reply-tool-segment-chevron" :size="13" aria-hidden="true" />
    </button>
    <ChatCollapse :id="id" :open="expanded" role="region" :aria-labelledby="`${id}-label`" @settled="expanded && emit('expanded')">
      <div class="reply-tool-segment-steps" :class="{ 'reply-tool-segment-steps--collapsible': steps.length > 1 }">
        <div v-for="step in steps" :key="step.id" class="reply-tool-step">
          <ThinkingBlock v-if="step.kind === 'thinking'" class="reply-tool-segment-thinking" :content="step.entry.content"
            :done="step.entry.done" :duration-ms="step.entry.durationMs" />
          <ToolCallInline v-else :message-id="messageId" :item="step.item"
            :nested-tools="ctx.getSubagentChildTools(messageId, step.item.toolCallId)"
            @approve="ctx.approveToolCall($event, true)" @reject="ctx.approveToolCall($event, false)" />
        </div>
      </div>
      <button v-if="steps.length > 1" type="button" class="reply-tool-collapse" @click="collapseFromEnd">
        <span class="control-label">{{ t('replyToolCollapse') }}</span>
      </button>
    </ChatCollapse>
    <PendingQuestionDock v-if="questionRequest" :key="questionRequest.toolCallId"
      :tool-call-id="questionRequest.toolCallId" :questions="questionRequest.questions"
      @submit="(id, answers) => emit('submitAnswers', id, answers)" @cancel="emit('cancelAnswers', $event)" />
    <PendingApprovalDock v-if="!expanded && pending.length" :approvals="pending" @decision="decide" />
  </section>
</template>

<style scoped>
.reply-tool-segment { min-width: 0; border-radius: 8px; color: var(--text-muted); transition: background-color 150ms ease, border-color 150ms ease; }
.reply-tool-segment--expanded { background: var(--bg-subtle); border: 1px solid var(--border-subtle); border-radius: 10px; }
.reply-tool-segment-summary { display: flex; align-items: center; gap: 6px; width: 100%; min-height: 30px; padding: 6px 8px; border-radius: 8px; text-align: left; font-size: 12px; line-height: 1.3; cursor: pointer; }
.reply-tool-segment-summary:hover { color: var(--text-primary); background: var(--bg-hover); }
.reply-tool-segment-summary:focus-visible, .reply-tool-collapse:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: -2px; }
.reply-tool-segment-summary svg { flex-shrink: 0; }
.reply-tool-segment-title { display: inline-flex; align-items: center; flex: 1; min-width: 0; height: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; line-height: 13px; }
.reply-tool-activity { display: inline-flex; align-items: center; justify-content: flex-end; gap: 6px; min-width: 0; max-width: min(45%, 220px); flex: 0 1 auto; }
.reply-tool-state { min-width: 0; max-width: min(45%, 220px); height: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 11px; line-height: 13px; }
.reply-tool-activity .reply-tool-state { max-width: 100%; }
.reply-tool-state--approval { color: var(--sb-brand); font-weight: 500; }
.reply-tool-failed { color: var(--tool-error-text); }
.reply-tool-running { width: 13px; height: 13px; flex: 0 0 13px; color: var(--sb-brand); animation: spin 1s linear infinite; will-change: transform; contain: layout style paint; }
.reply-tool-segment-chevron { transition: transform 150ms ease; }
.reply-tool-segment--expanded .reply-tool-segment-chevron { transform: rotate(90deg); }
.reply-tool-segment-steps { display: flex; flex-direction: column; padding: 0 6px 6px; }
.reply-tool-segment-steps--collapsible { padding-bottom: 0; }
.reply-tool-step { min-width: 0; padding-block: 3px; }
.reply-tool-step:first-child { padding-top: 0; }
.reply-tool-step:last-child { padding-bottom: 0; }
.reply-tool-step + .reply-tool-step { border-top: 1px solid var(--border-subtle); }
.reply-tool-collapse { display: flex; align-items: center; justify-content: center; width: 100%; min-height: 30px; padding: 6px 8px; border-radius: 8px; text-align: center; font-size: 12px; line-height: 1.3; cursor: pointer; }
.reply-tool-collapse:not(:disabled):hover { color: var(--text-primary); background: var(--bg-hover); }
.reply-tool-segment-thinking { flex-shrink: 0; }
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking.thinking-block) {
  border-radius: 8px;
  border: 1px solid var(--tool-card-border, rgba(100, 116, 139, 0.15));
  background:
    linear-gradient(90deg, var(--tool-section-bg, rgba(99, 102, 241, 0.04)), transparent),
    var(--glass-card);
  box-shadow: var(--glass-rim);
}
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking.thinking-block:hover) {
  border-color: var(--tool-card-border-hover, rgba(100, 116, 139, 0.3));
  box-shadow: var(--tool-card-shadow-hover, none);
}
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking .thinking-summary) {
  min-height: 30px;
  padding: 5px 10px;
  gap: 6px;
  font-size: 13px;
  line-height: 1.25;
}
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking .thinking-summary[aria-expanded]:hover) {
  background: var(--tool-summary-bg, rgba(100, 116, 139, 0.06));
}
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking .thinking-dot) {
  margin-inline: 3px;
  color: var(--tool-meta-icon, var(--text-muted));
}
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking .thinking-dot--pulsing) {
  color: var(--sb-brand);
}
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking .thinking-summary-text) {
  color: var(--text-secondary);
  font-weight: 550;
  font-variant-numeric: tabular-nums;
}
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking .thinking-content) {
  margin: 0;
  padding: 8px 10px;
  border-left: 0;
  border-top: 1px solid var(--tool-divider, var(--border-subtle));
  background: var(--tool-section-bg, var(--bg-subtle));
}
.reply-tool-segment-steps :deep(.reply-tool-segment-thinking .thinking-content-text) {
  font-size: 12px;
  line-height: 1.55;
  max-height: 220px;
}
@media (prefers-reduced-motion: reduce) {
  .reply-tool-running { animation: none; }
  .reply-tool-segment-chevron { transition: none; }
}
</style>
