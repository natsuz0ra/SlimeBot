<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import { useI18n } from 'vue-i18n'
import { usageAPI, type UsageGroup, type UsageSummary } from '@/api/usage'
import { useSlidingIndicator } from '@/composables/useSlidingIndicator'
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
const hasLoaded = ref(false)
const refreshing = ref(false)
const group = ref<UsageGroup>('session')
const displayGroup = ref<UsageGroup>('session')
const range = ref<UsageTimeRange>(defaultUsageTimeRange)
const rows = ref<UsageSummary[]>([])
const groupTabsRef = ref<HTMLElement>()
const rangeTabsRef = ref<HTMLElement>()
const summaryCache = new Map<string, UsageSummary[]>()
let activeController: AbortController | null = null
let refreshTimer: ReturnType<typeof setTimeout> | undefined

const {
  indicatorStyle: groupIndicatorStyle,
  indicatorAnimated: groupIndicatorAnimated,
} = useSlidingIndicator(groupTabsRef, [group, locale])
const {
  indicatorStyle: rangeIndicatorStyle,
  indicatorAnimated: rangeIndicatorAnimated,
} = useSlidingIndicator(rangeTabsRef, [range, locale])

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
  return formatUsageRowLabel(displayGroup.value, row, {
    unclassified: t('usageUnclassified'),
    telegram: t('telegram'),
    translate: t,
  })
}

function rowTooltip(row: UsageSummary) {
  const base = label(row)
  if (displayGroup.value === 'session' && row.rootSessionId && base !== row.rootSessionId) {
    return `${base} (${row.rootSessionId})`
  }
  if (displayGroup.value === 'model' && row.modelConfigId) {
    return `${base} (${row.modelConfigId})`
  }
  return { text: base, truncate: true }
}

function isPlatformRow(row: UsageSummary) {
  return displayGroup.value === 'session' && isMessagePlatformSessionId(row.rootSessionId)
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
  clearTimeout(refreshTimer)
  const controller = new AbortController()
  activeController = controller
  const requestGroup = group.value
  const requestRange = range.value
  const cacheKey = `${requestGroup}:${requestRange}`
  const cached = summaryCache.get(cacheKey)
  if (cached) {
    rows.value = cached
    displayGroup.value = requestGroup
    hasLoaded.value = true
  }
  loading.value = true
  refreshing.value = false
  if (hasLoaded.value && !cached) {
    refreshTimer = setTimeout(() => {
      if (activeController === controller) refreshing.value = true
    }, 150)
  }
  try {
    const windowRange = resolveUsageTimeRange(requestRange)
    const result = await usageAPI.summary(requestGroup, {
      ...windowRange,
      signal: controller.signal,
    })
    if (activeController === controller) {
      summaryCache.set(cacheKey, result)
      rows.value = result
      displayGroup.value = requestGroup
      hasLoaded.value = true
    }
  } catch (error) {
    if (activeController !== controller || isCanceledError(error)) return
    toast.error(t('usageLoadFailed'))
  } finally {
    if (activeController === controller) {
      clearTimeout(refreshTimer)
      loading.value = false
      refreshing.value = false
    }
  }
}

watch([group, range], load)
onMounted(load)

onUnmounted(() => {
  clearTimeout(refreshTimer)
  activeController?.abort()
  activeController = null
})
</script>

<template>
  <div class="usage-tab">
    <p class="usage-description">{{ t('usageDescription') }}</p>
    <div class="usage-toolbar">
      <div ref="groupTabsRef" class="usage-btn-group" role="group" :aria-label="t('usageSettings')">
        <span class="usage-segment-indicator" :class="{ animated: groupIndicatorAnimated }" :style="groupIndicatorStyle" aria-hidden="true" />
        <button
          v-for="item in ['session', 'model', 'project'] as UsageGroup[]"
          :key="item"
          type="button"
          :aria-pressed="group === item"
          :class="{ active: group === item }"
          @click="group = item"
        >
          <span class="control-label">{{ t(`usageGroup_${item}`) }}</span>
        </button>
      </div>
      <div ref="rangeTabsRef" class="usage-btn-group" role="group" :aria-label="t('usageRangeLabel')">
        <span class="usage-segment-indicator" :class="{ animated: rangeIndicatorAnimated }" :style="rangeIndicatorStyle" aria-hidden="true" />
        <button
          v-for="item in usageTimeRanges"
          :key="item"
          type="button"
          :aria-pressed="range === item"
          :class="{ active: range === item }"
          @click="range = item"
        >
          <span class="control-label">{{ t(`usageRange_${item}`) }}</span>
        </button>
      </div>
    </div>

    <div v-if="!hasLoaded && loading" class="usage-empty"><LoadingSpinner /></div>
    <div v-else class="usage-content" :class="{ 'is-refreshing': refreshing }">
      <div v-if="rows.length" class="usage-summary-strip">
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

      <div v-if="!rows.length" class="usage-empty">{{ t('usageEmpty') }}</div>
      <div v-else class="usage-table">
        <div class="usage-row usage-head">
          <span>{{ t(`usageGroup_${displayGroup}`) }}</span>
          <span>{{ t('usageRequests') }}</span>
          <span>{{ t('usageInput') }}</span>
          <span>{{ t('usageOutput') }}</span>
          <span>{{ t('usageCacheRead') }}</span>
          <span v-tooltip="t('usageCacheHitRateHint')">{{ t('usageCacheHitRate') }}</span>
        </div>
        <div v-for="row in rows" :key="`${displayGroup}:${row.groupKey}`" class="usage-row">
          <div class="usage-name-cell">
            <button
              v-if="displayGroup === 'session' && canJumpToUsageSession(row)"
              type="button"
              class="usage-session-link"
              v-tooltip="rowTooltip(row)"
              @click="emit('openSession', row.rootSessionId!)"
            >
              {{ label(row) }}
            </button>
            <strong v-else v-tooltip="rowTooltip(row)">{{ label(row) }}</strong>
            <span v-if="displayGroup === 'session' && row.sessionKind === 'task_run'" class="usage-badge usage-badge--accent">
              <span class="control-label">{{ t('usageSessionTaskRun') }}</span>
            </span>
            <span v-else-if="isPlatformRow(row)" class="usage-badge usage-badge--accent"><span class="control-label">IM</span></span>
            <span v-if="displayGroup === 'session' && !row.sessionExists" class="usage-badge usage-badge--muted">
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
  </div>
</template>

<style scoped>
.usage-tab { display: flex; flex-direction: column; gap: 16px; color: var(--text-primary); container-type: inline-size; }
.usage-description { margin: 0; font-size: 12px; color: var(--text-muted); line-height: 1.7; }
.usage-toolbar { display: flex; justify-content: space-between; gap: 10px; align-items: center; flex-wrap: wrap; font-size: 12px; }
.usage-btn-group { position: relative; display: inline-flex; gap: 3px; flex-wrap: wrap; padding: 3px; border-radius: 9px; border: 1px solid var(--border-subtle); background: var(--bg-subtle); }
.usage-segment-indicator { position: absolute; top: 0; left: 0; z-index: 0; border-radius: 7px; background: var(--primary-alpha-12); pointer-events: none; will-change: transform, width; }
.usage-segment-indicator.animated { transition: transform 220ms cubic-bezier(0.22, 1, 0.36, 1), width 220ms cubic-bezier(0.22, 1, 0.36, 1), height 220ms cubic-bezier(0.22, 1, 0.36, 1), opacity 140ms ease; }
.usage-btn-group button { position: relative; z-index: 1; display: inline-flex; align-items: center; justify-content: center; min-height: 30px; padding-inline: 10px; padding-block: 0; border: 0; border-radius: 7px; background: transparent; color: var(--text-secondary); font-size: 12px; line-height: 1.25; cursor: pointer; transition: color 180ms ease; }
.usage-btn-group button:hover:not(.active) { color: var(--text-primary); }
.usage-btn-group button.active { color: var(--sb-brand); font-weight: 600; }
.usage-btn-group button:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 1px; }
.usage-content { display: flex; flex-direction: column; gap: 16px; transition: opacity 160ms ease; }
.usage-content.is-refreshing { opacity: 0.65; }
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
@media (prefers-reduced-motion: reduce) {
  .usage-segment-indicator.animated { transition: none; }
}
@container (max-width: 490px) {
  .usage-summary-strip { grid-template-columns: repeat(3, minmax(0, 1fr)); }
}
@container (max-width: 300px) {
  .usage-summary-strip { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
</style>
