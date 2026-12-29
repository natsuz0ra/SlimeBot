<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { isAxiosError } from 'axios'
import { CalendarClock, ChevronRight, CircleAlert, CircleCheck, CirclePause, Clock, Play, Plus, RefreshCw } from 'lucide-vue-next'
import AppDialog from '@/components/ui/AppDialog.vue'
import AppSelect, { type SelectOption } from '@/components/ui/AppSelect.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { useToast } from '@/composables/useToast'
import AppTextInput from '@/components/ui/AppTextInput.vue'
import TaskRunTimeline from '@/components/home/TaskRunTimeline.vue'
import { scheduleAPI, type CreateScheduledTaskInput, type DeliverablePlatformTarget, type ScheduledTask, type ScheduledTaskRun, type TaskRunStatus } from '@/api/schedule'
import { settingAPI } from '@/api/settings'
import { deliveryChoice, deliveryFields, recentDeliveryRoutes } from '@/utils/scheduleDelivery'
import { taskRunDurationSeconds, taskRunPreview } from '@/utils/scheduleHistory'
import { renderMarkdown } from '@/utils/markdown'
import type { LLMConfig, ThinkingLevel } from '@/types/settings'
import { buildThinkingOptions, fixedThinkingLabel, normalizeThinkingLevel, selectThinkingLevel } from '@/utils/thinkingLevels'

const props = defineProps<{ modelOptions: SelectOption[]; models: LLMConfig[]; initialWorkingDirectory?: string }>()
const toast = useToast()
const view = ref<'tasks' | 'history'>('tasks')
const createVisible = ref(false)
const editingTask = ref<ScheduledTask | null>(null)
const creating = ref(false)
const taskActionId = ref('')
const taskForm = ref<HTMLFormElement | null>(null)
const draft = reactive({
  name: '', prompt: '', kind: 'interval' as ScheduledTask['scheduleKind'], runAt: '', intervalMinutes: 60, cronExpr: '0 9 * * *',
  modelConfigId: '', thinkingLevel: 'off' as ThinkingLevel, workingDirectory: '', timezone: '',
  deliveryTarget: 'local', deliveryThreadId: '',
})
const { t, locale } = useI18n()
const platforms = ref<DeliverablePlatformTarget[]>([])
const deliveryLoadError = ref(false)
const deliveryOverride = ref<string | null>(null)
const tasks = ref<ScheduledTask[]>([])
const runs = ref<ScheduledTaskRun[]>([])
const taskId = ref('')
const status = ref('')
const loading = ref(false)
const loadingMore = ref(false)
const error = ref(false)
const hasMore = ref(false)
const detailVisible = ref(false)
const detail = ref<ScheduledTaskRun | null>(null)
const detailLoading = ref(false)
const detailError = ref(false)
const scheduledTaskDefaultModel = ref('')
const savingDefaultModel = ref(false)
const selectedTask = computed(() => tasks.value.find(task => task.id === taskId.value))
const waitingCount = computed(() => tasks.value.filter(task => task.status === 'scheduled').length)
const runningCount = computed(() => tasks.value.filter(task => task.status === 'running').length)
const statuses: Array<'' | TaskRunStatus> = ['', 'running', 'ok', 'error', 'interrupted']
const statusIcons = { running: Clock, ok: CircleCheck, error: CircleAlert, interrupted: CirclePause }
let listRequest: AbortController | undefined
let detailRequest: AbortController | undefined
let deliveryRequest: AbortController | undefined
let timer: ReturnType<typeof setInterval> | undefined
let generation = 0
let polling = false
const taskFilterOptions = computed<SelectOption[]>(() => [
  { value: '', label: t('scheduleAllTasks') },
  ...tasks.value.map(task => ({ value: task.id, label: task.name })),
])
const scheduleKindOptions = computed<SelectOption[]>(() => [
  { value: 'interval', label: t('scheduleInterval') },
  { value: 'once', label: t('scheduleOnce') },
  { value: 'cron', label: t('scheduleCron') },
])
const createModelOptions = computed<SelectOption[]>(() => [
  { value: '', label: t('scheduleDefaultModel') },
  ...props.modelOptions,
])
const defaultModelOptions = computed<SelectOption[]>(() => [
  { value: '', label: t('scheduleFollowGlobalModel') },
  ...props.modelOptions,
])
const recentRoutes = computed(() => recentDeliveryRoutes(platforms.value))
const selectedDelivery = computed(() => deliveryOverride.value ?? deliveryChoice(recentRoutes.value, draft.deliveryTarget, draft.deliveryThreadId))
const selectedPlatform = computed(() => platforms.value.find(platform => platform.platform === draft.deliveryTarget.split(':', 1)[0]))
const deliveryOptions = computed<SelectOption[]>(() => {
  const options: SelectOption[] = [{ value: 'local', label: t('scheduleDeliveryLocal') }]
  if (editingTask.value?.sessionId?.startsWith('im-platform-session:') || editingTask.value?.deliveryTarget === 'origin') {
    options.push({ value: 'origin', label: t('scheduleDeliveryOrigin') })
  }
  for (const platform of platforms.value) {
    if (platform.hasHomeChannel) {
      options.push({ value: platform.platform, label: t('scheduleDeliveryDefault', { platform: platform.name }) })
    }
  }
  options.push(...recentRoutes.value.map(route => ({ ...route, group: t('scheduleDeliveryRecent') })))
  options.push({ value: 'custom', label: t('scheduleDeliveryCustom') })
  if (!options.some(option => option.value === selectedDelivery.value)) {
    options.push({ value: selectedDelivery.value, label: deliveryLabel(draft.deliveryTarget) })
  }
  return options
})

const thinkingCapability = computed(() => {
  const effectiveModelId = draft.modelConfigId || scheduledTaskDefaultModel.value
  return props.models.find(model => model.id === effectiveModelId)?.thinking
})
const thinkingOptions = computed(() => buildThinkingOptions(thinkingCapability.value, t))
const thinkingLevel = computed(() => selectThinkingLevel(draft.thinkingLevel, thinkingCapability.value))
const thinkingStatus = computed(() => fixedThinkingLabel(thinkingCapability.value, t))

function date(value?: string) {
  if (!value) return '—'
  const parsed = new Date(value)
  return Number.isFinite(parsed.getTime()) ? parsed.toLocaleString(locale.value, { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '—'
}
function duration(run: ScheduledTaskRun) {
  const seconds = taskRunDurationSeconds(run.startedAt, run.finishedAt)
  if (seconds === null) return t(run.status === 'running' ? 'scheduleRunInProgress' : 'scheduleNoDuration')
  return seconds < 60 ? t('scheduleSeconds', { count: seconds }) : t('scheduleMinutesSeconds', { minutes: Math.floor(seconds / 60), seconds: seconds % 60 })
}
function preview(run: ScheduledTaskRun) {
  if (run.status === 'running') return t('scheduleRunningHint')
  if (run.status === 'interrupted') return t('scheduleInterruptedHint')
  return taskRunPreview(run.error || run.answer || '') || t('scheduleNoOutput')
}

async function load(quiet = false) {
  listRequest?.abort()
  const controller = new AbortController()
  listRequest = controller
  const current = ++generation
  loadingMore.value = false
  if (!quiet) { loading.value = true; error.value = false }
  try {
    const [taskRows, page] = await Promise.all([
      scheduleAPI.tasks(controller.signal),
      scheduleAPI.runs(taskId.value, status.value, 0, controller.signal),
    ])
    if (current !== generation) return
    tasks.value = taskRows
    // Keep already loaded history in place during background status refreshes.
    if (quiet && runs.value.length > 20 && status.value !== 'running') {
      const fresh = new Map(page.runs.map(run => [run.id, run]))
      runs.value = [...page.runs, ...runs.value.filter(run => !fresh.has(run.id))]
    } else { runs.value = page.runs; hasMore.value = page.hasMore }
    error.value = false
  } catch {
    if (current === generation && !controller.signal.aborted && !quiet) error.value = true
  } finally {
    if (current === generation) loading.value = false
  }
}
async function loadMore() {
  if (loadingMore.value || loading.value) return
  loadingMore.value = true
  const current = generation
  const controller = listRequest
  try {
    const page = await scheduleAPI.runs(taskId.value, status.value, runs.value.length, controller?.signal)
    if (current !== generation) return
    const seen = new Set(runs.value.map(run => run.id))
    runs.value.push(...page.runs.filter(run => !seen.has(run.id)))
    hasMore.value = page.hasMore
    error.value = false
  } catch { if (current === generation && !controller?.signal.aborted) error.value = true }
  finally { if (current === generation) loadingMore.value = false }
}
async function openDetail(run: ScheduledTaskRun, quiet = false) {
  detailRequest?.abort()
  const controller = new AbortController()
  detailRequest = controller
  if (!quiet) {
    detail.value = run
    detailVisible.value = true
    detailLoading.value = true
    detailError.value = false
  }
  try {
    const result = await scheduleAPI.run(run.id, controller.signal)
    if (!controller.signal.aborted && detailVisible.value) { detail.value = result; detailError.value = false }
  } catch {
    if (!controller.signal.aborted && detailVisible.value && !quiet) detailError.value = true
  } finally { if (!controller.signal.aborted) detailLoading.value = false }
}
function showTaskHistory(id: string) {
  view.value = 'history'
  taskId.value = id
  status.value = ''
}
function scheduleLabel(task: ScheduledTask) {
  if (task.scheduleKind === 'interval') return t('scheduleEveryMinutes', { count: task.intervalMinutes })
  if (task.scheduleKind === 'cron') return t('scheduleCronLabel', { expression: task.cronExpr })
  return t('scheduleOnceLabel', { time: date(task.runAt) })
}
function deliveryLabel(target?: string) {
  if (!target || target === 'local') return t('scheduleDeliveryLocal')
  if (target === 'origin') return t('scheduleDeliveryOrigin')
  if (target.includes(':')) return target
  return t('scheduleDeliveryDefault', { platform: target })
}
function setDeliveryChoice(choice: string) {
  deliveryOverride.value = choice
  Object.assign(draft, deliveryFields(choice, recentRoutes.value, draft.deliveryTarget))
}
async function loadDeliveryTargets() {
  deliveryRequest?.abort()
  const controller = new AbortController()
  deliveryRequest = controller
  deliveryLoadError.value = false
  try {
    const targets = await scheduleAPI.deliveryTargets(controller.signal)
    if (!controller.signal.aborted) platforms.value = targets
  } catch {
    if (!controller.signal.aborted) deliveryLoadError.value = true
  }
}
function localDateInput(value: Date) {
  return new Date(value.getTime() - value.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
function openCreate() {
  openTaskDialog()
}
function openTaskDialog(task?: ScheduledTask) {
  editingTask.value = task ?? null
  deliveryOverride.value = null
  Object.assign(draft, {
    name: task?.name ?? '', prompt: task?.prompt ?? '', kind: task?.scheduleKind ?? 'interval',
    runAt: localDateInput(task?.runAt ? new Date(task.runAt) : new Date(Date.now() + 3600000)),
    intervalMinutes: task?.intervalMinutes ?? 60, cronExpr: task?.cronExpr ?? '0 9 * * *',
    modelConfigId: task?.modelConfigId ?? '', thinkingLevel: normalizeThinkingLevel(task?.thinkingLevel ?? '') ?? 'off',
    workingDirectory: task ? task.workingDirectory ?? '' : props.initialWorkingDirectory ?? '',
    timezone: task?.timezone ?? '',
    deliveryTarget: task?.deliveryTarget || 'local', deliveryThreadId: task?.deliveryThreadId ?? '',
  })
  createVisible.value = true
  void loadDeliveryTargets()
}
async function saveTask() {
  if (creating.value || !taskForm.value?.reportValidity()) return
  creating.value = true
  try {
    const task = editingTask.value
    const fields = {
      name: draft.name.trim(), prompt: draft.prompt.trim(), workingDirectory: draft.workingDirectory.trim(),
      modelConfigId: draft.modelConfigId, thinkingLevel: thinkingLevel.value,
      deliveryTarget: draft.deliveryTarget.trim(), deliveryThreadId: draft.deliveryThreadId.trim(),
    }
    const schedule: CreateScheduledTaskInput['schedule'] = { kind: draft.kind }
    if (draft.kind === 'once') {
      schedule.runAt = task?.runAt && localDateInput(new Date(task.runAt)) === draft.runAt
        ? task.runAt : new Date(draft.runAt).toISOString()
    }
    if (draft.kind === 'interval') schedule.intervalMinutes = Number(draft.intervalMinutes)
    if (draft.kind === 'cron') schedule.cronExpr = draft.cronExpr.trim()
    if (task) {
      const input: Partial<CreateScheduledTaskInput> = { ...fields }
      if (schedule.kind !== task.scheduleKind || schedule.runAt !== task.runAt || schedule.intervalMinutes !== task.intervalMinutes || schedule.cronExpr !== task.cronExpr) {
        input.schedule = schedule
      }
      if (draft.timezone.trim() !== (task.timezone ?? '')) input.timezone = draft.timezone.trim()
      await scheduleAPI.update(task.id, input)
    } else {
      await scheduleAPI.create({ ...fields, schedule, timezone: draft.timezone.trim() })
      view.value = 'tasks'
    }
    createVisible.value = false
    await load(Boolean(task))
    toast.success(t(task ? 'scheduleTaskSaved' : 'scheduleCreated'))
  } catch (error) {
    const message = isAxiosError<{ error?: string }>(error) ? error.response?.data?.error : undefined
    toast.error(message || t(editingTask.value ? 'scheduleEditFailed' : 'scheduleCreateFailed'))
  }
  finally { creating.value = false }
}
async function taskAction(task: ScheduledTask, action: 'pause' | 'resume' | 'run') {
  if (taskActionId.value) return
  taskActionId.value = task.id
  try {
    await scheduleAPI.action(task.id, action)
    await load(true)
    toast.success(t(action === 'run' ? 'scheduleQueued' : 'scheduleTaskUpdated'))
  } catch { toast.error(t('scheduleActionFailed')) }
  finally { taskActionId.value = '' }
}
watch([taskId, status], () => { runs.value = []; hasMore.value = false; void load() })
watch(detailVisible, visible => { if (!visible) detailRequest?.abort() })
watch(createVisible, visible => { if (!visible) deliveryRequest?.abort() })
async function loadDefaultModel() {
  try {
    const settings = await settingAPI.get()
    scheduledTaskDefaultModel.value = settings.scheduledTaskDefaultModel || ''
  } catch {
    // Keep existing value if settings cannot be fetched.
  }
}
async function saveDefaultModel(modelId: string) {
  const previous = scheduledTaskDefaultModel.value
  scheduledTaskDefaultModel.value = modelId
  savingDefaultModel.value = true
  try {
    await settingAPI.update({ scheduledTaskDefaultModel: modelId })
    toast.success(t('scheduleDefaultModelSaved'))
  } catch {
    scheduledTaskDefaultModel.value = previous
    toast.error(t('scheduleDefaultModelSaveFailed'))
  } finally {
    savingDefaultModel.value = false
  }
}
onMounted(() => {
  void load()
  void loadDefaultModel()
  timer = setInterval(async () => {
    if (document.hidden || loading.value || loadingMore.value || polling) return
    polling = true
    try {
      const updates: Promise<void>[] = []
      if (waitingCount.value || runningCount.value || runs.value.some(run => run.status === 'running')) updates.push(load(true))
      if (detailVisible.value && !detailLoading.value && detail.value?.status === 'running') updates.push(openDetail(detail.value, true))
      await Promise.all(updates)
    } finally { polling = false }
  }, 5000)
})
onUnmounted(() => { generation++; listRequest?.abort(); detailRequest?.abort(); deliveryRequest?.abort(); clearInterval(timer) })
</script>

<template>
  <div class="schedule-tab">
    <header class="schedule-heading">
      <div>
        <div class="schedule-page-title"><span><CalendarClock :size="22" :stroke-width="1.75" aria-hidden="true" /></span><h2>{{ t('scheduleSettings') }}</h2></div>
        <p>{{ t('scheduleDescription') }}</p>
      </div>
      <div class="schedule-header-actions">
        <button type="button" class="schedule-button" :disabled="loading || loadingMore" :aria-label="t('scheduleRefresh')" @click="load()"><RefreshCw :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
        <button type="button" class="schedule-button schedule-new-task" @click="openCreate"><Plus :size="15" :stroke-width="1.75" aria-hidden="true" />{{ t('scheduleCreate') }}</button>
      </div>
    </header>

    <div class="schedule-summary">
      <div><span>{{ t('scheduleTotalTasks') }}</span><strong>{{ tasks.length }}</strong></div>
      <div><span>{{ t('scheduleWaitingTasks') }}</span><strong>{{ waitingCount }}</strong></div>
      <div><span>{{ t('scheduleRunningTasks') }}</span><strong class="schedule-accent">{{ runningCount }}</strong></div>
    </div>

    <div class="schedule-default-model">
      <div class="schedule-default-model-copy">
        <span class="schedule-default-model-label">{{ t('scheduleDefaultModelSetting') }}</span>
        <span class="schedule-default-model-hint">{{ t('scheduleDefaultModelHint') }}</span>
      </div>
      <AppSelect
        :model-value="scheduledTaskDefaultModel"
        :options="defaultModelOptions"
        size="md"
        :disabled="!props.modelOptions.length || savingDefaultModel"
        :aria-label="t('scheduleDefaultModelSetting')"
        class="schedule-default-model-select"
        @update:model-value="saveDefaultModel"
      />
    </div>

    <div class="schedule-view-tabs" role="group" :aria-label="t('scheduleViews')">
      <button type="button" :aria-pressed="view === 'tasks'" :class="{ active: view === 'tasks' }" @click="view = 'tasks'">{{ t('scheduleTaskList') }}<span>{{ tasks.length }}</span></button>
      <button type="button" :aria-pressed="view === 'history'" :class="{ active: view === 'history' }" @click="view = 'history'">{{ t('scheduleHistory') }}</button>
    </div>
    <section v-if="view === 'tasks'" class="schedule-task-grid" :aria-label="t('scheduleTaskList')">
      <div v-if="loading" class="schedule-empty"><LoadingSpinner /></div>
      <div v-else-if="error" class="schedule-error" role="alert"><span>{{ t('scheduleLoadFailed') }}</span><button type="button" @click="load()">{{ t('scheduleRetry') }}</button></div>
      <div v-else-if="!tasks.length" class="schedule-empty schedule-task-empty">
        <span class="schedule-empty-icon"><CalendarClock :size="28" :stroke-width="1.75" aria-hidden="true" /></span>
        <strong>{{ t('scheduleNoTasks') }}</strong><p>{{ t('scheduleTaskEmptyHint') }}</p>
        <button type="button" class="schedule-button schedule-new-task" @click="openCreate">{{ t('scheduleCreate') }}</button>
      </div>
      <article v-for="task in loading ? [] : tasks" :key="task.id" class="schedule-task-card">
        <div class="schedule-task-card-heading"><h3>{{ task.name }}</h3><span class="schedule-badge" :class="task.status === 'running' ? 'status-running' : ''">{{ t(`scheduleTaskStatus_${task.status}`) }}</span></div>
        <p class="schedule-task-prompt">{{ task.prompt }}</p>
        <div class="schedule-rule">
          <Clock :size="14" :stroke-width="1.75" aria-hidden="true" /><span>{{ scheduleLabel(task) }}</span>
          <span class="schedule-badge schedule-destination" v-tooltip.truncate="deliveryLabel(task.deliveryTarget)">{{ deliveryLabel(task.deliveryTarget) }}</span>
        </div>
        <dl class="schedule-task-timing"><div><dt>{{ t('scheduleNextRun') }}</dt><dd>{{ date(task.nextRunAt) }}</dd></div><div><dt>{{ t('scheduleCompletedRuns') }}</dt><dd>{{ task.completedRuns }}</dd></div></dl>
        <div class="schedule-task-actions">
          <button type="button" class="schedule-button schedule-primary" @click="showTaskHistory(task.id)">{{ t('scheduleViewHistory') }}</button>
          <div>
            <button type="button" class="schedule-button schedule-text-action" @click="openTaskDialog(task)">{{ t('editConfig') }}</button>
            <button v-if="task.status === 'scheduled' || task.status === 'paused'" type="button" class="schedule-button schedule-text-action" :disabled="!!taskActionId" @click="taskAction(task, task.status === 'paused' ? 'resume' : 'pause')">{{ t(task.status === 'paused' ? 'scheduleResume' : 'schedulePause') }}</button>
            <button type="button" class="schedule-button schedule-text-action" :disabled="task.status === 'running' || !!taskActionId" @click="taskAction(task, 'run')"><Play :size="14" :stroke-width="1.75" aria-hidden="true" />{{ t('scheduleRunNow') }}</button>
          </div>
        </div>
      </article>
    </section>
    <section v-else class="schedule-history" :aria-label="t('scheduleHistory')">
      <div class="schedule-toolbar">
        <h3>{{ t('scheduleHistory') }}</h3>
        <AppSelect v-model="taskId" :options="taskFilterOptions" size="xs" :aria-label="t('scheduleFilterTask')" class="schedule-toolbar-select" />
      </div>
      <div v-if="selectedTask" class="schedule-task-info">
        <strong>{{ selectedTask.name }}</strong>
        <span>{{ t('scheduleNextRun') }} · {{ date(selectedTask.nextRunAt) }}</span>
        <p>{{ selectedTask.prompt }}</p>
      </div>
      <div class="schedule-filters" role="group" :aria-label="t('scheduleFilterStatus')">
        <button v-for="item in statuses" :key="item" type="button" :aria-pressed="status === item" :class="{ active: status === item }" @click="status = item">
          <span class="control-label">{{ t(item ? `scheduleRunStatus_${item}` : 'scheduleAllRuns') }}</span>
        </button>
      </div>
      <div v-if="error" class="schedule-error" role="alert">
        <span>{{ t('scheduleLoadFailed') }}</span><button type="button" @click="load()">{{ t('scheduleRetry') }}</button>
      </div>
      <div v-if="loading" class="schedule-empty" role="status"><LoadingSpinner /><span>{{ t('scheduleLoading') }}</span></div>
      <div v-else-if="!runs.length && !error" class="schedule-empty">
        <span class="schedule-empty-icon"><Clock :size="26" :stroke-width="1.75" aria-hidden="true" /></span>
        <strong>{{ t('scheduleEmpty') }}</strong>
        <p>{{ t(tasks.length ? 'scheduleEmptyFilteredHint' : 'scheduleEmptyHint') }}</p>
      </div>
      <div v-else-if="!loading" class="schedule-run-list">
        <button v-for="run in runs" :key="run.id" type="button" class="schedule-run-row" @click="openDetail(run)">
          <span class="schedule-status-icon" :class="`status-${run.status}`"><component :is="statusIcons[run.status]" :size="18" :stroke-width="1.75" aria-hidden="true" /></span>
          <span class="schedule-run-content">
            <span class="schedule-run-title">
              <strong>{{ run.taskName }}</strong>
              <span class="schedule-badge" :class="`status-${run.status}`">{{ t(`scheduleRunStatus_${run.status}`) }}</span>
              <span v-if="run.deliveryStatus" class="schedule-badge" :class="{ 'status-ok': run.deliveryStatus === 'delivered', 'status-error': run.deliveryStatus === 'failed' }">{{ t(`scheduleDeliveryStatus_${run.deliveryStatus}`) }}</span>
            </span>
            <span class="schedule-preview">{{ preview(run) }}</span>
            <span v-if="run.deliveryError" class="schedule-preview schedule-delivery-error">{{ run.deliveryError }}</span>
            <span class="schedule-run-meta"><span>{{ date(run.startedAt) }}</span><span>·</span><span>{{ duration(run) }}</span></span>
          </span>
          <ChevronRight :size="16" :stroke-width="1.75" class="schedule-chevron" aria-hidden="true" />
        </button>
      </div>
      <button v-if="hasMore && !loading" type="button" class="schedule-more schedule-button" :disabled="loadingMore" @click="loadMore()">
        <LoadingSpinner v-if="loadingMore" size-class="w-3.5 h-3.5" />{{ t('scheduleLoadMore') }}
      </button>
    </section>

    <AppDialog v-model:visible="detailVisible" :title="t('scheduleRunDetail')" width="700px" hide-footer>
      <div v-if="detail" class="schedule-detail">
        <div class="schedule-detail-heading"><h3>{{ detail.taskName }}</h3><span class="schedule-badge" :class="`status-${detail.status}`">{{ t(`scheduleRunStatus_${detail.status}`) }}</span></div>
        <dl class="schedule-detail-meta">
          <div><dt>{{ t('scheduleStartedAt') }}</dt><dd>{{ date(detail.startedAt) }}</dd></div>
          <div><dt>{{ t('scheduleFinishedAt') }}</dt><dd>{{ date(detail.finishedAt) }}</dd></div>
          <div><dt>{{ t('scheduleDuration') }}</dt><dd>{{ duration(detail) }}</dd></div>
        </dl>
        <div v-if="detailLoading" class="schedule-empty" role="status"><LoadingSpinner /></div>
        <div v-else-if="detailError" class="schedule-error" role="alert"><span>{{ t('scheduleDetailFailed') }}</span><button type="button" @click="openDetail(detail)">{{ t('scheduleRetry') }}</button></div>
        <template v-else>
          <div v-if="detail.error || detail.status === 'interrupted'" class="schedule-failure"><h4>{{ t('scheduleErrorDetail') }}</h4><p>{{ detail.status === 'interrupted' ? t('scheduleInterruptedHint') : detail.error }}</p></div>
          <section v-if="detail.deliveryStatus" class="schedule-delivery-detail">
            <h4>{{ t('scheduleDeliveryResult') }}</h4>
            <span class="schedule-badge" :class="{ 'status-ok': detail.deliveryStatus === 'delivered', 'status-error': detail.deliveryStatus === 'failed' }">{{ t(`scheduleDeliveryStatus_${detail.deliveryStatus}`) }}</span>
            <span v-if="detail.deliveryResolvedTarget">{{ detail.deliveryResolvedTarget }}</span>
            <p v-if="detail.deliveryError" class="schedule-delivery-error">{{ detail.deliveryError }}</p>
          </section>
          <section class="schedule-output"><h4>{{ t('scheduleOutput') }}</h4><div v-if="detail.answer" class="bubble-markdown" v-html="renderMarkdown(detail.answer)" /><p v-else>{{ t(detail.status === 'running' ? 'scheduleRunningHint' : 'scheduleNoOutput') }}</p></section>
          <TaskRunTimeline v-if="detail.sessionId" :run-id="detail.id" :run-status="detail.status" />
        </template>
      </div>
    </AppDialog>
    <AppDialog v-model:visible="createVisible" :title="t(editingTask ? 'scheduleEditTask' : 'scheduleCreate')" :confirm-text="t(editingTask ? 'save' : 'scheduleCreate')" :confirm-loading="creating" width="540px" @confirm="saveTask">
      <form ref="taskForm" class="schedule-create-form" @submit.prevent="saveTask">
        <label>{{ t('scheduleTaskName') }}<AppTextInput v-model="draft.name" required maxlength="128" :placeholder="t('scheduleTaskNamePlaceholder')" autofocus /></label>
        <label>{{ t('scheduleInstructions') }}<textarea v-model="draft.prompt" required maxlength="20000" rows="4" :placeholder="t('scheduleInstructionsPlaceholder')" /></label>
        <label>{{ t('scheduleRule') }}<AppSelect :model-value="draft.kind" :options="scheduleKindOptions" :aria-label="t('scheduleRule')" class="schedule-form-select" @update:model-value="draft.kind = $event as ScheduledTask['scheduleKind']" /></label>
        <label v-if="draft.kind === 'once'">{{ t('scheduleRunAt') }}<input v-model="draft.runAt" required type="datetime-local" /></label>
        <label v-else-if="draft.kind === 'interval'">{{ t('scheduleIntervalMinutes') }}<input v-model.number="draft.intervalMinutes" required type="number" min="1" max="525600" /></label>
        <template v-else>
          <label>{{ t('scheduleCronExpression') }}<AppTextInput v-model="draft.cronExpr" required placeholder="0 9 * * *" /><span>{{ t('scheduleCronHint') }}</span></label>
          <label>{{ t('scheduleTimezone') }}<AppTextInput v-model="draft.timezone" placeholder="Local" /></label>
        </template>
        <label>{{ t('scheduleTaskModel') }}<AppSelect v-model="draft.modelConfigId" :options="createModelOptions" :aria-label="t('scheduleTaskModel')" class="schedule-form-select" /></label>
        <label>{{ t('thinkingStrength') }}
          <AppSelect v-if="thinkingOptions.length" :model-value="thinkingLevel" :options="thinkingOptions" :aria-label="t('thinkingStrength')" class="schedule-form-select" @update:model-value="draft.thinkingLevel = $event as ThinkingLevel" />
          <span v-else>{{ thinkingStatus }}</span>
        </label>
        <label>{{ t('scheduleWorkingDirectory') }}<AppTextInput v-model="draft.workingDirectory" :placeholder="t('scheduleWorkingDirectoryPlaceholder')" /></label>
        <label>{{ t('scheduleDeliveryTarget') }}
          <AppSelect :model-value="selectedDelivery" :options="deliveryOptions" :aria-label="t('scheduleDeliveryTarget')" class="schedule-form-select" @update:model-value="setDeliveryChoice" />
        </label>
        <p v-if="deliveryLoadError" class="schedule-delivery-load"><span role="status">{{ t('scheduleDeliveryLoadFailed') }}</span> <button type="button" @click="loadDeliveryTargets">{{ t('scheduleRetry') }}</button></p>
        <label v-if="selectedDelivery === 'custom'">{{ t('scheduleDeliveryCustomTarget') }}<AppTextInput v-model="draft.deliveryTarget" required maxlength="256" placeholder="telegram:-1001234567" /></label>
        <label v-if="selectedDelivery !== 'local'">{{ t('scheduleDeliveryThread') }}<AppTextInput v-model="draft.deliveryThreadId" maxlength="128" /></label>
        <p v-if="selectedPlatform && selectedPlatform.status.state !== 'connected'">{{ t('scheduleDeliveryDisconnected') }}</p>
        <p v-if="selectedPlatform && selectedPlatform.proactivePushMode !== 'native'">{{ t(`scheduleDeliveryMode_${selectedPlatform.proactivePushMode}`) }}</p>
        <button type="submit" hidden />
      </form>
    </AppDialog>
  </div>
</template>

<style scoped>
.schedule-tab, .schedule-detail, .schedule-create-form {
  --schedule-danger: var(--color-danger);
  --schedule-muted: var(--text-muted);
}
:global(.dark .schedule-tab), :global(.dark .schedule-detail), :global(.dark .schedule-create-form) {
  --schedule-danger: var(--color-danger);
  --schedule-muted: var(--text-muted);
}
:global(.dark .status-running) {
  color: var(--sb-brand-soft);
}
.schedule-tab {
  width: 100%;
  max-width: 1100px;
  padding: 30px 32px 48px;
  margin: 0 auto;
  color: var(--text-primary);
  display: flex;
  flex-direction: column;
  gap: 20px;
  min-width: 0;
}
.schedule-heading, .schedule-toolbar, .schedule-detail-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
h2 {
  margin: 0;
  font-size: 18px;
  font-weight: 650;
}
h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
}
.schedule-heading p {
  color: var(--schedule-muted);
  font-size: 12px;
  line-height: 1.7;
  margin: 6px 0 0;
}
.schedule-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 7px 11px;
  border: 1px solid var(--input-border);
  border-radius: 9px;
  background: var(--input-bg);
  color: var(--text-secondary);
  font-size: 12px;
  white-space: nowrap;
  cursor: pointer;
  transition: background 150ms, border-color 150ms;
}
.schedule-button:hover:not(:disabled) {
  background: var(--bg-hover);
  border-color: var(--border-strong);
  color: var(--text-primary);
}
button:disabled {
  opacity: .5;
  cursor: wait;
}
button:focus-visible, select:focus-visible {
  outline: 2px solid var(--sb-brand);
  outline-offset: 2px;
}
.schedule-summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  background: var(--bg-subtle);
}
.schedule-summary > div {
  padding: 15px 18px;
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.schedule-summary > div + div {
  border-left: 1px solid var(--card-border);
}
.schedule-summary span {
  font-size: 12px;
  color: var(--schedule-muted);
}
.schedule-summary strong {
  font-size: 24px;
  font-weight: 600;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
}
.schedule-accent {
  color: var(--sb-brand);
}
.schedule-default-model {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  padding: 14px 18px;
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  background: var(--bg-subtle);
}
.schedule-default-model-copy {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}
.schedule-default-model-label {
  font-size: 13px;
  font-weight: 550;
  color: var(--text-primary);
}
.schedule-default-model-hint {
  font-size: 12px;
  color: var(--schedule-muted);
}
.schedule-default-model-select {
  flex: none;
  min-width: 0;
  max-width: min(280px, 55%);
}
.schedule-default-model-select :deep(.select-trigger) {
  justify-content: space-between;
}
.schedule-default-model-select :deep(.select-trigger > span) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.schedule-history {
  min-width: 0;
}
.schedule-toolbar {
  margin-bottom: 14px;
}
.schedule-toolbar-select {
  max-width: 60%;
  min-width: 0;
}
.schedule-toolbar-select :deep(.select-trigger) {
  max-width: 100%;
}
.schedule-toolbar-select :deep(.select-trigger > span) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.schedule-task-info {
  padding: 12px;
  border-radius: 8px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
  font-size: 12px;
  margin-bottom: 12px;
  overflow-wrap: anywhere;
}
.schedule-task-info strong {
  display: block;
  margin-bottom: 5px;
}
.schedule-task-info span, .schedule-task-info p {
  color: var(--schedule-muted);
}
.schedule-task-info p {
  margin: 7px 0 0;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.schedule-filters {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin-bottom: 12px;
}
.schedule-filters button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 5px 10px;
  border: 1px solid transparent;
  border-radius: 7px;
  color: var(--schedule-muted);
  font-size: 12px;
  cursor: pointer;
  transition: background 150ms;
}
.schedule-filters button:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.schedule-filters button.active {
  color: var(--sb-brand);
  background: var(--primary-alpha-10);
  border-color: var(--primary-alpha-18);
}
.schedule-run-list {
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  overflow: hidden;
}
.schedule-run-row {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 14px 15px;
  width: 100%;
  min-width: 0;
  text-align: left;
  cursor: pointer;
  background: var(--bg-main);
  transition: background 150ms;
}
.schedule-run-row + .schedule-run-row {
  border-top: 1px solid var(--border-subtle);
}
.schedule-run-row:hover {
  background: var(--bg-hover);
}
.schedule-status-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border-radius: 8px;
  flex-shrink: 0;
  background: var(--bg-subtle);
}
.schedule-run-content {
  flex: 1;
  min-width: 0;
}
.schedule-run-title {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-wrap: wrap;
}
.schedule-run-title strong {
  font-size: 13px;
  font-weight: 550;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.schedule-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  padding: 2px 6px;
  border-radius: 5px;
  font-size: 10px;
  font-weight: 500;
  background: var(--bg-subtle);
  white-space: nowrap;
}
.status-running {
  color: var(--sb-brand);
}
.status-ok {
  color: #15803d;
}
.status-error {
  color: #b91c1c;
}
.status-interrupted {
  color: var(--schedule-muted);
}
:global(.dark .status-ok) {
  color: #4ade80;
}
:global(.dark .status-error) {
  color: #f87171;
}
.schedule-preview {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  font-size: 12px;
  line-height: 1.65;
  color: var(--text-secondary);
  margin-top: 6px;
  overflow-wrap: anywhere;
  white-space: pre-line;
}
.schedule-run-meta {
  display: flex;
  gap: 7px;
  flex-wrap: wrap;
  font-size: 11px;
  color: var(--schedule-muted);
  margin-top: 7px;
}
.schedule-chevron {
  flex-shrink: 0;
  color: var(--schedule-muted);
  margin-top: 7px;
}
.schedule-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
  text-align: center;
  padding: 38px 16px;
  color: var(--schedule-muted);
  font-size: 12px;
}
.schedule-empty strong {
  font-size: 14px;
  color: var(--text-secondary);
}
.schedule-empty p {
  max-width: 320px;
  line-height: 1.8;
  margin: 0;
}
.schedule-empty-icon {
  display: flex;
  padding: 14px;
  border-radius: 14px;
  border: 1px solid var(--icon-tile-border);
  background: var(--icon-tile-bg);
  box-shadow: var(--icon-tile-shadow);
  color: var(--icon-tile-color);
}
.schedule-more {
  width: 100%;
  margin-top: 12px;
}
.schedule-error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 12px;
  margin: 8px 0;
  border-radius: 9px;
  border: 1px solid var(--card-border);
  color: var(--schedule-danger);
  font-size: 12px;
}
.schedule-error button {
  cursor: pointer;
  white-space: nowrap;
  text-decoration: underline;
}
.schedule-detail {
  min-width: 0;
  color: var(--text-primary);
}
.schedule-detail-heading h3 {
  font-size: 16px;
  overflow-wrap: anywhere;
}
.schedule-detail-meta {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 16px;
  padding: 16px 0;
  margin: 16px 0;
  border-top: 1px solid var(--card-border);
  border-bottom: 1px solid var(--card-border);
  font-size: 12px;
}
dt {
  color: var(--schedule-muted);
  margin-bottom: 7px;
}
dd {
  margin: 0;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
}
.schedule-failure {
  padding: 14px;
  border: 1px solid var(--card-border);
  border-left: 3px solid var(--color-danger);
  border-radius: 8px;
  margin-bottom: 18px;
  background: var(--bg-subtle);
}
h4 {
  font-size: 12px;
  font-weight: 600;
  margin: 0 0 10px;
}
.schedule-failure p {
  margin: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  color: var(--schedule-danger);
  font-size: 12px;
  line-height: 1.7;
}
.schedule-delivery-detail {
  margin-bottom: 18px;
  padding: 12px;
  border: 1px solid var(--card-border);
  border-radius: 8px;
  font-size: 12px;
  overflow-wrap: anywhere;
}
.schedule-delivery-detail > span + span { margin-inline-start: 8px; }
.schedule-delivery-error { color: var(--schedule-danger); overflow-wrap: anywhere; }
.schedule-delivery-detail p { margin: 8px 0 0; }
.schedule-output {
  font-size: 13px;
  line-height: 1.8;
  min-width: 0;
}
.schedule-output > p {
  color: var(--schedule-muted);
}
.schedule-output h4 {
  color: var(--schedule-muted);
}
.schedule-primary {
  color: var(--sb-brand);
  border-color: var(--primary-alpha-20);
  background: var(--primary-alpha-10);
}
@media (max-width: 480px) {

  .schedule-heading {
    align-items: flex-start;
  }
  .schedule-summary > div {
    padding: 12px 10px;
  }
  .schedule-summary span {
    font-size: 11px;
  }
  .schedule-run-row {
    padding: 12px;
    gap: 8px;
  }
  .schedule-status-icon {
    width: 26px;
    height: 26px;
  }
  .schedule-detail-meta {
    grid-template-columns: 1fr;
    gap: 12px;
  }
  .schedule-detail-meta > div {
    display: flex;
    justify-content: space-between;
    gap: 12px;
  }
  dt {
    margin: 0;
  }
}

.schedule-page-title { display: flex; align-items: center; gap: 12px; }
.schedule-page-title > span { display: flex; align-items: center; justify-content: center; width: 40px; height: 40px; border-radius: 10px; background: var(--icon-tile-bg); border: 1px solid var(--icon-tile-border); box-shadow: var(--icon-tile-shadow); color: var(--icon-tile-color); }
.schedule-page-title h2 { font-size: 22px; }
.schedule-header-actions { display: flex; gap: 8px; }
.schedule-heading p { margin-left: 52px; }
.schedule-new-task { background: var(--color-primary); border-color: var(--color-primary); color: white; padding: 8px 13px; }
.schedule-new-task:hover:not(:disabled) { background: var(--color-primary-hover); border-color: var(--color-primary-hover); color: white; }
.schedule-view-tabs { display: flex; gap: 24px; border-bottom: 1px solid var(--border-subtle); }
.schedule-view-tabs button { display: flex; align-items: center; gap: 8px; padding: 5px 0 12px; font-size: 13px; font-weight: 550; cursor: pointer; color: var(--schedule-muted); border-bottom: 2px solid transparent; }
.schedule-view-tabs button.active { color: var(--sb-brand); border-color: var(--sb-brand); }
.schedule-view-tabs span { font-size: 10px; padding: 1px 6px; border-radius: 5px; background: var(--bg-subtle); }
.schedule-task-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
.schedule-task-grid > .schedule-empty, .schedule-task-grid > .schedule-error { grid-column: 1 / -1; }
.schedule-task-card { display: flex; flex-direction: column; padding: 20px; border: 1px solid var(--card-border); border-radius: 14px; background: var(--card-bg); min-width: 0; }
.schedule-task-card-heading { display: flex; align-items: flex-start; justify-content: space-between; gap: 10px; }
.schedule-task-card h3 { line-height: 1.6; overflow-wrap: anywhere; }
.schedule-task-prompt { font-size: 12px; color: var(--text-secondary); line-height: 1.8; margin: 10px 0 18px; display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; }
.schedule-rule { display: flex; align-items: center; flex-wrap: wrap; gap: 7px; font-size: 12px; color: var(--schedule-muted); margin-top: auto; overflow-wrap: anywhere; }
.schedule-destination { display: inline-block; max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
.schedule-delivery-load button { color: var(--sb-brand); cursor: pointer; text-decoration: underline; }
.schedule-rule > svg { flex-shrink: 0; }
.schedule-task-timing { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 12px; padding: 15px 0; margin: 0; font-size: 11px; }
.schedule-task-timing dd { color: var(--text-secondary); font-size: 12px; }
.schedule-task-actions { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; border-top: 1px solid var(--card-border); padding-top: 13px; }
.schedule-task-actions > div { display: flex; gap: 4px; }
.schedule-text-action { border-color: transparent; background: transparent; padding-inline: 7px; }
.schedule-task-empty { padding: 70px 15px; }
.schedule-create-form { display: flex; flex-direction: column; gap: 16px; color-scheme: light; }
:global(.dark .schedule-create-form) { color-scheme: dark; }
.schedule-create-form label { display: flex; flex-direction: column; gap: 8px; color: var(--text-secondary); font-size: 12px; font-weight: 550; }
.schedule-create-form input, .schedule-create-form textarea { width: 100%; padding: 9px 11px; border: 1px solid var(--input-border); border-radius: 9px; background: var(--input-bg); color: var(--text-primary); font-size: 13px; font-weight: 400; }
.schedule-form-select { display: block; width: 100%; }
.schedule-form-select :deep(.select-trigger) { width: 100%; justify-content: space-between; min-height: 40px; padding: 8px 12px; border-radius: 9px; font-weight: 400; color: var(--text-primary); }
.schedule-create-form textarea { min-height: 100px; resize: vertical; }
.schedule-create-form input:focus-visible, .schedule-create-form textarea:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: 2px; }
.schedule-create-form p, .schedule-create-form label > span { color: var(--schedule-muted); font-size: 11px; line-height: 1.7; margin: 0; font-weight: 400; }
@media (max-width: 1050px) { .schedule-task-grid { grid-template-columns: 1fr; } }
@media (max-width: 600px) {
  .schedule-tab { padding: 22px 16px 32px; }
  .schedule-heading { flex-wrap: wrap; gap: 18px; }
  .schedule-heading p { margin-left: 0; margin-top: 10px; }
  .schedule-page-title h2 { font-size: 20px; }
  .schedule-page-title > span { width: 36px; height: 36px; border-radius: 10px; }
  .schedule-header-actions { margin-left: auto; }
  .schedule-task-card { padding: 16px; }
}
</style>
