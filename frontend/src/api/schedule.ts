import type { ThinkingLevel } from '../types/settings'
import type { SessionHistoryPayload } from './chat'
import { apiClient } from './client'

export type TaskRunStatus = 'running' | 'ok' | 'error' | 'interrupted'
export type TaskDeliveryStatus = 'delivered' | 'skipped_silent' | 'failed'
export type ProactivePushMode = 'native' | 'webhook_fallback' | 'context_required'
export interface ScheduledTask {
  id: string
  name: string
  prompt: string
  sessionId?: string
  status: string
  scheduleKind: 'once' | 'interval' | 'cron'
  intervalMinutes?: number
  cronExpr?: string
  runAt?: string
  nextRunAt?: string
  workingDirectory?: string
  modelConfigId?: string
  thinkingLevel?: ThinkingLevel
  timezone?: string
  maxRuns?: number
  deliveryTarget?: string
  deliveryThreadId?: string
  completedRuns: number
}
export interface ScheduledTaskRun {
  id: string
  taskId: string
  taskName: string
  sessionId: string
  requestId: string
  status: TaskRunStatus
  answer?: string
  error?: string
  deliveryStatus?: TaskDeliveryStatus
  deliveryResolvedTarget?: string
  deliveryError?: string
  startedAt: string
  finishedAt?: string
}
export interface TaskRunPage {
  runs: ScheduledTaskRun[]
  hasMore: boolean
}
export interface CreateScheduledTaskInput {
  name: string
  prompt: string
  workingDirectory?: string
  modelConfigId?: string
  thinkingLevel?: ThinkingLevel
  approvalMode?: 'standard' | 'auto_review' | 'auto'
  timezone?: string
  maxRuns?: number
  deliveryTarget?: string
  deliveryThreadId?: string
  schedule: { kind: 'once' | 'interval' | 'cron'; runAt?: string; intervalMinutes?: number; cronExpr?: string; timezone?: string }
}
export interface DeliverablePlatformChat {
  chatId: string
  threadId?: string
  name: string
  lastActiveAt: string
}
export interface DeliverablePlatformTarget {
  platform: string
  name: string
  status: { state: 'disabled' | 'stopped' | 'connecting' | 'connected' | 'error' }
  proactivePushMode: ProactivePushMode
  hasHomeChannel: boolean
  recentChats: DeliverablePlatformChat[]
}
export const scheduleAPI = {
  create: async (input: CreateScheduledTaskInput): Promise<ScheduledTask> => (await apiClient.post('/api/scheduled-tasks', input)).data,
  update: async (id: string, input: Partial<CreateScheduledTaskInput>): Promise<ScheduledTask> => (
    await apiClient.patch(`/api/scheduled-tasks/${encodeURIComponent(id)}`, input)
  ).data,
  action: async (id: string, action: 'pause' | 'resume' | 'run'): Promise<ScheduledTask> => (await apiClient.post(`/api/scheduled-tasks/${encodeURIComponent(id)}/actions`, { action })).data,
  history: async (id: string, before?: string, beforeSeq?: number, signal?: AbortSignal): Promise<SessionHistoryPayload> => (
    await apiClient.get(`/api/scheduled-task-runs/${encodeURIComponent(id)}/history`, { params: { before, beforeSeq }, signal })
  ).data,
  tasks: async (signal?: AbortSignal): Promise<ScheduledTask[]> => (
    await apiClient.get('/api/scheduled-tasks', { signal })
  ).data,
  deliveryTargets: async (signal?: AbortSignal): Promise<DeliverablePlatformTarget[]> => (
    await apiClient.get('/api/scheduled-tasks/delivery-targets', { signal })
  ).data,
  runs: async (taskId: string, status: string, offset = 0, signal?: AbortSignal): Promise<TaskRunPage> => (
    await apiClient.get('/api/scheduled-task-runs', { params: { taskId, status, offset, limit: 20 }, signal })
  ).data,
  run: async (id: string, signal?: AbortSignal): Promise<ScheduledTaskRun> => (
    await apiClient.get(`/api/scheduled-task-runs/${encodeURIComponent(id)}`, { signal })
  ).data,
}
