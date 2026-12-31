<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ContextUsageData } from '@/api/chatSocket'
import type { TurnMetrics } from '../../../../shared/chat-protocol/events.js'
import { contextUsageTone, formatContextTokenCount } from '@/utils/contextSize'

const props = defineProps<{
  usage: ContextUsageData
  modelLabel: string
  turnMetrics?: TurnMetrics | null
  isStreaming?: boolean
  compacting?: boolean
  disabled?: boolean
}>()
const emit = defineEmits<{ compact: [] }>()
const { t } = useI18n()
const open = ref(false)
const root = ref<HTMLElement | null>(null)

const tone = computed(() => contextUsageTone(props.usage.usedPercent))
const progress = computed(() => Math.max(0, Math.min(100, props.usage.usedPercent)))
const statusLabel = computed(() => props.compacting || props.usage.state === 'compacting'
  ? t('contextStatusCompacting')
  : props.usage.state === 'cooldown'
    ? t('contextStatusCooldown')
    : props.usage.isCompacted ? t('contextStatusCompacted') : t('contextStatusFull'))
const reasonLabel = computed(() => {
  const keys: Record<string, string> = {
    overflow: 'contextReasonOverflow', pressure: 'contextReasonPressure',
    manual: 'contextReasonManual', idle: 'contextReasonIdle',
  }
  const key = keys[props.usage.compactionReason || '']
  return key ? t(key) : props.usage.compactionReason
})
const savedTokens = computed(() => Math.max(0, (props.usage.compactionBeforeTokens || 0) - (props.usage.compactionAfterTokens || 0)))
const hasTurnMetrics = computed(() => Boolean(
  props.turnMetrics && (
    props.turnMetrics.ttftMs !== undefined
    || props.turnMetrics.tokensPerSecond !== undefined
    || props.turnMetrics.outputTokens !== undefined
  ),
))
const formattedTtft = computed(() => {
  const ms = props.turnMetrics?.ttftMs
  if (ms === undefined) return ''
  return ms < 1000 ? `${Math.round(ms)} ms` : `${(ms / 1000).toFixed(2)} s`
})
const formattedSpeed = computed(() => {
  const rate = props.turnMetrics?.tokensPerSecond
  return rate === undefined ? '' : `${rate.toFixed(1)} t/s`
})
const formattedGenerationTime = computed(() => {
  const ms = props.turnMetrics?.generationMs
  if (ms === undefined || ms <= 0) return ''
  return ms < 1000 ? `${Math.round(ms)} ms` : `${(ms / 1000).toFixed(2)} s`
})
const liveSpeedBadge = computed(() => (props.isStreaming && formattedSpeed.value ? formattedSpeed.value : ''))

function layerLabel(layer: string) {
  const keys: Record<string, string> = {
    system: 'contextLayerSystem', project: 'contextLayerProject', tools: 'contextLayerTools',
    skill_catalog: 'contextLayerSkillCatalog', memory: 'contextLayerMemory', runtime: 'contextLayerRuntime',
    compaction: 'contextLayerCompaction', recent_conversation: 'contextLayerRecentConversation',
    current_turn: 'contextLayerCurrentTurn', runtime_state: 'contextLayerRuntimeState',
  }
  return keys[layer] ? t(keys[layer]!) : layer
}

function onDocumentPointerDown(event: PointerEvent) {
  if (open.value && root.value && !root.value.contains(event.target as Node)) open.value = false
}
function onDocumentKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') open.value = false
}
function compact() {
  open.value = false
  emit('compact')
}
watch(() => props.usage.sessionId, () => { open.value = false })
onMounted(() => {
  document.addEventListener('pointerdown', onDocumentPointerDown)
  document.addEventListener('keydown', onDocumentKeydown)
})
onUnmounted(() => {
  document.removeEventListener('pointerdown', onDocumentPointerDown)
  document.removeEventListener('keydown', onDocumentKeydown)
})
</script>

<template>
  <div ref="root" class="context-usage relative z-[120] inline-flex items-center gap-1.5">
    <button
      type="button"
      class="context-usage-trigger"
      :class="{ 'context-usage-trigger--with-speed': Boolean(liveSpeedBadge) }"
      :aria-label="t('contextUsageLabel')"
      :aria-expanded="open"
      v-tooltip="t('contextUsageDetails')"
      @click="open = !open"
    >
      <span v-if="liveSpeedBadge" class="context-usage-live-speed">
        <span class="context-usage-live-dot" aria-hidden="true" />
        <span>{{ liveSpeedBadge }}</span>
      </span>
      <svg
        class="context-usage-indicator"
        :class="`context-usage-indicator--${tone}`"
        width="16"
        height="16"
        viewBox="0 0 16 16"
        fill="none"
        stroke-width="2.2"
        aria-hidden="true"
      >
        <circle class="context-usage-track" cx="8" cy="8" r="6.5" />
        <circle class="context-usage-progress" cx="8" cy="8" r="6.5" pathLength="100"
          stroke-dasharray="100" :stroke-dashoffset="100 - progress" transform="rotate(-90 8 8)" />
      </svg>
    </button>
    <Transition name="context-popover">
      <section v-if="open" class="context-usage-panel" :aria-label="t('contextUsageDetails')">
        <header class="context-usage-header">
          <div class="min-w-0">
            <h3>{{ t('contextUsageLabel') }}</h3>
            <p v-tooltip.truncate="modelLabel">{{ modelLabel }}</p>
          </div>
          <strong>{{ usage.usedPercent }}%</strong>
        </header>

        <dl class="context-usage-grid">
          <dt>{{ t('contextUsedTokens') }}</dt><dd>{{ formatContextTokenCount(usage.usedTokens) }}</dd>
          <dt>{{ t('contextTotalTokens') }}</dt><dd>{{ formatContextTokenCount(usage.totalTokens) }}</dd>
          <dt>{{ t('contextAvailablePercent') }}</dt><dd>{{ usage.availablePercent }}%</dd>
          <dt v-if="usage.inputBudget">{{ t('contextInputBudget') }}</dt><dd v-if="usage.inputBudget">{{ formatContextTokenCount(usage.inputBudget) }}</dd>
          <dt v-if="usage.outputReserve">{{ t('contextOutputReserve') }}</dt><dd v-if="usage.outputReserve">{{ formatContextTokenCount(usage.outputReserve) }}</dd>
          <dt>{{ t('contextMeasurement') }}</dt><dd>{{ t(usage.source === 'provider-reported' ? 'contextProviderReported' : 'contextEstimated') }}</dd>
          <dt>{{ t('contextStatus') }}</dt><dd>{{ statusLabel }}</dd>
        </dl>

        <div v-if="hasTurnMetrics" class="context-usage-section">
          <div class="context-usage-section-head">
            <h4>{{ t('turnMetricsSection') }}</h4>
            <span v-if="isStreaming" class="context-usage-live-pill">LIVE</span>
          </div>
          <dl class="context-usage-grid context-usage-grid--compact">
            <template v-if="formattedTtft"><dt>{{ t('turnMetricsTtft') }}</dt><dd class="context-usage-mono">{{ formattedTtft }}</dd></template>
            <template v-if="formattedSpeed"><dt>{{ t('turnMetricsSpeed') }}</dt><dd class="context-usage-mono context-usage-speed-val">{{ formattedSpeed }}</dd></template>
            <template v-if="turnMetrics?.outputTokens !== undefined"><dt>{{ t('turnMetricsOutputTokens') }}</dt><dd class="context-usage-mono">{{ formatContextTokenCount(turnMetrics.outputTokens) }}</dd></template>
            <template v-if="!isStreaming && formattedGenerationTime"><dt>{{ t('turnMetricsGenerationTime') }}</dt><dd class="context-usage-mono">{{ formattedGenerationTime }}</dd></template>
          </dl>
        </div>

        <div v-if="usage.layers?.length" class="context-usage-section">
          <h4>{{ t('contextLayerBreakdown') }}</h4>
          <div v-for="layer in usage.layers" :key="layer.layer" class="context-layer-row">
            <span v-tooltip.truncate="layerLabel(layer.layer)">{{ layerLabel(layer.layer) }}</span>
            <span>{{ formatContextTokenCount(layer.tokens) }}</span>
          </div>
        </div>

        <div v-if="usage.compactedAt || usage.compactionFailure" class="context-usage-section">
          <h4>{{ t('contextLastCompaction') }}</h4>
          <dl v-if="usage.compactedAt" class="context-usage-grid">
            <dt v-if="usage.compactionBeforeTokens !== undefined && usage.compactionAfterTokens !== undefined">{{ t('contextLastCompaction') }}</dt>
            <dd v-if="usage.compactionBeforeTokens !== undefined && usage.compactionAfterTokens !== undefined">
              {{ formatContextTokenCount(usage.compactionBeforeTokens) }} → {{ formatContextTokenCount(usage.compactionAfterTokens) }}
            </dd>
            <dt v-if="savedTokens">{{ t('contextCompactionSaved') }}</dt><dd v-if="savedTokens">{{ formatContextTokenCount(savedTokens) }}</dd>
            <dt v-if="usage.compactionDurationMs !== undefined">{{ t('contextCompactionDuration') }}</dt><dd v-if="usage.compactionDurationMs !== undefined">{{ usage.compactionDurationMs }} ms</dd>
            <dt v-if="reasonLabel">{{ t('contextCompactionReason') }}</dt><dd v-if="reasonLabel">{{ reasonLabel }}</dd>
            <dt>{{ t('contextCompactedTime') }}</dt><dd>{{ new Date(usage.compactedAt).toLocaleString() }}</dd>
          </dl>
          <p v-if="usage.compactionFailure" class="context-usage-failure">{{ usage.compactionFailure }}</p>
        </div>

        <button
          type="button"
          class="context-compact-button"
          :disabled="disabled || compacting"
          @click="compact"
        >
          {{ compacting ? t('contextStatusCompacting') : t('contextCompactAction') }}
        </button>
      </section>
    </Transition>
  </div>
</template>

<style scoped>
.context-usage {
  flex-shrink: 0;
}
.context-usage-trigger {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  cursor: pointer;
  transition: background-color 140ms ease;
}
.context-usage-trigger--with-speed {
  padding: 2px 5px 2px 7px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
}
.context-usage-trigger--with-speed:hover {
  background: var(--bg-hover);
}
.context-usage-live-speed {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-family: var(--font-mono);
  font-size: 11px;
  line-height: 1;
  color: var(--text-secondary);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.context-usage-live-dot {
  width: 5px;
  height: 5px;
  border-radius: 999px;
  background: var(--sb-brand);
  box-shadow: 0 0 0 2px var(--primary-alpha-18, rgba(99, 102, 241, 0.2));
}
.context-usage-indicator {
  --context-usage-color: #22c55e;
  display: block;
  flex-shrink: 0;
}
.context-usage-indicator--warning { --context-usage-color: #f59e0b; }
.context-usage-indicator--danger { --context-usage-color: #ef4444; }
.context-usage-track { stroke: rgba(148, 163, 184, 0.28); }
.context-usage-progress {
  stroke: var(--context-usage-color);
  transition: stroke 160ms ease, stroke-dashoffset 160ms ease;
}
@media (prefers-reduced-motion: reduce) {
  .context-usage-progress { transition: none; }
}
.context-usage-panel {
  position: absolute;
  right: 0;
  bottom: calc(100% + 10px);
  width: min(340px, calc(100vw - 24px));
  max-height: min(560px, 70vh);
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-width: none;
  padding: 14px;
  border: 0.5px solid var(--glass-menu-border);
  border-radius: 14px;
  color: var(--text-primary);
  background: var(--glass-menu-bg);
  -webkit-backdrop-filter: var(--glass-menu-blur);
  backdrop-filter: var(--glass-menu-blur);
  box-shadow: var(--glass-menu-shadow);
}
.context-usage-panel::-webkit-scrollbar {
  display: none;
}
.context-usage-header { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }
.context-usage-header h3 { margin: 0; font-size: 14px; font-weight: 650; }
.context-usage-header p { margin: 3px 0 0; overflow: hidden; color: var(--text-muted); font-size: 11px; text-overflow: ellipsis; white-space: nowrap; }
.context-usage-header strong { font-size: 18px; }
.context-usage-grid { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 5px 12px; margin: 12px 0 0; font-size: 12px; }
.context-usage-grid dt { color: var(--text-muted); }
.context-usage-grid dd { margin: 0; text-align: right; }
.context-usage-section { margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--menu-border); }
.context-usage-section h4 { margin: 0 0 7px; font-size: 12px; font-weight: 650; }
.context-usage-section-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 7px; }
.context-usage-section-head h4 { margin: 0; }
.context-usage-live-pill { padding: 1px 5px; border-radius: 999px; font-size: 11px; font-weight: 700; letter-spacing: 0.04em; color: var(--sb-brand); background: var(--primary-alpha-12); }
.context-usage-grid--compact { margin-top: 0; }
.context-usage-mono { font-family: var(--font-mono); font-variant-numeric: tabular-nums; }
.context-usage-speed-val { color: var(--text-primary); font-weight: 600; }
.context-layer-row { display: flex; justify-content: space-between; gap: 12px; padding: 3px 0; color: var(--text-secondary); font-size: 11px; }
.context-layer-row span:first-child { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.context-usage-failure { margin: 8px 0 0; color: var(--tool-error-text); font-size: 11px; line-height: 1.5; overflow-wrap: anywhere; }
.context-compact-button { width: 100%; margin-top: 14px; padding: 8px 12px; border: 1px solid var(--primary-alpha-20); border-radius: 8px; color: var(--sb-brand); background: var(--primary-alpha-08); font-size: 12px; font-weight: 600; cursor: pointer; }
.context-compact-button:hover:not(:disabled) { background: var(--primary-alpha-12); }
.context-compact-button:disabled { opacity: .5; cursor: not-allowed; }
.context-popover-enter-active, .context-popover-leave-active { transition: opacity 130ms ease, transform 130ms ease; transform-origin: bottom right; }
.context-popover-enter-from, .context-popover-leave-to { opacity: 0; transform: translateY(4px) scale(.98); }
</style>
