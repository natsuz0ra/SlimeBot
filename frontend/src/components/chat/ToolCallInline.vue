<script setup lang="ts">
import { computed, inject, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { CHAT_CONTEXT_KEY } from '@/composables/chat/useChatContext'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import ToolApprovalWarning from '@/components/chat/ToolApprovalWarning.vue'
import FileToolDisplay from '@/components/chat/FileToolDisplay.vue'
import ThinkingBlock from '@/components/chat/ThinkingBlock.vue'
import ChatCollapse from '@/components/chat/ChatCollapse.vue'
import ToolOutputStatus from '@/components/chat/ToolOutputStatus.vue'
import { useToolOutput } from '@/composables/chat/useToolOutput'
import type { ToolCallItem } from '@/api/chat'
import { buildSubagentTimeline } from '@/utils/subagentTimeline'
import { buildLightweightToolDisplay, buildLightweightToolRows, buildToolResultDisplay, filterToolParamsForDetail, formatDisplayText, formatToolParams, parseAskQuestionsQuestions, parseAskQuestionsReadableAnswers, webSearchBadgeKey } from '@/utils/toolDisplay'
import { hasPendingNestedApproval, shouldAutoExpandToolCall } from '@/utils/toolApprovalExpansion'
import { isFileTool } from '@/utils/fileToolDisplay'
import { useToolCallDisplay } from '@/composables/chat/useToolCallDisplay'
import LightweightToolGroup from '@/components/chat/LightweightToolGroup.vue'
import { getSecretDisplayStatus } from '../../../../shared/chat-protocol/secretRequest.js'

const props = withDefaults(defineProps<{
  item: ToolCallItem
  messageId?: string
  nestedTools?: ToolCallItem[]
}>(), {
  nestedTools: () => [],
})

const emit = defineEmits<{
  approve: [toolCallId: string]
  reject: [toolCallId: string]
}>()

const { t } = useI18n()
const openAgentDetails = inject(CHAT_CONTEXT_KEY, undefined)?.openAgentDetails
const expanded = ref(false)
const subagentTimelineExpanded = ref(false)
const detailsId = useId()
const subagentTimelineId = useId()
const { toolIcon, toolLabel, toolCommandLabel, toolReason, toolSummary } = useToolCallDisplay(() => props.item, (key) => t(key))

const statusIcon = computed(() => {
  switch (props.item.status) {
    case 'completed':
      return { symbol: '\u2713', class: 'inline-status--success' }
    case 'error':
    case 'rejected':
      return { symbol: '\u2717', class: 'inline-status--error' }
    case 'reviewing':
    case 'executing':
      return { symbol: '', class: 'inline-status--executing' }
    case 'pending':
      return { symbol: '\u23F3', class: 'inline-status--pending' }
    default:
      return { symbol: '', class: '' }
  }
})

const showPendingLabel = computed(() => props.item.status === 'pending')

const isRunSubagent = computed(() => props.item.toolName === 'run_subagent')
const spawnedAgentId = computed(() => {
  if (props.item.toolName !== 'spawn_agent' || !props.item.output) return
  try {
    const agent = JSON.parse(props.item.output)
    if (typeof agent.id === 'string') return agent.id
  } catch { /* A pending call may have no JSON output yet. */ }
})
const isFileToolCall = computed(() => isFileTool(props.item))
const paramsDisplay = computed(() => {
  if (isFileToolCall.value) return []
  const filtered = filterToolParamsForDetail(props.item)
  if (!isRunSubagent.value) return formatToolParams(filtered)
  const { context: _context, ...rest } = filtered
  return formatToolParams(rest)
})

const showResult = computed(() =>
  !isSecret.value && (props.item.status === 'completed' || props.item.status === 'error'),
)

const { output, outputStatus, loadOutput } = useToolOutput(() => props.item, expanded)
const resultDisplay = computed(() =>
  buildToolResultDisplay(props.item.toolName, props.item.command, output.value),
)
const searchBadge = computed(() => {
  const search = resultDisplay.value.webSearch
  const key = search && webSearchBadgeKey(search)
  return key ? t(key) : ''
})

const errorDisplay = computed(() =>
  props.item.error ? formatDisplayText(props.item.error) : '',
)

const showPreamble = computed(() => !!props.item.preamble && props.item.preamble.trim() !== '')

const showActions = computed(() => props.item.status === 'pending' && !isSecret.value && !isAskQuestions.value)
const subagentThinkingItems = computed(() => {
  if (props.item.toolName !== 'run_subagent') return []
  return props.item.subagentThinkings ?? (props.item.subagentThinking ? [props.item.subagentThinking] : [])
})
const subagentTimelineItems = computed(() => buildSubagentTimeline(subagentThinkingItems.value, props.nestedTools))
const subagentTimelineRows = computed(() => buildLightweightToolRows(subagentTimelineItems.value, (item) => item.kind === 'tool' ? item.tool : undefined))
const showSubagentToolCallsThinking = computed(() => subagentTimelineItems.value.length > 0)
const subagentContextSummary = computed(() => {
  if (!isRunSubagent.value) return ''
  return formatDisplayText(String(props.item.params?.context ?? '')).trim()
})
const subagentTaskSummary = computed(() => {
  if (!isRunSubagent.value) return ''
  return formatDisplayText(String(props.item.subagentTask || props.item.params?.task || '')).trim()
})
const showSubagentContext = computed(() => subagentContextSummary.value !== '')
const showSubagentTask = computed(() => subagentTaskSummary.value !== '')
const shouldAutoExpand = computed(() => shouldAutoExpandToolCall(props.item, props.nestedTools))
const shouldAutoExpandSubagentTimeline = computed(() => hasPendingNestedApproval(props.item, props.nestedTools))
const isAskQuestions = computed(() => props.item.toolName === 'ask_questions')
const questionPending = computed(() => isAskQuestions.value && props.item.status === 'pending')
const isSecret = computed(() => props.item.toolName === 'request_secret')
const secretStatus = computed(() => getSecretDisplayStatus(props.item.status, props.item.metadata))
const lightweightDisplay = computed(() => buildLightweightToolDisplay(props.item))

const askQuestionsData = computed(() => {
  if (!isAskQuestions.value) return null
  const readableAnswers = parseAskQuestionsReadableAnswers(props.item.output ?? '')
  if (readableAnswers) {
    return readableAnswers.map((a) => ({ question: a.question, answer: a.answer }))
  }
  if (props.item.status === 'completed' && !props.item.output?.trim()) {
    const questions = parseAskQuestionsQuestions(String(props.item.params?.questions ?? ''))
    return questions?.map(q => ({ question: q.question, answer: t('qaMissingAnswer') }))
  }
  return null
})

watch(
  shouldAutoExpand,
  (value) => {
    if (value) {
      expanded.value = true
      return
    }
    expanded.value = false
    subagentTimelineExpanded.value = false
  },
  { immediate: true },
)

watch(
  shouldAutoExpandSubagentTimeline,
  (value) => {
    if (value) subagentTimelineExpanded.value = true
  },
  { immediate: true },
)

function toggleExpanded() {
  expanded.value = shouldAutoExpand.value ? true : !expanded.value
  if (!expanded.value) subagentTimelineExpanded.value = false
}

function toggleSubagentTimeline() {
  subagentTimelineExpanded.value = !subagentTimelineExpanded.value
}
</script>

<template>
  <div>
    <div v-if="showPreamble" class="inline-tool-preamble">{{ item.preamble }}</div>
    <div
      class="inline-tool"
      :class="[`inline-tool--${item.status}`]"
      :data-pending-tool-call-id="item.status === 'pending' && !isAskQuestions && !isSecret ? item.toolCallId : undefined"
    >
      <button
        type="button"
        class="inline-tool-row"
        :disabled="questionPending"
        :aria-expanded="!questionPending && expanded"
        :aria-controls="detailsId"
        @click="toggleExpanded"
      >
        <MdiIcon :path="toolIcon" :size="13" class="inline-tool-icon" />

        <span class="inline-tool-name">{{ toolLabel }}</span>
        <span v-if="searchBadge" class="inline-search-badge" v-tooltip.truncate="searchBadge">{{ searchBadge }}</span>
        <span v-else-if="toolCommandLabel" class="inline-tool-command-name" v-tooltip.truncate="toolCommandLabel">{{ toolCommandLabel }}</span>
        <span v-if="toolSummary && !isAskQuestions && !(expanded && toolReason)" class="inline-tool-summary" v-tooltip.truncate="toolSummary">{{ toolSummary }}</span>

        <span v-if="item.status === 'reviewing'" class="inline-tool-pending-label" role="status">
          {{ t('toolCallReviewing') }}
        </span>
        <span v-else-if="showPendingLabel" class="inline-tool-pending-label">
          {{ t(isAskQuestions ? 'qaStepQuestions' : isSecret ? 'secretPending' : 'toolWaitingApproval') }}
        </span>
        <span v-else-if="isSecret && secretStatus" class="inline-tool-pending-label">
          {{ t(`secretStatus_${secretStatus}`) }}
        </span>
        <span v-else-if="item.status === 'error' || item.status === 'rejected'" class="inline-tool-pending-label inline-status--error">
          {{ t(item.status === 'error' ? 'replyToolFailed' : 'replyToolRejected') }}
        </span>

        <span class="inline-tool-status" :class="statusIcon.class">
          <svg
            v-if="item.status === 'executing' || item.status === 'reviewing'"
            class="inline-spinner"
            fill="none"
            viewBox="0 0 16 16"
            aria-hidden="true"
          >
            <circle class="inline-spinner-track" cx="8" cy="8" r="6" stroke="currentColor" stroke-width="2" />
            <circle class="inline-spinner-head" cx="8" cy="8" r="6" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-dasharray="12 28" />
          </svg>
          <template v-else>{{ statusIcon.symbol }}</template>
        </span>

        <svg
          v-if="!questionPending"
          class="inline-tool-chevron"
          :class="{ 'inline-tool-chevron--open': expanded }"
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

    <button v-if="openAgentDetails && (isRunSubagent || item.toolName === 'spawn_agent')" type="button"
      class="inline-agent-link" @click="openAgentDetails(spawnedAgentId, isRunSubagent && messageId ? { messageId, toolCallId: item.toolCallId } : undefined)">{{ t('desktopAgentDetails') }}</button>

    <ChatCollapse :id="detailsId" :open="!questionPending && expanded">
      <div class="inline-tool-detail">
        <p v-if="toolReason" class="mt-2 text-sm leading-relaxed [overflow-wrap:anywhere]">
          <strong class="me-1">{{ t('toolCallIntent') }}</strong>{{ toolReason }}
        </p>
        <section v-if="showSubagentContext" class="inline-section">
          <p class="inline-section-title">{{ t('subagentContextLabel') }}</p>
          <pre class="inline-output-text">{{ subagentContextSummary }}</pre>
        </section>

        <section v-if="showSubagentTask" class="inline-section">
          <p class="inline-section-title">{{ t('subagentTaskLabel') }}</p>
          <pre class="inline-output-text">{{ subagentTaskSummary }}</pre>
        </section>

        <FileToolDisplay v-if="isFileToolCall" :item="item" />

        <section v-if="!isAskQuestions && !isFileToolCall && paramsDisplay.length > 0" class="inline-section">
          <p class="inline-section-title">{{ t('toolCallParams') }}</p>
          <div class="inline-kv-list sb-scrollbar">
            <div v-for="row in paramsDisplay" :key="row.key" class="inline-kv-row">
              <span class="inline-kv-key">{{ row.key }}</span>
              <pre class="inline-kv-value">{{ row.value }}</pre>
            </div>
          </div>
        </section>

        <section
          v-if="showSubagentToolCallsThinking"
          class="inline-section inline-subagent-tool-calls-thinking"
        >
          <button
            type="button"
            class="inline-subagent-summary"
            :aria-expanded="subagentTimelineExpanded ? 'true' : 'false'"
            :aria-controls="subagentTimelineId"
            @click="toggleSubagentTimeline"
          >
            <span class="inline-section-title">{{ t('subagentToolCallsThinkingTitle') }}</span>
            <span class="inline-subagent-count">{{ subagentTimelineItems.length }}</span>
            <svg
              class="inline-subagent-chevron"
              :class="{ 'inline-subagent-chevron--open': subagentTimelineExpanded }"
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
          <ChatCollapse :id="subagentTimelineId" :open="subagentTimelineExpanded">
            <div class="inline-subagent-timeline-list">
              <template v-for="timelineRow in subagentTimelineRows" :key="timelineRow.kind === 'lightweight_tool_group' ? timelineRow.id : timelineRow.item.id">
                <LightweightToolGroup
                  v-if="timelineRow.kind === 'lightweight_tool_group'"
                  :items="timelineRow.items"
                  :running-override="(item.status === 'pending' || item.status === 'reviewing' || item.status === 'executing') && timelineRow.trailing"
                />
                <ThinkingBlock
                  v-else-if="timelineRow.item.kind === 'thinking'"
                  :content="timelineRow.item.thinking.content"
                  :done="timelineRow.item.thinking.done"
                  :duration-ms="timelineRow.item.thinking.durationMs"
                  variant="subagent"
                />
                <ToolCallInline
                  v-else
                  :item="timelineRow.item.tool"
                  @approve="emit('approve', $event)"
                  @reject="emit('reject', $event)"
                />
              </template>
            </div>
          </ChatCollapse>
        </section>

        <section v-if="showResult && !isFileToolCall" class="inline-section">
          <template v-if="isAskQuestions && askQuestionsData && askQuestionsData.length > 0">
            <div class="inline-qa-list">
              <div v-for="(qa, idx) in askQuestionsData" :key="idx" class="inline-qa-pair">
                <div class="inline-qa-q">{{ idx + 1 }}. {{ qa.question }}</div>
                <div v-if="qa.answer" class="inline-qa-a">{{ qa.answer }}</div>
                <div v-else class="inline-qa-a inline-qa-a--empty">{{ t('qaNotSelected') }}</div>
              </div>
            </div>
          </template>
          <p v-else-if="isAskQuestions && !item.output?.trim() && !item.error" class="inline-qa-a">{{ t('qaMissingAnswer') }}</p>
          <template v-else-if="lightweightDisplay && !resultDisplay.webSearch && !item.error">
            <p class="inline-section-title">{{ t('toolCallResult') }}</p>
            <div class="inline-kv-grid">
              <div class="inline-kv-pill">{{ lightweightDisplay.label }}: {{ lightweightDisplay.target }}</div>
            </div>
          </template>
          <template v-else>
            <p class="inline-section-title">{{ isRunSubagent ? t('subagentResultLabel') : t('toolCallResult') }}</p>
            <div v-if="item.output || item.outputSource" class="inline-output sb-scrollbar">
              <ToolOutputStatus v-if="outputStatus && outputStatus !== 'ready'" :failed="outputStatus === 'failed'" @retry="loadOutput" />
              <template v-else-if="resultDisplay.mode === 'exec' && resultDisplay.exec">
                <div class="inline-kv-grid">
                  <div :class="['inline-kv-pill', resultDisplay.exec.exit_code === 0 ? 'inline-kv-pill--ok' : 'inline-kv-pill--err']">
                    exit_code: {{ resultDisplay.exec.exit_code }}
                  </div>
                  <div class="inline-kv-pill">duration_ms: {{ resultDisplay.exec.duration_ms }}</div>
                  <div v-if="resultDisplay.exec.sandbox_mode" class="inline-kv-pill">sandbox: {{ resultDisplay.exec.sandbox_mode }}</div>
                  <div v-if="resultDisplay.exec.sandbox_permissions" class="inline-kv-pill">permissions: {{ resultDisplay.exec.sandbox_permissions }}</div>
                </div>
                <pre v-if="resultDisplay.exec.stdout.trim()" class="inline-exec-pre">{{ formatDisplayText(resultDisplay.exec.stdout) }}</pre>
                <pre v-if="resultDisplay.exec.stderr.trim()" class="inline-exec-pre inline-exec-pre--stderr">{{ formatDisplayText(resultDisplay.exec.stderr) }}</pre>
              </template>
              <template v-else-if="resultDisplay.mode === 'web_search' && resultDisplay.webSearch">
                <div v-if="resultDisplay.webSearch.queries.length" class="inline-kv-grid">
                  <div v-for="query in resultDisplay.webSearch.queries" :key="query" class="inline-kv-pill inline-search-query">
                    {{ query }}
                  </div>
                </div>
                <p v-if="resultDisplay.webSearch.answer" class="inline-web-answer">{{ resultDisplay.webSearch.answer }}</p>
                <div v-if="resultDisplay.webSearch.results.length > 0" class="inline-web-list">
                  <article
                    v-for="(result, idx) in resultDisplay.webSearch.results"
                    :key="`${result.url}-${idx}`"
                    class="inline-web-card"
                  >
                    <a
                      :href="result.url"
                      target="_blank"
                      rel="noopener noreferrer"
                      class="inline-web-title"
                    >
                      {{ result.title || result.url }}
                    </a>
                    <p v-if="result.content.trim()" class="inline-web-content">{{ result.content }}</p>
                  </article>
                </div>
                <div v-else-if="!resultDisplay.webSearch.answer" class="inline-exec-empty">{{ t('webSearchNoResults') }}</div>
              </template>
              <pre v-else class="inline-output-text">{{ resultDisplay.outputText }}</pre>
            </div>
          </template>
          <div v-if="item.error && !isSecret" class="inline-error">{{ errorDisplay }}</div>
        </section>

        <ToolApprovalWarning v-if="showActions" :item="item" />
        <div v-if="showActions" class="inline-actions">
          <button
            type="button"
            class="inline-action-btn inline-action-btn--approve"
            @click.stop="emit('approve', item.toolCallId)"
          >
            <span class="control-label">{{ t('toolCallApprove') }}</span>
          </button>
          <button
            type="button"
            class="inline-action-btn inline-action-btn--reject"
            @click.stop="emit('reject', item.toolCallId)"
          >
            <span class="control-label">{{ t('toolCallReject') }}</span>
          </button>
        </div>
      </div>
    </ChatCollapse>
  </div>
  </div>
</template>

<style scoped>
.inline-search-badge {
  max-width: 45%;
  padding: 2px 6px;
  border-radius: 999px;
  background: var(--primary-alpha-08);
  color: var(--text-secondary);
  font-size: 11px;
  line-height: 1.25;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.inline-search-query { overflow-wrap: anywhere; }

.inline-web-answer {
  margin: 6px 0;
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.inline-agent-link { margin: 0 8px 5px; padding: 2px 6px; color: var(--sb-brand); border-radius: 5px; font-size: 12px; }
.inline-agent-link:hover { background: var(--bg-hover); }
.inline-tool {
  border-radius: 8px;
  border: 1px solid var(--tool-card-border, rgba(100, 116, 139, 0.15));
  background:
    linear-gradient(90deg, var(--tool-section-bg, rgba(99, 102, 241, 0.04)), transparent),
    var(--glass-card);
  box-shadow: var(--glass-rim);
  overflow: hidden;
  transition: border-color 150ms ease, box-shadow 150ms ease;
}

.inline-tool:hover {
  border-color: var(--tool-card-border-hover, rgba(100, 116, 139, 0.3));
  box-shadow: var(--tool-card-shadow-hover, none);
}

.inline-tool-row {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-height: 28px;
  padding: 5px 10px;
  background: none;
  border: none;
  cursor: pointer;
  color: var(--tool-content-text, #64748b);
  font-size: 13px;
  font-weight: 500;
  line-height: 1.25;
  text-align: left;
  transition: background-color 150ms ease;
}

.inline-tool-row:hover {
  background: var(--tool-summary-bg, rgba(100, 116, 139, 0.06));
}

.inline-tool-row:focus-visible {
  outline: 2px solid var(--focus-ring, rgba(139, 92, 246, 0.5));
  outline-offset: -2px;
  border-radius: 8px;
}

.inline-tool-icon {
  color: var(--tool-meta-icon, #64748b);
  flex-shrink: 0;
}

.inline-tool-preamble {
  margin-bottom: 4px;
  color: var(--text-muted, #94a3b8);
  font-size: 12px;
  line-height: 1.4;
  font-style: italic;
}

.inline-tool-name {
  color: var(--tool-meta-text, #e2e8f0);
  font-weight: 600;
  white-space: nowrap;
}

.inline-tool-command-name {
  display: inline-block;
  max-width: min(28vw, 260px);
  color: var(--tool-command-text, #94a3b8);
  background: var(--tool-command-bg, rgba(30, 41, 59, 0.8));
  border: 1px solid var(--tool-command-border, rgba(100, 116, 139, 0.2));
  border-radius: 5px;
  padding: 1px 5px;
  font-size: 12px;
  line-height: 1.3;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  min-width: 0;
}

.inline-tool-summary {
  display: inline-block;
  max-width: min(42vw, 360px);
  color: var(--tool-command-text, #94a3b8);
  background: var(--tool-command-bg, rgba(30, 41, 59, 0.8));
  border: 1px solid var(--tool-command-border, rgba(100, 116, 139, 0.2));
  border-radius: 5px;
  padding: 1px 5px;
  font-size: 12px;
  line-height: 1.3;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  min-width: 0;
}

.inline-tool-pending-label {
  color: var(--tool-pending-text, #facc15);
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
}

.inline-tool-status {
  margin-left: auto;
  font-size: 13px;
  flex-shrink: 0;
  line-height: 1;
}

.inline-status--success { color: var(--tool-success-dot, #10b981); }
.inline-status--error { color: var(--tool-error-dot, #ef4444); }
.inline-status--executing { color: var(--tool-running-dot, #3b82f6); }
.inline-status--pending { color: var(--tool-pending-dot, #facc15); }

.inline-spinner {
  width: 14px;
  height: 14px;
  display: inline-block;
  animation: inline-spin 1s linear infinite;
  will-change: transform;
  contain: layout style paint;
  transform-origin: center;
}

.inline-spinner-track {
  opacity: 0.22;
}

.inline-spinner-head {
  opacity: 0.88;
}

@keyframes inline-spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

.inline-tool-chevron {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  flex-shrink: 0;
  color: var(--text-muted, #64748b);
  font-size: 0;
  transition: transform 150ms ease;
  transform: rotate(-90deg);
}

.inline-tool-chevron--open {
  transform: rotate(0deg);
}

.inline-subagent-summary {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  list-style: none;
  cursor: pointer;
  padding: 0;
  border: none;
  background: none;
  text-align: left;
}

.inline-subagent-summary::-webkit-details-marker {
  display: none;
}

.inline-subagent-summary .inline-section-title {
  margin-bottom: 0;
}

.inline-subagent-count {
  color: var(--tool-summary-text, #94a3b8);
  background: var(--tool-summary-bg, rgba(100, 116, 139, 0.06));
  border: 1px solid var(--tool-section-border, rgba(100, 116, 139, 0.15));
  border-radius: 999px;
  padding: 1px 7px;
  font-size: 13px;
  font-weight: 600;
}

.inline-subagent-chevron {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  margin-left: auto;
  color: var(--tool-summary-text, #94a3b8);
  font-size: 0;
  transition: transform 150ms ease;
  transform: rotate(-90deg);
}

.inline-subagent-chevron--open {
  transform: rotate(0deg);
}

.inline-subagent-timeline-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 8px;
}

/* --- Expanded detail --- */

.inline-tool-detail {
  padding: 0 10px 10px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.inline-section {
  border: 1px solid var(--tool-section-border, rgba(100, 116, 139, 0.15));
  border-radius: 6px;
  padding: 6px 8px;
  background: var(--tool-section-bg, rgba(15, 23, 42, 0.5));
}

.inline-section-title {
  margin: 0 0 4px 0;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.03em;
  text-transform: uppercase;
  color: var(--tool-summary-text, #94a3b8);
}

.inline-kv-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-height: 120px;
  overflow-y: auto;
  scrollbar-width: thin;
}

.inline-kv-row {
  display: flex;
  flex-direction: column;
  gap: 2px;
  border: 1px solid var(--tool-section-border, rgba(100, 116, 139, 0.1));
  border-radius: 5px;
  padding: 4px 6px;
  background: var(--tool-output-bg, rgba(0, 0, 0, 0.35));
}

.inline-kv-key {
  font-size: 12px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.02em;
  color: var(--tool-summary-text, #94a3b8);
}

.inline-kv-value {
  margin: 0;
  font-size: 13px;
  color: var(--tool-detail-body-text, #e2e8f0);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.4;
}

.inline-output {
  max-height: 140px;
  overflow-y: auto;
  scrollbar-width: thin;
}

.inline-output-text {
  margin: 0;
  font-size: 13px;
  color: var(--tool-detail-body-text, #e2e8f0);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.4;
}

.inline-kv-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-bottom: 4px;
}

.inline-kv-pill {
  color: var(--tool-detail-body-text, #e2e8f0);
  background: var(--tool-summary-bg, rgba(0, 0, 0, 0.25));
  border: 1px solid var(--tool-section-border, rgba(100, 116, 139, 0.15));
  border-radius: 999px;
  padding: 1px 6px;
  font-size: 12px;
}

.inline-kv-pill--ok { border-color: rgba(16, 185, 129, 0.3); }
.inline-kv-pill--err { border-color: rgba(239, 68, 68, 0.3); }

.inline-exec-pre {
  margin: 4px 0 0;
  padding: 4px 6px;
  background: var(--tool-section-bg, rgba(0, 0, 0, 0.2));
  border: 1px solid var(--tool-section-border, rgba(100, 116, 139, 0.1));
  border-radius: 5px;
  font-size: 13px;
  color: var(--tool-detail-body-text, #e2e8f0);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.4;
  border-left: 2px solid var(--sb-brand);
}

.inline-exec-pre--stderr {
  border-left-color: rgba(239, 68, 68, 0.4);
}

.inline-exec-empty {
  margin-top: 4px;
  color: var(--tool-detail-body-text, #e2e8f0);
  font-size: 13px;
  line-height: 1.4;
}

.inline-web-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin-top: 4px;
}

.inline-web-card {
  border: 1px solid var(--tool-section-border, rgba(100, 116, 139, 0.15));
  border-radius: 6px;
  background: var(--tool-output-bg, rgba(0, 0, 0, 0.35));
  padding: 5px 6px;
}

.inline-web-title {
  color: var(--tool-command-text, var(--accent-primary));
  font-size: 13px;
  font-weight: 600;
  line-height: 1.4;
  text-decoration: none;
  overflow-wrap: anywhere;
}

.inline-web-title:hover {
  text-decoration: underline;
}

.inline-web-content {
  margin: 3px 0 0;
  color: var(--tool-content-text, #2e2a64);
  font-size: 13px;
  line-height: 1.4;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.inline-error {
  margin-top: 4px;
  color: var(--tool-error-text, #ef4444);
  font-size: 13px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.4;
}

.inline-qa-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.inline-qa-pair {
  padding: 4px 0;
  border-bottom: 1px solid var(--tool-section-border, rgba(100, 116, 139, 0.1));
}

.inline-qa-pair:last-child {
  border-bottom: none;
}

.inline-qa-q {
  font-size: 13px;
  color: var(--tool-summary-text, #94a3b8);
  line-height: 1.4;
  margin-bottom: 2px;
}

.inline-qa-a {
  font-size: 13px;
  font-weight: 600;
  color: var(--tool-detail-body-text, #e2e8f0);
  line-height: 1.4;
}

.inline-qa-a--empty {
  color: var(--text-muted, #94a3b8);
  font-weight: 400;
  font-style: italic;
}

.inline-subagent-timeline-list :deep(.inline-tool) {
  border-color: var(--tool-section-border, rgba(100, 116, 139, 0.12));
}

/* --- Actions --- */

.inline-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  padding-top: 2px;
}

.inline-action-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 26px;
  padding: 0 10px;
  border-radius: 7px;
  font-size: 12px;
  font-weight: 500;
  line-height: 1.25;
  cursor: pointer;
  transition: background-color 130ms ease, border-color 130ms ease, color 130ms ease, opacity 130ms ease, transform 90ms ease;
}

.inline-action-btn:active {
  transform: scale(0.98);
}

.inline-action-btn:focus-visible {
  outline: 2px solid var(--focus-ring, rgba(139, 92, 246, 0.5));
  outline-offset: 2px;
}

.inline-action-btn--approve {
  background: var(--sb-brand);
  border: 1px solid var(--sb-brand);
  color: #ffffff;
}

.inline-action-btn--approve:hover {
  background: var(--sb-brand-hover);
  border-color: var(--sb-brand-hover);
}

.inline-action-btn--reject {
  background: var(--input-bg);
  border: 1px solid var(--border-default, var(--border-subtle));
  color: var(--text-secondary);
}

.inline-action-btn--reject:hover {
  background: var(--danger-alpha-04);
  border-color: var(--danger-alpha-24);
  color: var(--color-danger);
}

@media (prefers-reduced-motion: reduce) {
  .inline-spinner {
    animation: none;
  }
  .inline-tool-chevron,
  .inline-subagent-chevron {
    transition: none;
  }
}
</style>
