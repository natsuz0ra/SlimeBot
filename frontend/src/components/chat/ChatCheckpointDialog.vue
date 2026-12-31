<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { isAxiosError } from 'axios'
import { mdiAlertCircleOutline, mdiHistory, mdiRefresh, mdiRestore, mdiUndoVariant } from '@mdi/js'
import { checkpointAPI, type Checkpoint, type CheckpointDetail, type CheckpointDiff, type CheckpointRollbackMode, type SessionFileChange } from '@/api/checkpoints'
import AppDialog from '@/components/ui/AppDialog.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import { useSlidingIndicator } from '@/composables/useSlidingIndicator'
import CheckpointDiffView from './CheckpointDiff.vue'

const props = defineProps<{
  visible: boolean
  sessionId: string
  workingDirectory: string
  turnRunning: boolean
  workspaceRunning: boolean
}>()
const emit = defineEmits<{ close: []; restored: [] }>()

const { t, locale } = useI18n()
const dateFormatter = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }))
const checkpoints = ref<Checkpoint[]>([])
const viewMode = ref<'session' | 'history'>('session')
const modeTabsRef = ref<HTMLElement>()
const sessionFiles = ref<SessionFileChange[]>([])
const {
  indicatorStyle: modeIndicatorStyle,
  indicatorAnimated: modeIndicatorAnimated,
} = useSlidingIndicator(modeTabsRef, [viewMode, locale, () => sessionFiles.value.length, () => checkpoints.value.length])
const sessionSelectedPath = ref('')
const sessionDiff = ref<CheckpointDiff>()
const sessionLoading = ref(false)
const sessionDiffLoading = ref(false)
const sessionError = ref('')
const sessionDiffError = ref('')
const selectedId = ref('')
const detail = ref<CheckpointDetail>()
const selectedPath = ref('')
const diff = ref<CheckpointDiff>()
const listLoading = ref(false)
const detailLoading = ref(false)
const diffLoading = ref(false)
const listError = ref('')
const detailError = ref('')
const diffError = ref('')
const rollbackError = ref('')
const rollbackDone = ref(false)
const rollingBack = ref(false)
const confirmation = ref<{
  id?: string
  mode: CheckpointRollbackMode | 'session_file'
  latestId?: string
  filePath?: string
}>()
const undoButton = ref<HTMLButtonElement>()
const restoreButton = ref<HTMLButtonElement>()
const refreshButton = ref<HTMLButtonElement>()
const cancelButton = ref<HTMLButtonElement>()

let listRequest: AbortController | undefined
let sessionListRequest: AbortController | undefined
let sessionDiffRequest: AbortController | undefined
let detailRequest: AbortController | undefined
let diffRequest: AbortController | undefined
let pollTimer: number | undefined
let viewGeneration = 0

const selectedIndex = computed(() => checkpoints.value.findIndex(({ id }) => id === selectedId.value))
const selected = computed(() => checkpoints.value[selectedIndex.value])
const newerCheckpoints = computed(() => selectedIndex.value > 0 ? checkpoints.value.slice(0, selectedIndex.value) : [])
const restoreGap = computed(() => newerCheckpoints.value.some(({ unavailable }) => unavailable))
const canRestoreChanges = computed(() => newerCheckpoints.value.some(({ fileCount }) => fileCount > 0))
const actionsReady = computed(() => !!selected.value && !selected.value.unavailable && !props.workspaceRunning && !listLoading.value && !listError.value && !rollingBack.value)
const canUndo = computed(() => actionsReady.value && (selected.value?.fileCount ?? 0) > 0)
const canRestore = computed(() => actionsReady.value && !restoreGap.value && canRestoreChanges.value)
const isUndo = computed(() => confirmation.value?.mode === 'undo')
const isSessionFileRevert = computed(() => confirmation.value?.mode === 'session_file')
const undoLabel = computed(() => t(selected.value?.kind === 'turn' ? 'checkpoints.undo' : 'checkpoints.undoOperation'))
const confirmationChanged = computed(() => {
  const target = confirmation.value
  if (!target || target.mode === 'session_file') return false
  return target.id !== selectedId.value || (target.mode === 'restore' && target.latestId !== checkpoints.value[0]?.id)
})
const canConfirm = computed(() => {
  if (!confirmation.value || props.workspaceRunning || rollingBack.value) return false
  if (isSessionFileRevert.value) return Boolean(confirmation.value.filePath)
  return !confirmationChanged.value && (isUndo.value ? canUndo.value : canRestore.value)
})
const limitedConfirmation = computed(() => !isSessionFileRevert.value && (selected.value?.limited || (!isUndo.value && newerCheckpoints.value.some(({ limited }) => limited))))
const checkpointIcons = { turn: mdiHistory, undo: mdiUndoVariant, restore: mdiRestore }
const fileMarks = { added: '+', modified: '±', deleted: '−' }

async function loadSessionFileDiff(path: string) {
  sessionDiffRequest?.abort()
  sessionDiff.value = undefined
  sessionDiffError.value = ''
  sessionSelectedPath.value = path
  const request = new AbortController()
  sessionDiffRequest = request
  sessionDiffLoading.value = true
  try {
    const result = await checkpointAPI.sessionFileDiff(props.sessionId, path, request.signal)
    if (!request.signal.aborted) sessionDiff.value = result
  } catch (error) {
    if (!request.signal.aborted) sessionDiffError.value = requestError(error, 'checkpoints.diffError')
  } finally {
    if (!request.signal.aborted) sessionDiffLoading.value = false
  }
}

async function refreshSessionSummary(showLoading = true) {
  if (!props.visible) return
  sessionListRequest?.abort()
  const request = new AbortController()
  sessionListRequest = request
  if (showLoading) {
    sessionLoading.value = true
    sessionError.value = ''
  }
  try {
    const result = await checkpointAPI.sessionSummary(props.sessionId, request.signal)
    if (request.signal.aborted) return
    sessionFiles.value = result.files ?? []
    sessionError.value = ''
    const nextPath = sessionFiles.value.some(f => f.path === sessionSelectedPath.value)
      ? sessionSelectedPath.value
      : (sessionFiles.value[0]?.path ?? '')
    if (nextPath) void loadSessionFileDiff(nextPath)
    else {
      sessionSelectedPath.value = ''
      sessionDiff.value = undefined
    }
  } catch (error) {
    if (!request.signal.aborted && (showLoading || !sessionFiles.value.length)) {
      sessionError.value = requestError(error, 'checkpoints.listError')
    }
  } finally {
    if (!request.signal.aborted) {
      sessionLoading.value = false
      sessionListRequest = undefined
    }
  }
}

function displayDate(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : dateFormatter.value.format(date)
}

function requestError(error: unknown, fallback: string) {
  const message = isAxiosError<{ error?: string }>(error) ? error.response?.data?.error : undefined
  return typeof message === 'string' && message.trim() ? message : t(fallback)
}

async function loadDiff(path: string) {
  diffRequest?.abort()
  diff.value = undefined
  diffError.value = ''
  selectedPath.value = path
  const checkpointId = selectedId.value
  const request = new AbortController()
  diffRequest = request
  diffLoading.value = true
  try {
    const result = await checkpointAPI.diff(props.sessionId, checkpointId, path, request.signal)
    if (!request.signal.aborted) diff.value = result
  } catch (error) {
    if (!request.signal.aborted) diffError.value = requestError(error, 'checkpoints.diffError')
  } finally {
    if (!request.signal.aborted) diffLoading.value = false
  }
}

async function selectCheckpoint(checkpoint?: Checkpoint) {
  detailRequest?.abort()
  diffRequest?.abort()
  selectedId.value = checkpoint?.id ?? ''
  detail.value = undefined
  detailError.value = ''
  detailLoading.value = false
  selectedPath.value = ''
  diff.value = undefined
  diffError.value = ''
  diffLoading.value = false
  if (!checkpoint || checkpoint.unavailable) return

  const request = new AbortController()
  detailRequest = request
  detailLoading.value = true
  try {
    const result = await checkpointAPI.detail(props.sessionId, checkpoint.id, request.signal)
    if (request.signal.aborted) return
    detail.value = result
    if (result.files?.length) void loadDiff(result.files[0]!.path)
  } catch (error) {
    if (!request.signal.aborted) detailError.value = requestError(error, 'checkpoints.detailError')
  } finally {
    if (!request.signal.aborted) detailLoading.value = false
  }
}

async function refreshHistory(showLoading = true, recovery?: { id: string; mode: CheckpointRollbackMode; previousLatest?: string }) {
  if (!props.visible) return
  if (!showLoading && listRequest) return
  listRequest?.abort()
  const request = new AbortController()
  listRequest = request
  listLoading.value = showLoading
  if (showLoading) listError.value = ''
  try {
    const result = await checkpointAPI.list(props.sessionId, request.signal) ?? []
    if (request.signal.aborted) return
    const previous = selected.value
    checkpoints.value = result
    listError.value = ''
    const latest = result[0]
    const completed = recovery && latest && latest.id !== recovery.previousLatest && latest.sourceId === recovery.id && latest.kind === recovery.mode
    const next = completed ? latest : selected.value ?? latest
    if (next?.id !== previous?.id || next?.unavailable !== previous?.unavailable) void selectCheckpoint(next)
  } catch (error) {
    if (!request.signal.aborted && (showLoading || !checkpoints.value.length)) {
      listError.value = requestError(error, 'checkpoints.listError')
    }
  } finally {
    if (!request.signal.aborted) {
      listLoading.value = false
      listRequest = undefined
    }
  }
}

async function openConfirmation(mode: CheckpointRollbackMode, filePath?: string) {
  if (!selected.value || !(mode === 'undo' ? canUndo.value : canRestore.value)) return
  rollbackError.value = ''
  confirmation.value = { id: selected.value.id, mode, latestId: checkpoints.value[0]?.id, filePath }
  await nextTick()
  cancelButton.value?.focus()
}

async function openSessionFileRevertConfirmation(filePath: string) {
  if (!filePath || props.workspaceRunning || rollingBack.value) return
  rollbackError.value = ''
  confirmation.value = { mode: 'session_file', filePath }
  await nextTick()
  cancelButton.value?.focus()
}

async function closeConfirmation() {
  if (rollingBack.value) return
  const mode = confirmation.value?.mode
  confirmation.value = undefined
  await nextTick()
  const button = mode === 'undo' ? undoButton.value : mode === 'restore' ? restoreButton.value : refreshButton.value
  if (button && !button.disabled) button.focus()
  else refreshButton.value?.focus()
}

async function rollback() {
  const target = confirmation.value
  if (!target || !canConfirm.value) return
  const generation = viewGeneration
  const previousLatest = checkpoints.value[0]?.id
  rollbackError.value = ''
  rollbackDone.value = false
  rollingBack.value = true
  try {
    if (target.mode === 'session_file' && target.filePath) {
      await checkpointAPI.rollbackSessionFile(props.sessionId, target.filePath)
    } else if (target.id && (target.mode === 'undo' || target.mode === 'restore')) {
      await checkpointAPI.rollback(props.sessionId, target.id, target.mode, target.filePath ? [target.filePath] : undefined)
    }
    emit('restored')
    if (generation !== viewGeneration) return
    rollbackDone.value = true
    confirmation.value = undefined
    void refreshHistory(true, target.id && target.mode !== 'session_file' ? { id: target.id, mode: target.mode, previousLatest } : undefined)
    void refreshSessionSummary(true)
    await nextTick()
    refreshButton.value?.focus()
  } catch (error) {
    if (generation !== viewGeneration) return
    const conflict = isAxiosError(error) && error.response?.status === 409
    rollbackError.value = requestError(error, conflict ? 'checkpoints.rollbackConflict' : 'checkpoints.rollbackError')
    if (conflict) {
      void refreshHistory()
      void refreshSessionSummary()
    }
  } finally {
    if (generation === viewGeneration) rollingBack.value = false
  }
}

function clearRequests() {
  viewGeneration++
  listRequest?.abort()
  listRequest = undefined
  sessionListRequest?.abort()
  sessionListRequest = undefined
  sessionDiffRequest?.abort()
  sessionDiffRequest = undefined
  detailRequest?.abort()
  diffRequest?.abort()
  window.clearInterval(pollTimer)
}

watch(() => props.visible, (visible) => {
  clearRequests()
  checkpoints.value = []
  sessionFiles.value = []
  sessionSelectedPath.value = ''
  sessionDiff.value = undefined
  sessionError.value = ''
  sessionDiffError.value = ''
  void selectCheckpoint()
  listError.value = ''
  listLoading.value = false
  rollbackError.value = ''
  rollbackDone.value = false
  rollingBack.value = false
  confirmation.value = undefined
  if (!visible) return
  void refreshHistory()
  void refreshSessionSummary()
  pollTimer = window.setInterval(() => {
    if (!rollingBack.value) {
      void refreshHistory(false)
      void refreshSessionSummary(false)
    }
  }, 5000)
}, { immediate: true })

watch([() => props.turnRunning, () => props.workspaceRunning], ([turn, workspace], [previousTurn, previousWorkspace]) => {
  if ((previousTurn && !turn) || (previousWorkspace && !workspace)) {
    void refreshHistory(false)
    void refreshSessionSummary(false)
  }
})

onUnmounted(clearRequests)

function onClose() {
  if (rollingBack.value) return
  if (confirmation.value) void closeConfirmation()
  else emit('close')
}
</script>

<template>
  <AppDialog
    :visible="visible"
    :title="confirmation ? t(isSessionFileRevert || confirmation.filePath ? 'checkpoints.confirmRevertFile' : (isUndo ? 'checkpoints.confirmUndo' : 'checkpoints.confirmRestore')) : t('checkpoints.title')"
    width="880px"
    hide-footer
    :show-close="!rollingBack"
    :close-on-mask="!confirmation"
    :close-on-esc="!rollingBack"
    @cancel="onClose"
  >
    <section v-if="confirmation" class="rollback-confirmation" :aria-busy="rollingBack">
      <div class="confirm-content">
        <span class="confirm-icon"><MdiIcon :path="mdiAlertCircleOutline" :size="22" /></span>
        <div class="min-w-0 space-y-2">
          <p class="confirm-description">
            {{ isSessionFileRevert
              ? t('checkpoints.revertFileHint', { path: confirmation.filePath })
              : confirmation.filePath
                ? t('checkpoints.undoFileHint', { path: confirmation.filePath })
                : t(isUndo ? 'checkpoints.undoHint' : 'checkpoints.restoreHint') }}
          </p>
          <p v-if="!isSessionFileRevert && selected && !confirmationChanged" class="text-xs">
            {{ t(`checkpoints.kind.${selected.kind}`) }}
            <time class="ml-1" :datetime="selected.createdAt">{{ displayDate(selected.createdAt) }}</time>
          </p>
          <code class="checkpoint-path block" v-tooltip.truncate="workingDirectory">{{ workingDirectory }}</code>
          <p>{{ t('checkpoints.recoveryHint') }}</p>
          <p v-if="limitedConfirmation" class="checkpoint-warning">{{ t('checkpoints.limitedHint') }}</p>
        </div>
      </div>
      <p v-if="confirmationChanged || workspaceRunning" class="checkpoint-warning mt-3" role="status">
        {{ t(confirmationChanged ? 'checkpoints.historyChanged' : 'checkpoints.running') }}
      </p>
      <p v-if="rollbackError || listError" class="checkpoint-error mt-3" role="alert">{{ rollbackError || listError }}</p>
      <p v-if="rollingBack" class="mt-3" role="status">{{ t('checkpoints.rollbackWorking') }}</p>
      <div class="rollback-actions">
        <button ref="cancelButton" type="button" class="checkpoint-button" :disabled="rollingBack" @click="closeConfirmation">{{ t('cancel') }}</button>
        <button type="button" class="checkpoint-button button-danger" :disabled="!canConfirm" @click="rollback">
          <LoadingSpinner v-if="rollingBack" size-class="size-3.5" tone="current" aria-hidden="true" />
          {{ isSessionFileRevert ? t('checkpoints.revertFile') : confirmation.filePath ? t('checkpoints.undoFile') : (isUndo ? undoLabel : t('checkpoints.restore')) }}
        </button>
      </div>
    </section>

    <section v-else class="checkpoint-browser">
      <div class="checkpoint-toolbar">
        <div ref="modeTabsRef" class="checkpoint-mode-tabs" role="tablist">
          <span class="checkpoint-mode-indicator" :class="{ animated: modeIndicatorAnimated }" :style="modeIndicatorStyle" aria-hidden="true" />
          <button type="button" role="tab" :aria-selected="viewMode === 'session'" :class="{ active: viewMode === 'session' }" @click="viewMode = 'session'">
            {{ t('checkpoints.modeSession') }}
            <span v-if="sessionFiles.length" class="checkpoint-tab-count">{{ sessionFiles.length }}</span>
          </button>
          <button type="button" role="tab" :aria-selected="viewMode === 'history'" :class="{ active: viewMode === 'history' }" @click="viewMode = 'history'">
            {{ t('checkpoints.modeHistory') }}
            <span v-if="checkpoints.length" class="checkpoint-tab-count">{{ checkpoints.length }}</span>
          </button>
        </div>
        <code class="checkpoint-path" v-tooltip.truncate="workingDirectory">{{ workingDirectory }}</code>
        <button
          ref="refreshButton"
          type="button"
          class="checkpoint-icon-button"
          :aria-label="t('checkpoints.refresh')"
          :aria-disabled="listLoading || sessionLoading"
          v-tooltip="t('checkpoints.refresh')"
          @click="!(listLoading || sessionLoading) && (refreshHistory(), refreshSessionSummary())"
        >
          <LoadingSpinner v-if="listLoading || sessionLoading" size-class="size-4" aria-hidden="true" />
          <MdiIcon v-else :path="mdiRefresh" :size="18" />
        </button>
      </div>
      <p v-if="workspaceRunning" class="checkpoint-warning status-message" role="status">
        <span class="running-dot" aria-hidden="true" />{{ t('checkpoints.running') }}
      </p>
      <p v-if="rollbackDone" class="status-message status-success" role="status">{{ t('checkpoints.rollbackDone') }}</p>

      <template v-if="viewMode === 'session'">
        <div v-if="sessionError" class="checkpoint-error status-message" role="alert">
          <span>{{ sessionError }}</span>
          <button type="button" class="checkpoint-button button-text" @click="refreshSessionSummary()">{{ t('checkpoints.retry') }}</button>
        </div>
        <div v-if="!sessionFiles.length" class="browser-empty">
          <p v-if="sessionLoading" role="status">{{ t('checkpoints.loadingFiles') }}</p>
          <template v-else-if="!sessionError">
            <MdiIcon :path="mdiHistory" :size="26" />
            <p class="empty-title">{{ t('checkpoints.sessionSummaryEmpty') }}</p>
            <p>{{ t('checkpoints.sessionSummaryEmptyHint') }}</p>
          </template>
        </div>
        <div v-else class="checkpoint-layout">
          <section class="history-panel" :aria-label="t('checkpoints.files')">
            <h3 class="section-title">{{ t('checkpoints.files') }}</h3>
            <ul class="file-list file-list--tall sb-scrollbar">
              <li v-for="file in sessionFiles" :key="file.path">
                <button
                  type="button"
                  class="file-button"
                  :aria-pressed="file.path === sessionSelectedPath"
                  v-tooltip.truncate="file.path"
                  @click="file.path !== sessionSelectedPath && loadSessionFileDiff(file.path)"
                >
                  <span class="file-change" :class="`file-change-${file.kind}`" aria-hidden="true">{{ fileMarks[file.kind] }}</span>
                  <code class="file-path">{{ file.path }}</code>
                  <span class="file-kind">{{ file.editCount > 1 ? t('checkpoints.editCount', { count: file.editCount }) : t(`checkpoints.change.${file.kind}`) }}</span>
                </button>
              </li>
            </ul>
          </section>
          <section class="detail-panel" :aria-label="t('checkpoints.diff')">
            <div class="diff-header">
              <div class="flex min-w-0 items-center gap-2">
                <h4 class="section-title">{{ t('checkpoints.diff') }}</h4>
                <code v-if="sessionSelectedPath" class="checkpoint-path" v-tooltip.truncate="sessionSelectedPath">{{ sessionSelectedPath }}</code>
              </div>
              <button
                v-if="sessionSelectedPath"
                type="button"
                class="checkpoint-button checkpoint-button--compact"
                :disabled="workspaceRunning || rollingBack"
                @click="openSessionFileRevertConfirmation(sessionSelectedPath)"
              >
                <MdiIcon :path="mdiUndoVariant" :size="14" />{{ t('checkpoints.revertFile') }}
              </button>
            </div>
            <p v-if="sessionDiffLoading" class="files-state" role="status">{{ t('checkpoints.loadingDiff') }}</p>
            <div v-else-if="sessionDiffError" class="checkpoint-error status-message" role="alert">
              <span>{{ sessionDiffError }}</span>
              <button type="button" class="checkpoint-button button-text" @click="loadSessionFileDiff(sessionSelectedPath)">{{ t('checkpoints.retry') }}</button>
            </div>
            <template v-else-if="sessionDiff">
              <p v-if="sessionDiff.truncated" class="checkpoint-warning status-message mb-2">
                {{ t(sessionDiff.diff ? 'checkpoints.truncated' : 'checkpoints.diffTooLarge') }}
              </p>
              <p v-if="sessionDiff.binary" class="files-state">{{ t('checkpoints.binary') }}</p>
              <CheckpointDiffView v-else-if="sessionDiff.diff" :key="`sess:${sessionSelectedPath}`" :diff="sessionDiff.diff" />
              <p v-else-if="!sessionDiff.truncated" class="files-state">{{ t('checkpoints.emptyDiff') }}</p>
            </template>
          </section>
        </div>
      </template>

      <template v-else>
      <div v-if="listError" class="checkpoint-error status-message" role="alert">
        <span>{{ listError }}</span>
        <button type="button" class="checkpoint-button button-text" @click="refreshHistory()">{{ t('checkpoints.retry') }}</button>
      </div>
      <div v-if="!checkpoints.length" class="browser-empty">
        <p v-if="listLoading" role="status">{{ t('checkpoints.loading') }}</p>
        <template v-else-if="!listError">
          <MdiIcon :path="mdiHistory" :size="26" />
          <p class="empty-title">{{ t('checkpoints.empty') }}</p>
          <p>{{ t('checkpoints.emptyHint') }}</p>
        </template>
      </div>
      <div v-else class="checkpoint-layout">
        <section class="history-panel" :aria-label="t('checkpoints.history')">
          <h3 class="section-title">{{ t('checkpoints.history') }}</h3>
          <ol class="checkpoint-history sb-scrollbar">
            <li v-for="entry in checkpoints" :key="entry.id" class="history-entry">
              <button
                type="button"
                class="history-button"
                :aria-current="entry.id === selectedId ? 'true' : undefined"
                @click="entry.id !== selectedId && selectCheckpoint(entry)"
              >
                <span class="history-icon" :class="`history-icon-${entry.kind}`"><MdiIcon :path="checkpointIcons[entry.kind]" :size="16" /></span>
                <span class="grid min-w-0 gap-1 text-left">
                  <span class="history-kind">{{ t(`checkpoints.kind.${entry.kind}`) }}</span>
                  <time :datetime="entry.createdAt">{{ displayDate(entry.createdAt) }}</time>
                  <span class="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span v-if="!entry.unavailable">{{ t('checkpoints.fileCount', entry.fileCount) }}</span>
                    <span v-if="entry.unavailable || entry.limited" class="history-note">{{ t(entry.unavailable ? 'checkpoints.unavailable' : 'checkpoints.limited') }}</span>
                  </span>
                </span>
              </button>
            </li>
          </ol>
        </section>
        <section v-if="selected" class="detail-panel" :aria-label="t('checkpoints.files')">
          <h3 class="section-title">{{ t('checkpoints.files') }}</h3>
          <p v-if="selected.unavailable" class="checkpoint-warning status-message">{{ t('checkpoints.unavailableHint') }}</p>
          <template v-else>
            <p v-if="selected.limited" class="checkpoint-warning status-message">{{ t('checkpoints.limitedHint') }}</p>
            <p v-if="detailLoading" class="files-state" role="status">{{ t('checkpoints.loadingFiles') }}</p>
            <div v-else-if="detailError" class="checkpoint-error status-message" role="alert">
              <span>{{ detailError }}</span>
              <button type="button" class="checkpoint-button button-text" @click="selectCheckpoint(selected)">{{ t('checkpoints.retry') }}</button>
            </div>
            <template v-else-if="detail?.files?.length">
              <ul class="file-list sb-scrollbar">
                <li v-for="file in detail.files" :key="file.path">
                  <button
                    type="button"
                    class="file-button"
                    :aria-pressed="file.path === selectedPath"
                    v-tooltip.truncate="file.path"
                    @click="file.path !== selectedPath && loadDiff(file.path)"
                  >
                    <span class="file-change" :class="`file-change-${file.kind}`" aria-hidden="true">{{ fileMarks[file.kind] }}</span>
                    <code class="file-path">{{ file.path }}</code>
                    <span class="file-kind">{{ t(`checkpoints.change.${file.kind}`) }}</span>
                  </button>
                </li>
              </ul>
              <div class="diff-header">
                <div class="flex min-w-0 items-center gap-2">
                  <h4 class="section-title">{{ t('checkpoints.diff') }}</h4>
                  <code v-if="selectedPath" class="checkpoint-path" v-tooltip.truncate="selectedPath">{{ selectedPath }}</code>
                </div>
                <button
                  v-if="selectedPath && canUndo"
                  type="button"
                  class="checkpoint-button checkpoint-button--compact"
                  @click="openConfirmation('undo', selectedPath)"
                >
                  <MdiIcon :path="mdiUndoVariant" :size="14" />{{ t('checkpoints.undoFile') }}
                </button>
              </div>
              <p v-if="diffLoading" class="files-state" role="status">{{ t('checkpoints.loadingDiff') }}</p>
              <div v-else-if="diffError" class="checkpoint-error status-message" role="alert">
                <span>{{ diffError }}</span>
                <button type="button" class="checkpoint-button button-text" @click="loadDiff(selectedPath)">{{ t('checkpoints.retry') }}</button>
              </div>
              <template v-else-if="diff">
                <p v-if="diff.truncated" class="checkpoint-warning status-message mb-2">
                  {{ t(diff.diff ? 'checkpoints.truncated' : 'checkpoints.diffTooLarge') }}
                </p>
                <p v-if="diff.binary" class="files-state">{{ t('checkpoints.binary') }}</p>
                <CheckpointDiffView v-else-if="diff.diff" :key="selectedPath" :diff="diff.diff" />
                <p v-else-if="!diff.truncated" class="files-state">{{ t('checkpoints.emptyDiff') }}</p>
              </template>
            </template>
            <p v-else class="files-state">{{ t('checkpoints.noFiles') }}</p>
          </template>
        </section>
      </div>
      <div v-if="selected && !selected.unavailable" class="checkpoint-footer">
        <p v-if="restoreGap" class="checkpoint-warning">{{ t('checkpoints.restoreGap') }}</p>
        <p v-else-if="!canRestoreChanges">{{ t('checkpoints.restoreCurrent') }}</p>
        <div class="rollback-actions">
          <button ref="undoButton" type="button" class="checkpoint-button" :disabled="!canUndo" @click="openConfirmation('undo')">
            <MdiIcon :path="mdiUndoVariant" :size="16" />{{ undoLabel }}
          </button>
          <button ref="restoreButton" type="button" class="checkpoint-button button-brand" :disabled="!canRestore" @click="openConfirmation('restore')">
            <MdiIcon :path="mdiRestore" :size="16" />{{ t('checkpoints.restore') }}
          </button>
        </div>
      </div>
      </template>
    </section>
  </AppDialog>
</template>

<style scoped>
.checkpoint-browser,
.rollback-confirmation {
  color: var(--text-secondary);
  font-size: 13px;
}

.checkpoint-toolbar,
.diff-header {
  display: flex;
  min-width: 0;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

.checkpoint-toolbar { margin-bottom: 0.75rem; }

.checkpoint-mode-tabs {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 2px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-subtle);
  flex-shrink: 0;
}

.checkpoint-mode-indicator {
  position: absolute;
  top: 0;
  left: 0;
  z-index: 0;
  border-radius: 6px;
  background: var(--bg-main);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.06);
  pointer-events: none;
  will-change: transform, width;
}

.checkpoint-mode-indicator.animated {
  transition: transform 220ms cubic-bezier(0.22, 1, 0.36, 1), width 220ms cubic-bezier(0.22, 1, 0.36, 1), height 220ms cubic-bezier(0.22, 1, 0.36, 1), opacity 140ms ease;
}

.checkpoint-mode-tabs button {
  position: relative;
  z-index: 1;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: color 180ms ease;
}

.checkpoint-mode-tabs button:hover:not(.active) {
  color: var(--text-primary);
}

.checkpoint-mode-tabs button.active {
  color: var(--text-primary);
}

@media (prefers-reduced-motion: reduce) {
  .checkpoint-mode-indicator.animated { transition: none; }
}

.checkpoint-tab-count {
  padding: 0 5px;
  border-radius: 999px;
  background: var(--bg-subtle);
  color: var(--text-muted);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.checkpoint-button--compact {
  min-height: 26px;
  padding: 3px 9px;
  font-size: 12px;
  flex-shrink: 0;
}

.file-list--tall {
  max-height: min(46vh, 380px);
}

.checkpoint-path,
.file-path {
  min-width: 0;
  overflow: hidden;
  font-family: var(--font-mono);
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.checkpoint-path { color: var(--text-secondary); }

.checkpoint-icon-button,
.checkpoint-button {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  gap: 0.375rem;
  min-height: 2.125rem;
  padding: 0.25rem 0.625rem;
  border: 1px solid var(--tool-section-border);
  border-radius: 0.5rem;
  color: var(--text-primary);
  cursor: pointer;
  font-size: 13px;
  font-weight: 600;
}

.checkpoint-icon-button { width: 2.125rem; padding: 0; }
.button-brand { background: var(--tool-running-bg); color: var(--tool-running-text); border-color: var(--tool-running-border); }
.button-danger { background: var(--tool-error-bg); color: var(--tool-error-text); border-color: var(--tool-error-border); }
.button-text { min-height: 1.625rem; padding: 0 0.375rem; color: inherit; border-color: transparent; }
.checkpoint-button:hover:not(:disabled),
.checkpoint-icon-button:hover:not([aria-disabled='true']) { background: var(--bg-hover); }
.checkpoint-button.button-danger:hover:not(:disabled) { background: var(--tool-error-bg-hover); }
.checkpoint-button:disabled,
.checkpoint-icon-button[aria-disabled='true'] { opacity: 0.5; cursor: default; }

.checkpoint-browser button:focus-visible,
.rollback-confirmation button:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: 1px; }

.status-message {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem;
  padding: 0.4rem 0.625rem;
  border-radius: 0.5rem;
  overflow-wrap: anywhere;
}

.checkpoint-toolbar ~ .status-message { margin-bottom: 0.625rem; }
.checkpoint-warning { color: var(--tool-pending-text); }
.checkpoint-warning.status-message { background: var(--warning-alpha-12); }
.checkpoint-error { color: var(--tool-error-text); background: var(--tool-error-bg); }
.status-success { color: var(--tool-success-text); background: var(--tool-success-bg); }
.running-dot { width: 0.45rem; height: 0.45rem; border-radius: 50%; background: currentColor; }

.browser-empty {
  display: grid;
  justify-items: center;
  align-content: center;
  gap: 0.375rem;
  min-height: 11rem;
  padding-inline: 1rem;
  text-align: center;
}

.empty-title { font-weight: 600; color: var(--text-primary); }

.checkpoint-layout {
  display: grid;
  grid-template-columns: minmax(12rem, 27%) minmax(0, 1fr);
  min-height: 16rem;
  overflow: hidden;
  border: 1px solid var(--tool-section-border);
  border-radius: 0.75rem;
}

.history-panel {
  min-width: 0;
  padding: 0.75rem;
  border-inline-end: 1px solid var(--tool-section-border);
  background: var(--tool-section-bg);
}

.detail-panel { min-width: 0; padding: 0.75rem; }
.section-title { margin-bottom: 0.5rem; color: var(--text-primary); font-size: 13px; font-weight: 650; }
.checkpoint-history { max-height: min(48dvh, 26rem); overflow: auto; padding: 0.125rem; }
.history-entry { position: relative; }
.history-entry:not(:last-child)::after {
  position: absolute;
  inset-block: 1.9rem -0.5rem;
  inset-inline-start: 1.415rem;
  width: 1px;
  background: var(--tool-section-border);
  content: '';
  pointer-events: none;
}

.history-button {
  position: relative;
  display: grid;
  grid-template-columns: 1.75rem minmax(0, 1fr);
  align-items: start;
  gap: 0.5rem;
  width: 100%;
  padding: 0.5rem;
  border: 1px solid transparent;
  border-radius: 0.5rem;
  color: var(--text-secondary);
  cursor: pointer;
  font-size: 12px;
}

.history-button[aria-current='true'],
.file-button[aria-pressed='true'] { background: var(--bg-active); border-color: var(--border-default); }
.history-button:hover,
.file-button:hover { background: var(--bg-hover); }

.history-kind { color: var(--text-primary); font-weight: 650; }
.history-icon {
  position: relative;
  z-index: 1;
  display: grid;
  width: 1.75rem;
  height: 1.75rem;
  place-items: center;
  border-radius: 50%;
  background: var(--bg-main);
  color: var(--tool-running-text);
  box-shadow: inset 0 0 0 1px var(--tool-section-border);
}

.history-icon-undo,
.history-icon-restore { color: var(--tool-success-text); }
.history-note { color: var(--tool-pending-text); }
.files-state { padding: 0.5rem 0; }

.file-list { max-height: 8.5rem; overflow: auto; padding: 0.125rem; }
.file-button {
  display: grid;
  grid-template-columns: 1.4rem minmax(0, 1fr) auto;
  align-items: center;
  gap: 0.5rem;
  width: 100%;
  min-height: 2rem;
  padding: 0.125rem 0.375rem;
  border: 1px solid transparent;
  border-radius: 0.375rem;
  color: var(--text-primary);
  cursor: pointer;
  text-align: start;
}

.file-change {
  display: grid;
  width: 1.4rem;
  height: 1.4rem;
  place-items: center;
  border-radius: 0.3rem;
  font-size: 14px;
  font-weight: 650;
}

.file-change-added { color: var(--tool-success-text); background: var(--tool-success-bg); }
.file-change-modified { color: var(--tool-running-text); background: var(--tool-running-bg); }
.file-change-deleted { color: var(--tool-error-text); background: var(--tool-error-bg); }
.file-kind { color: var(--text-secondary); font-size: 12px; }
.diff-header { margin-block: 0.85rem 0.5rem; }
.diff-header .section-title { flex: none; margin: 0; }
.detail-panel > .status-message { margin-block-end: 0.5rem; }

.checkpoint-footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 0.5rem 1rem;
  padding-top: 0.75rem;
}

.checkpoint-footer > p { margin-inline-end: auto; font-size: 12px; }
.rollback-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 0.5rem; }
.rollback-confirmation { max-width: 34rem; margin-inline: auto; padding-block: 0.25rem; }
.rollback-confirmation > .rollback-actions { margin-top: 1rem; }
.rollback-confirmation > .checkpoint-error { padding: 0.5rem; border-radius: 0.5rem; }
.confirm-content { display: flex; gap: 0.75rem; align-items: flex-start; }
.confirm-icon {
  display: grid;
  width: 2.25rem;
  height: 2.25rem;
  flex: none;
  place-items: center;
  border-radius: 0.625rem;
  background: var(--tool-error-bg);
  color: var(--tool-error-text);
}
.confirm-description { color: var(--text-primary); font-size: 15px; font-weight: 600; }

@media (prefers-reduced-motion: reduce) {
  :deep(.animate-spin) { animation: none; }
}

@media (max-width: 680px) {
  .checkpoint-layout { grid-template-columns: minmax(0, 1fr); }
  .history-panel { border-inline-end: 0; border-bottom: 1px solid var(--tool-section-border); }
  .checkpoint-history { max-height: 9.75rem; }
  .file-list { max-height: 7rem; }
  .history-button, .file-button { min-height: 2.5rem; }
  .checkpoint-footer .rollback-actions { flex: 1 1 100%; }
  .rollback-actions .checkpoint-button { min-height: 2.5rem; }
}
</style>
