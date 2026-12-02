<script setup lang="ts">
import { computed, inject, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { mdiAccountGroupOutline, mdiChevronRight } from '@mdi/js'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import AgentTeamDetailDialog from '@/components/chat/AgentTeamDetailDialog.vue'
import { CHAT_CONTEXT_KEY } from '@/composables/chat/useChatContext'
import type { ToolCallItem } from '@/api/chat'
import type { AgentTeamRun } from '@/utils/agentTeam'
import {
  countAgentTeamMemberStatuses,
  findAgentTeamPendingTool,
  formatAgentTeamDuration,
  getAgentTeamDurationMs,
} from '@/utils/agentTeam'

const props = defineProps<{
  team: AgentTeamRun
  toolCalls: ToolCallItem[]
}>()

const emit = defineEmits<{
  approve: [toolCallId: string]
  reject: [toolCallId: string]
}>()

const { t } = useI18n()
const openAgentDetails = inject(CHAT_CONTEXT_KEY, undefined)?.openAgentDetails
const dialogVisible = ref(false)
const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | undefined

function openDetails() {
  if (openAgentDetails) {
    const preferred =
      props.team.members.find((member) => findAgentTeamPendingTool(member, props.toolCalls))
      ?? props.team.members.find((member) => member.status === 'failed')
      ?? props.team.members.find((member) => member.status === 'running')
      ?? props.team.members[0]
    openAgentDetails(preferred?.subagentRunId || preferred?.id)
    return
  }
  dialogVisible.value = true
}

const active = computed(() => props.team.status === 'running')
const duration = computed(() => formatAgentTeamDuration(getAgentTeamDurationMs(props.team, now.value)))
const hasPendingApproval = computed(() => props.team.members.some((member) => findAgentTeamPendingTool(member, props.toolCalls)))
const singleMember = computed(() => props.team.members.length === 1 ? props.team.members[0] : undefined)
const displayTitle = computed(() => {
  const memberTitle = singleMember.value?.title?.trim()
  return memberTitle || t('agentTeamTitle')
})
const counts = computed(() => countAgentTeamMemberStatuses(props.team.members))

interface SummarySegment {
  key: string
  label: string
  tone: 'success' | 'error' | 'running' | 'muted'
}

const summarySegments = computed<SummarySegment[]>(() => {
  if (hasPendingApproval.value) {
    return [{ key: 'approval', label: t('agentTeamApprovalRequired'), tone: 'running' }]
  }
  if (props.team.members.length === 0) {
    return [{ key: 'empty', label: t('agentTeamWaitingMembers'), tone: 'muted' }]
  }
  if (singleMember.value) {
    const status = singleMember.value.status
    const tone: SummarySegment['tone'] =
      status === 'succeeded' ? 'success'
        : status === 'failed' ? 'error'
          : status === 'running' || status === 'queued' ? 'running'
            : 'muted'
    return [{ key: status, label: t(`agentTeamMemberStatus_${status}`), tone }]
  }

  const items: SummarySegment[] = []
  if (counts.value.succeeded > 0) {
    items.push({ key: 'succeeded', label: t('agentTeamSucceededCount', { count: counts.value.succeeded }), tone: 'success' })
  }
  if (counts.value.failed > 0) {
    items.push({ key: 'failed', label: t('agentTeamFailedCount', { count: counts.value.failed }), tone: 'error' })
  }
  if (counts.value.running > 0) {
    items.push({ key: 'running', label: t('agentTeamRunningCount', { count: counts.value.running }), tone: 'running' })
  }
  if (counts.value.stopped > 0) {
    items.push({ key: 'stopped', label: t('agentTeamStoppedCount', { count: counts.value.stopped }), tone: 'muted' })
  }
  return items
})

function restartTimer(isActive: boolean) {
  if (timer) clearInterval(timer)
  timer = undefined
  if (!isActive) return
  timer = setInterval(() => { now.value = Date.now() }, 1000)
}

watch(active, restartTimer, { immediate: true })
onUnmounted(() => { if (timer) clearInterval(timer) })
</script>

<template>
  <section class="agent-team" :class="[`agent-team--${team.status}`, { 'agent-team--active': active }]">
    <button
      type="button"
      class="agent-team-summary"
      :aria-haspopup="openAgentDetails ? undefined : 'dialog'"
      :aria-label="t('agentTeamViewDetails')"
      @click="openDetails"
    >
      <MdiIcon :path="mdiAccountGroupOutline" :size="15" class="agent-team-icon" />
      <span class="agent-team-title" :title="displayTitle">{{ displayTitle }}</span>
      <span class="agent-team-metrics">
        <template v-for="(seg, idx) in summarySegments" :key="seg.key">
          <span v-if="idx > 0" class="agent-team-sep" aria-hidden="true">·</span>
          <span class="agent-team-metric" :class="`agent-team-metric--${seg.tone}`">
            <span v-if="seg.tone === 'running' && active" class="agent-team-active-dot" aria-hidden="true" />
            {{ seg.label }}
          </span>
        </template>
      </span>
      <span v-if="duration" class="agent-team-duration">{{ duration }}</span>
      <MdiIcon :path="mdiChevronRight" :size="15" class="agent-team-chevron" />
    </button>

    <AgentTeamDetailDialog
      v-if="dialogVisible"
      v-model:visible="dialogVisible"
      :team="team"
      :tool-calls="toolCalls"
      @approve="emit('approve', $event)"
      @reject="emit('reject', $event)"
    />
  </section>
</template>

<style scoped>
.agent-team {
  width: 100%;
  min-width: 0;
  border: 1px solid var(--tool-card-border, rgba(100, 116, 139, 0.15));
  border-radius: 8px;
  background:
    linear-gradient(90deg, var(--tool-section-bg, rgba(99, 102, 241, 0.04)), transparent),
    var(--glass-card, var(--card-bg));
  backdrop-filter: var(--glass-blur-l2);
  box-shadow: var(--glass-rim);
  color: var(--text-primary);
  overflow: hidden;
  transition: border-color 150ms ease, background-color 150ms ease;
}

.agent-team:hover {
  border-color: var(--tool-card-border-hover, rgba(100, 116, 139, 0.3));
}

.agent-team-summary {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
  min-height: 34px;
  padding: 7px 12px;
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  text-align: left;
  transition: background-color 150ms ease;
}

.agent-team-summary:hover {
  background: var(--tool-summary-bg, rgba(100, 116, 139, 0.06));
}

.agent-team-summary:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
  border-radius: 8px;
}

.agent-team-icon {
  color: var(--tool-meta-icon);
  flex-shrink: 0;
}

.agent-team-title {
  min-width: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  overflow-wrap: anywhere;
}

.agent-team-metrics {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
  font-size: 12px;
  font-weight: 560;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.agent-team-sep {
  color: var(--text-muted);
}

.agent-team-metric {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.agent-team-metric--success {
  color: var(--tool-success-text);
}

.agent-team-metric--error {
  color: var(--tool-error-text);
}

.agent-team-metric--running {
  color: var(--tool-pending-text);
}

.agent-team-metric--muted {
  color: var(--text-secondary);
}

.agent-team-active-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
  animation: agent-team-pulse 1.6s ease-in-out infinite;
}

.agent-team-duration {
  margin-left: auto;
  flex-shrink: 0;
  color: var(--text-secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.agent-team-chevron {
  color: var(--tool-summary-text);
  flex-shrink: 0;
}

@keyframes agent-team-pulse {
  50% { opacity: 0.35; }
}

@media (max-width: 480px) {
  .agent-team-summary {
    padding: 7px 10px;
    gap: 6px;
  }
  .agent-team-duration {
    display: none;
  }
  .agent-team-metrics {
    margin-left: auto;
  }
}

@media (prefers-reduced-motion: reduce) {
  .agent-team,
  .agent-team-summary,
  .agent-team-active-dot {
    animation: none !important;
    transition: none;
  }
}
</style>
