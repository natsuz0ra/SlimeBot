<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ChevronDown, ChevronLeft, ChevronRight, ChevronUp } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import ToolApprovalWarning from '@/components/chat/ToolApprovalWarning.vue'
import { useToolCallDisplay } from '@/composables/chat/useToolCallDisplay'
import { formatToolParams } from '@/utils/toolDisplay'
import { appendUniqueAllowRule, formatApprovalRuleSummary, suggestAllowRuleFromToolCall } from '@/utils/approvalRules'
import { settingAPI } from '@/api/settings'
import type { SegmentApproval } from '@/utils/toolApprovals'

const props = defineProps<{ approvals: SegmentApproval[] }>()
const emit = defineEmits<{ decision: [ids: string[], approved: boolean] }>()
const { t } = useI18n()
const index = ref(0)
const expanded = ref(false)
const savingRule = ref(false)

const current = computed(() => props.approvals[index.value] ?? props.approvals[0]!)
const item = computed(() => current.value.item)
const { toolIcon, toolLabel, toolSummary, toolCommandLabel } = useToolCallDisplay(item, key => t(key))

const primaryCommand = computed(() => {
  const cmd = item.value.params?.command
  if (typeof cmd === 'string' && cmd.trim()) return cmd.trim()
  return ''
})

const rawArgs = computed(() =>
  formatToolParams(item.value.params ?? {})
    .map(({ key, value }) => `${key}: ${value}`)
    .join('\n'),
)

const hasExtraArgs = computed(() => Boolean(rawArgs.value))
const suggestedRule = computed(() => suggestAllowRuleFromToolCall(item.value))
const suggestedRuleLabel = computed(() => suggestedRule.value ? formatApprovalRuleSummary(suggestedRule.value) : '')

watch(() => props.approvals.length, count => {
  index.value = Math.min(index.value, Math.max(count - 1, 0))
})
watch(() => item.value.toolCallId, () => {
  expanded.value = false
})

function decide(approved: boolean, all = false) {
  emit(
    'decision',
    all ? props.approvals.map(approval => approval.item.toolCallId) : [item.value.toolCallId],
    approved,
  )
}

async function alwaysAllowCurrent() {
  const rule = suggestedRule.value
  if (!rule || savingRule.value) return
  savingRule.value = true
  try {
    const currentSettings = await settingAPI.get()
    const nextRules = appendUniqueAllowRule(currentSettings.approvalAllowRules ?? [], rule)
    await settingAPI.update({ approvalAllowRules: nextRules })
  } catch {
    // Still honor the user's approval for this turn even if persistence failed.
  } finally {
    savingRule.value = false
    decide(true)
  }
}
</script>

<template>
  <aside class="approval-dock" :data-pending-tool-call-id="item.toolCallId" :aria-label="t('toolWaitingApproval')">
    <div class="approval-row">
      <span class="approval-chip">
        <MdiIcon :path="toolIcon" :size="13" aria-hidden="true" />
        <span>{{ toolLabel }}</span>
      </span>

      <span v-if="current.source !== undefined" class="approval-source">
        {{ current.source ? t('approvalDockSource', { name: current.source }) : t('toolRunSubagent') }}
      </span>

      <span class="approval-desc" v-tooltip.truncate="toolSummary || toolCommandLabel">
        {{ toolSummary || toolCommandLabel }}
      </span>

      <div v-if="approvals.length > 1" class="approval-pager">
        <button type="button" class="approval-pager-btn" :aria-label="t('approvalDockPrevious')" :disabled="index === 0" @click="index--">
          <ChevronLeft :size="13" aria-hidden="true" />
        </button>
        <span class="approval-pager-count">{{ index + 1 }} / {{ approvals.length }}</span>
        <button type="button" class="approval-pager-btn" :aria-label="t('approvalDockNext')" :disabled="index === approvals.length - 1" @click="index++">
          <ChevronRight :size="13" aria-hidden="true" />
        </button>
      </div>

      <div class="approval-actions">
        <button type="button" class="approval-btn approval-btn--reject" @click="decide(false)">
          {{ t('toolCallReject') }}
        </button>
        <button type="button" class="approval-btn approval-btn--approve" @click="decide(true)">
          {{ t('toolCallApprove') }}
        </button>
      </div>
    </div>

    <div v-if="primaryCommand || hasExtraArgs" class="approval-cmd-bar">
      <code v-if="primaryCommand" class="approval-cmd-text">
        <span class="approval-prompt" aria-hidden="true">$</span>
        <span class="approval-cmd-value">{{ primaryCommand }}</span>
      </code>
      <span v-else class="approval-cmd-placeholder">{{ toolCommandLabel || toolSummary || rawArgs.split('\n')[0] }}</span>
      <button
        v-if="hasExtraArgs"
        type="button"
        class="approval-detail-toggle"
        :aria-expanded="expanded"
        @click="expanded = !expanded"
      >
        <span>{{ t(expanded ? 'approvalDockLess' : 'approvalDockMore') }}</span>
        <component :is="expanded ? ChevronUp : ChevronDown" :size="12" aria-hidden="true" />
      </button>
    </div>

    <Transition name="sb-collapse">
      <div v-if="expanded && hasExtraArgs" class="sb-collapse-shell">
        <div class="sb-collapse-inner">
          <pre class="approval-args sb-scrollbar">{{ rawArgs }}</pre>
        </div>
      </div>
    </Transition>

    <ToolApprovalWarning :item="item" />

    <div v-if="approvals.length > 1 || suggestedRule" class="approval-batch-row">
      <button
        v-if="suggestedRule"
        type="button"
        class="approval-batch-btn approval-batch-btn--rule"
        :disabled="savingRule"
        v-tooltip="t('approvalAlwaysAllowHint', { rule: suggestedRuleLabel })"
        @click="alwaysAllowCurrent"
      >
        {{ t('approvalAlwaysAllow') }}
      </button>
      <template v-if="approvals.length > 1">
        <button type="button" class="approval-batch-btn" @click="decide(false, true)">{{ t('toolCallRejectAll') }}</button>
        <button type="button" class="approval-batch-btn approval-batch-btn--approve" @click="decide(true, true)">{{ t('toolCallApproveAll') }}</button>
      </template>
    </div>
  </aside>
</template>

<style scoped>
.approval-dock {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 6px;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid var(--primary-alpha-20, var(--border-default));
  background: var(--glass-card, var(--bg-elevated));
  box-shadow: var(--glass-rim);
  color: var(--text-primary);
  font-size: 12px;
  transition: border-color 150ms ease;
}

.approval-dock:hover {
  border-color: var(--primary-alpha-30, var(--border-strong));
}

.approval-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}

.approval-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
  padding: 2px 8px;
  border-radius: 6px;
  border: 1px solid var(--primary-alpha-18);
  background: var(--primary-alpha-08);
  color: var(--sb-brand);
  font-size: 12px;
  font-weight: 600;
  line-height: 1.4;
}

.approval-source {
  flex-shrink: 0;
  max-width: 160px;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
  color: var(--text-secondary);
  font-size: 11px;
  line-height: 1.35;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.approval-desc {
  flex: 1;
  min-width: 100px;
  color: var(--text-primary);
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.approval-pager {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
  padding: 1px 3px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
}

.approval-pager-count {
  padding: 0 4px;
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.approval-pager-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  padding: 0;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--text-secondary);
  cursor: pointer;
}

.approval-pager-btn:hover:not(:disabled) {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.approval-pager-btn:disabled {
  opacity: 0.35;
  cursor: default;
}

.approval-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
  margin-inline-start: auto;
}

.approval-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 27px;
  padding: 2px 11px 0;
  border-radius: 7px;
  font-size: 12px;
  font-weight: 500;
  line-height: 1.25;
  cursor: pointer;
  transition: background-color 130ms ease, border-color 130ms ease, color 130ms ease, opacity 130ms ease, transform 90ms ease;
}

.approval-btn:active {
  transform: scale(0.98);
}

.approval-btn--reject {
  background: var(--input-bg);
  border: 1px solid var(--border-default, var(--border-subtle));
  color: var(--text-secondary);
}

.approval-btn--reject:hover {
  color: var(--color-danger);
  border-color: var(--danger-alpha-24);
  background: var(--danger-alpha-04);
}

.approval-btn--approve {
  background: var(--sb-brand);
  border: 1px solid var(--sb-brand);
  color: #ffffff;
}

.approval-btn--approve:hover {
  background: var(--sb-brand-hover);
  border-color: var(--sb-brand-hover);
}

.approval-cmd-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-width: 0;
  padding: 6px 10px;
  border-radius: 8px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
}

.approval-cmd-text {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  min-width: 0;
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--text-primary);
}

.approval-prompt {
  color: var(--sb-brand);
  opacity: 0.78;
  font-weight: 700;
  flex-shrink: 0;
  user-select: none;
}

.approval-cmd-value,
.approval-cmd-placeholder {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.approval-cmd-placeholder {
  flex: 1;
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: 12px;
}

.approval-detail-toggle {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  flex-shrink: 0;
  padding: 2px 5px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--text-muted);
  font-size: 11px;
  cursor: pointer;
  transition: background-color 140ms ease, color 140ms ease;
}

.approval-detail-toggle:hover {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.approval-args {
  margin: 0;
  padding: 8px 10px;
  max-height: 15em;
  overflow: auto;
  border-radius: 8px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
  font-family: var(--font-mono);
  font-size: 12px;
  line-height: 1.5;
  color: var(--tool-detail-body-text, var(--text-primary));
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.approval-batch-row {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}

.approval-batch-btn {
  padding: 2px 8px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  font-size: 11px;
  font-weight: 500;
  cursor: pointer;
}

.approval-batch-btn:hover {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.approval-batch-btn--rule {
  margin-inline-end: auto;
  color: var(--text-secondary);
}

.approval-batch-btn--rule:hover {
  color: var(--sb-brand);
  background: var(--primary-alpha-06);
}

.approval-batch-btn--approve {
  color: var(--sb-brand);
  font-weight: 600;
}

.approval-batch-btn--approve:hover {
  background: var(--primary-alpha-08);
}

.approval-dock button:focus-visible {
  outline: 2px solid var(--focus-ring, var(--sb-brand));
  outline-offset: 1px;
}
</style>
