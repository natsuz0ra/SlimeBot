import { computed, onMounted, onUnmounted, ref } from 'vue'

import { updateAPI } from '@/api/update'
import type { UpdateCheckResult } from '@/types/update'
import { isUpdateJobActive } from '@/utils/updateStatus'
import {
  readUpdateNoticeVersion,
  shouldShowUpdateNotice,
  writeUpdateNoticeVersion,
} from '@/utils/updateNotice'

const checkResult = ref<UpdateCheckResult | null>(null)
const updateCheckIntervalMs = 60 * 60 * 1000
const readLatestVersion = ref(readUpdateNoticeVersion(typeof window !== 'undefined' ? window.localStorage : null))

function browserStorage() {
  return typeof window !== 'undefined' ? window.localStorage : null
}

export function useUpdateNotice() {
  const checking = ref(false)
  let disposed = false
  let timer: number | undefined

  onMounted(() => {
    if (window.slimebotDesktop) {
      timer = window.setInterval(() => { void checkForUpdate() }, updateCheckIntervalMs)
    }
  })
  onUnmounted(() => {
    disposed = true
    window.clearInterval(timer)
  })

  const latestVersion = computed(() => checkResult.value?.latest || '')
  const hasUpdateAvailable = computed(() => Boolean(checkResult.value?.updateAvailable))
  const hasUnreadUpdate = computed(() =>
    shouldShowUpdateNotice(checkResult.value, readLatestVersion.value),
  )

  function setUpdateCheckResult(result: UpdateCheckResult | null) {
    checkResult.value = result
  }

  async function checkForUpdate() {
    if (disposed || checking.value) return checkResult.value
    checking.value = true
    try {
      if (window.slimebotDesktop) {
        const { phase } = await updateAPI.job()
        if (disposed || isUpdateJobActive(phase) || phase === 'ready') return checkResult.value
      }
      const result = await updateAPI.check(false)
      if (!disposed) setUpdateCheckResult(result)
      return result
    } catch {
      return null
    } finally {
      checking.value = false
    }
  }

  function markUpdateNoticeRead() {
    const latest = latestVersion.value
    if (!latest) return
    writeUpdateNoticeVersion(latest, browserStorage())
    readLatestVersion.value = latest
  }

  return {
    checkResult,
    checking,
    latestVersion,
    hasUpdateAvailable,
    hasUnreadUpdate,
    checkForUpdate,
    setUpdateCheckResult,
    markUpdateNoticeRead,
  }
}
