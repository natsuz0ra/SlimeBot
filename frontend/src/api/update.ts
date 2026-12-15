import { apiClient } from './client'
import type { UpdateCheckResult, UpdateJobStatus } from '@/types/update'
import { normalizeUpdateCheck, normalizeUpdateJob } from '@/utils/updateStatus'

let pendingCheck: Promise<UpdateCheckResult> | undefined

async function requestUpdateCheck(force: boolean): Promise<UpdateCheckResult> {
  if (window.slimebotDesktop) return normalizeUpdateCheck(await window.slimebotDesktop.updateCheck(force))
  const data = (await apiClient.get<Partial<UpdateCheckResult>>('/api/update/check', {
    params: force ? { force: '1' } : undefined,
  })).data
  return normalizeUpdateCheck(data)
}

export const updateAPI = {
  check: (force = false): Promise<UpdateCheckResult> => {
    pendingCheck ??= requestUpdateCheck(force).finally(() => { pendingCheck = undefined })
    return pendingCheck
  },
  job: async (): Promise<UpdateJobStatus> => {
    if (window.slimebotDesktop) return normalizeUpdateJob(await window.slimebotDesktop.updateJob())
    const data = (await apiClient.get<Partial<UpdateJobStatus>>('/api/update/job')).data
    return normalizeUpdateJob(data)
  },
  apply: async (targetVersion?: string, installConfirmed = false): Promise<UpdateJobStatus> => {
    if (window.slimebotDesktop) {
      return normalizeUpdateJob(await window.slimebotDesktop.updateApply(installConfirmed ? targetVersion : undefined))
    }
    const data = (await apiClient.post<Partial<UpdateJobStatus>>('/api/update/apply', {
      targetVersion: targetVersion || '',
    })).data
    return normalizeUpdateJob(data)
  },
}
