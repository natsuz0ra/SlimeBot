import { computed, onMounted, onUnmounted, ref } from 'vue'

import { updateAPI } from '@/api/update'
import type { UpdateCheckResult, UpdateJobStatus } from '@/types/update'
import { isUpdateJobActive, normalizeUpdateJob } from '@/utils/updateStatus'
import {
  readUpdateNoticeVersion,
  shouldShowUpdateNotice,
  writeUpdateNoticeVersion,
} from '@/utils/updateNotice'

const checkResult = ref<UpdateCheckResult | null>(null)
const updateJob = ref<UpdateJobStatus>(normalizeUpdateJob(null))
const checking = ref(false)
const startingBackgroundDownload = ref(false)
const updateCheckIntervalMs = 10 * 60 * 1000
const jobPollIntervalMs = 1500
const readLatestVersion = ref(readUpdateNoticeVersion(typeof window !== 'undefined' ? window.localStorage : null))
let consumers = 0
let generation = 0
let jobRevision = 0
let checkTimer: number | undefined
let pollTimer: number | undefined
let pendingJob: Promise<UpdateJobStatus> | undefined
let pendingDownload: Promise<UpdateJobStatus> | undefined

const latestVersion = computed(() => checkResult.value?.latest || '')
const hasUpdateAvailable = computed(() => Boolean(checkResult.value?.updateAvailable))
const hasUnreadUpdate = computed(() => shouldShowUpdateNotice(checkResult.value, readLatestVersion.value))

function browserStorage() {
  return typeof window !== 'undefined' ? window.localStorage : null
}

function syncJobPolling() {
  if (consumers && isUpdateJobActive(updateJob.value.phase)) {
    pollTimer ??= window.setInterval(() => { void refreshUpdateJob().catch(() => {}) }, jobPollIntervalMs)
  } else {
    window.clearInterval(pollTimer)
    pollTimer = undefined
  }
}

function setUpdateJob(job: UpdateJobStatus) {
  jobRevision++
  updateJob.value = job
  syncJobPolling()
}

function refreshUpdateJob() {
  if (pendingJob) return pendingJob
  const revision = jobRevision
  const request = updateAPI.job().then(job => {
    // An apply response can arrive while a status request is in flight.
    if (revision === jobRevision) setUpdateJob(job)
    return updateJob.value
  }).finally(() => {
    if (pendingJob === request) pendingJob = undefined
  })
  pendingJob = request
  return request
}

function startBackgroundDownload(targetVersion?: string) {
  if (pendingDownload) return pendingDownload
  startingBackgroundDownload.value = true
  pendingDownload = updateAPI.apply(targetVersion).then(job => {
    setUpdateJob(job)
    return job
  }).finally(() => {
    startingBackgroundDownload.value = false
    pendingDownload = undefined
  })
  return pendingDownload
}

function setUpdateCheckResult(result: UpdateCheckResult | null) {
  checkResult.value = result
}

async function checkForUpdate() {
  if (checking.value) return checkResult.value
  const currentGeneration = generation
  checking.value = true
  try {
    const { phase } = await refreshUpdateJob().catch(() => updateJob.value)
    if (generation !== currentGeneration || startingBackgroundDownload.value || isUpdateJobActive(phase) || phase === 'ready') return checkResult.value
    const result = await updateAPI.check(false)
    if (generation === currentGeneration) setUpdateCheckResult(result)
    return result
  } catch {
    return null
  } finally {
    if (generation === currentGeneration) checking.value = false
  }
}

function markUpdateNoticeRead() {
  const latest = latestVersion.value
  if (!latest) return
  writeUpdateNoticeVersion(latest, browserStorage())
  readLatestVersion.value = latest
}

export function useUpdateNotice() {
  onMounted(() => {
    consumers++
    if (window.slimebotDesktop) {
      checkTimer ??= window.setInterval(() => { void checkForUpdate() }, updateCheckIntervalMs)
    }
    syncJobPolling()
  })
  onUnmounted(() => {
    if (--consumers > 0) return
    generation++
    jobRevision++
    pendingJob = undefined
    checking.value = false
    window.clearInterval(checkTimer)
    checkTimer = undefined
    syncJobPolling()
  })

  return {
    checkResult,
    updateJob,
    checking,
    startingBackgroundDownload,
    latestVersion,
    hasUpdateAvailable,
    hasUnreadUpdate,
    checkForUpdate,
    setUpdateCheckResult,
    markUpdateNoticeRead,
    refreshUpdateJob,
    startBackgroundDownload,
    setUpdateJob,
  }
}
