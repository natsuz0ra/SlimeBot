<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import { useI18n } from 'vue-i18n'
import { usageAPI, type UsageGroup, type UsageSummary } from '@/api/usage'
import { useToast } from '@/composables/useToast'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { formatCompactNumber } from '@/utils/contextSize'
import { isMessagePlatformSessionId } from '@/utils/messagePlatformSessions'
import { formatCacheHitRate } from '../../../../shared/chat-protocol/usage.js'
import {
  canJumpToUsageSession,
  defaultUsageTimeRange,
  formatUsageRowLabel,
  resolveUsageTimeRange,
  usageTimeRanges,
  type UsageTimeRange,
} from '@/utils/usageRange'

const emit = defineEmits<{
  openSession: [sessionId: string]
}>()

const { t, locale } = useI18n()
const toast = useToast()
const loading = ref(false)
const group = ref<UsageGroup>('session')
const range = ref<UsageTimeRange>(defaultUsageTimeRange)
const rows = ref<UsageSummary[]>([])
let activeController: AbortController | null = null

const totals = computed(() => rows.value.reduce(
  (acc, row) => ({
    requests: acc.requests + row.requestCount,
    input: acc.input + (row.totalInputTokens ?? row.inputTokens),
    totalInput: acc.totalInput + (row.totalInputTokens ?? 0),
    output: acc.output + row.outputTokens,
    cacheRead: acc.cacheRead + row.cacheReadInputTokens,
  }),
  { requests: 0, input: 0, output: 0, cacheRead: 0, totalInput: 0 },
))

function label(row: UsageSummary) {
  return formatUsageRowLabel(group.value, row, {
    unclassified: t('usageUnclassified'),
    telegram: t('telegram'),
    translate: t,
  })
}

function rowTooltip(row: UsageSummary) {
  const base = label(row)
  if (group.value === 'session' && row.rootSessionId && base !== row.rootSessionId) {
    return `${base} (${row.rootSessionId})`
  }
  if (group.value === 'model' && row.modelConfigId) {
    return `${base} (${row.modelConfigId})`
  }
  return { text: base, truncate: true }
}

function isPlatformRow(row: UsageSummary) {
  return group.value === 'session' && isMessagePlatformSessionId(row.rootSessionId)
}

function exactNumber(value: number) {
  return new Intl.NumberFormat().format(value)
}

function compactNumber(value: number) {
  return formatCompactNumber(value)
}

function isCanceledError(error: unknown) {
  if (isAxiosError(error) && error.code === 'ERR_CANCELED') return true
  return error instanceof Error && error.name === 'AbortError'
}

async function load() {
  activeController?.abort()
  const controller = new AbortController()
  activeController = controller
  loading.value = true
  try {
    const windowRange = resolveUsageTimeRange(range.value)
    const result = await usageAPI.summary(group.value, {
      ...windowRange,
      signal: controller.signal,
    })
    if (activeController === controller) rows.value = result
  } catch (error) {
    if (activeController !== controller || isCanceledError(error)) return
    toast.error(t('usageLoadFailed'))
  } finally {
    if (activeController === controller) {
      loading.value = false
    }
  }
}

watch([group, range], load)
onMounted(load)

onUnmounted(() => {
  activeController?.abort()
  activeController = null
})
</script>

<template>
  <div class="usage-tab">
    <p class="usage-description">{{ t('usageDescription') }}</p>
    <div class="usage-toolbar">
      <div class="usage-btn-group" role="group" :aria-label="t('usageSettings')">
        <button
          v-for="item in ['session', 'model', 'project'] as UsageGroup[]"
          :key="item"
          type="button"
          :class="{ active: group === item }"
          @click="group = item"
        >
          <span class="control-label">{{ t(`usageGroup_${item}`) }}</span>
        </button>
      </div>
      <div class="usage-btn-group" role="group" :aria-label="t('usageRangeLabel')">
        <button
          v-for="item in usageTimeRanges"
          :key="item"
          type="button"
          :class="{ active: range === item }"
          @click="range = item"
        >
          <span class="control-label">{{ t(`usageRange_${item}`) }}</span>
        </button>
      </div>
    </div>

    <div v-if="!loading && rows.length" class="usage-summary-strip">
      <div class="usage-stat">
        <span>{{ t('usageRequests') }}</span>
        <strong v-tooltip="exactNumber(totals.requests)">{{ compactNumber(totals.requests) }}</strong>
      </div>
      <div class="usage-stat">
        <span>{{ t('usageInput') }}</span>
        <strong v-tooltip="exactNumber(totals.input)">{{ compactNumber(totals.input) }}</strong>
      </div>
      <div class="usage-stat">
        <span>{{ t('usageOutput') }}</span>
        <strong v-tooltip="exactNumber(totals.output)">{{ compactNumber(totals.output) }}</strong>
      </div>
      <div class="usage-stat">
        <span>{{ t('usageCacheRead') }}</span>
        <strong v-tooltip="exactNumber(totals.cacheRead)">{{ compactNumber(totals.cacheRead) }}</strong>
      </div>
      <div class="usage-stat" v-tooltip="t('usageCacheHitRateHint')">
        <span>{{ t('usageCacheHitRate') }}</span>
        <strong>{{ formatCacheHitRate(totals.cacheRead, totals.totalInput, locale) }}</strong>
      </div>
    </div>

    <div v-if="loading" class="usage-empty"><LoadingSpinner /></div>
    <div v-else-if="!rows.length" class="usage-empty">{{ t('usageEmpty') }}</div>
    <div v-else class="usage-table">
      <div class="usage-row usage-head">
        <span>{{ t(`usageGroup_${group}`) }}</span>
        <span>{{ t('usageRequests') }}</span>
        <span>{{ t('usageInput') }}</span>
        <span>{{ t('usageOutput') }}</span>
        <span>{{ t('usageCacheRead') }}</span>
        <span v-tooltip="t('usageCacheHitRateHint')">{{ t('usageCacheHitRate') }}</span>
      </div>
      <div v-for="row in rows" :key="row.groupKey" class="usage-row">
        <div class="usage-name-cell">
          <button
            v-if="group === 'session' && canJumpToUsageSession(row)"
            type="button"
            class="usage-session-link"
            v-tooltip="rowTooltip(row)"
            @click="emit('openSession', row.rootSessionId!)"
          >
            {{ label(row) }}
          </button>
          <strong v-else v-tooltip="rowTooltip(row)">{{ label(row) }}</strong>
          <span v-if="group === 'session' && row.sessionKind === 'task_run'" class="usage-badge usage-badge--accent">
            <span class="control-label">{{ t('usageSessionTaskRun') }}</span>
          </span>
          <span v-else-if="isPlatformRow(row)" class="usage-badge usage-badge--accent"><span class="control-label">IM</span></span>
          <span v-if="group === 'session' && !row.sessionExists" class="usage-badge usage-badge--muted">
            <span class="control-label">{{ t('usageSessionDeleted') }}</span>
          </span>
        </div>
        <span v-tooltip="exactNumber(row.requestCount)">{{ compactNumber(row.requestCount) }}</span>
        <span v-tooltip="exactNumber(row.totalInputTokens ?? row.inputTokens)">{{ compactNumber(row.totalInputTokens ?? row.inputTokens) }}</span>
        <span v-tooltip="exactNumber(row.outputTokens)">{{ compactNumber(row.outputTokens) }}</span>
        <span v-tooltip="exactNumber(row.cacheReadInputTokens)">{{ compactNumber(row.cacheReadInputTokens) }}</span>
        <span>{{ formatCacheHitRate(row.cacheReadInputTokens, row.totalInputTokens ?? 0, locale) }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.usage-tab { display: flex; flex-direction: column; gap: 16px; color: var(--text-primary); container-type: inline-size; }
.usage-description { margin: 0; font-size: 12px; color: var(--text-muted); line-height: 1.7; }
button { padding: 6px 11px; border: 1px solid var(--input-border); border-radius: 8px; cursor: pointer; color: var(--text-secondary); background: var(--input-bg); font-size: 12px; transition: border-color 140ms ease, color 140ms ease, background 140ms ease; }
button:hover:not(:disabled) { border-color: var(--border-strong); background: var(--bg-hover); color: var(--text-primary); }
button.active { color: var(--sb-brand); border-color: var(--sb-brand); background: var(--primary-alpha-10); }
.usage-toolbar { display: flex; justify-content: space-between; gap: 10px; align-items: center; flex-wrap: wrap; font-size: 12px; }
.usage-btn-group { display: flex; gap: 6px; flex-wrap: wrap; }
.usage-btn-group button { display: inline-flex; align-items: center; justify-content: center; min-height: 30px; padding-block: 0; line-height: 1.25; }
.usage-summary-strip { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); gap: 10px; }
.usage-stat { padding: 10px 12px; border: 1px solid var(--border-subtle); border-radius: 8px; background: var(--bg-subtle); display: flex; flex-direction: column; gap: 4px; font-variant-numeric: tabular-nums; }
.usage-stat span { font-size: 11px; color: var(--text-muted); }
.usage-stat strong { font-size: 15px; font-weight: 650; color: var(--text-primary); }
.usage-table { border: 1px solid var(--border-subtle); border-radius: 8px; overflow-x: auto; }
.usage-row { display: grid; grid-template-columns: minmax(120px, 2fr) repeat(5, minmax(64px, 1fr)); min-width: 524px; gap: 12px; padding: 11px 12px; align-items: center; font-size: 12px; font-variant-numeric: tabular-nums; }
.usage-row + .usage-row { border-top: 1px solid var(--border-subtle); }
.usage-name-cell { display: flex; align-items: center; gap: 6px; min-width: 0; }
.usage-name-cell strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.usage-session-link { padding: 0; border: 0; background: transparent; color: var(--text-primary); font-weight: 600; text-align: left; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 100%; }
.usage-session-link:hover { color: var(--sb-brand); text-decoration: underline; background: transparent; }
.usage-badge { flex-shrink: 0; padding: 1px 6px; border-radius: 6px; font-size: 10px; font-weight: 600; line-height: 1.5; }
.usage-badge--muted { color: var(--text-muted); background: var(--bg-subtle); }
.usage-badge--accent { color: var(--sb-brand); background: var(--primary-alpha-10); }
.usage-head { color: var(--text-muted); background: var(--bg-subtle); }
.usage-empty { padding: 30px; display: flex; justify-content: center; color: var(--text-muted); font-size: 12px; }
@container (max-width: 490px) {
  .usage-summary-strip { grid-template-columns: repeat(3, minmax(0, 1fr)); }
}
@container (max-width: 300px) {
  .usage-summary-strip { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
</style>
