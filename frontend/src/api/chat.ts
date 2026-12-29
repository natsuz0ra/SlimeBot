import { apiClient } from './client'
import type { ToolCallStatus } from '@/types/chat'
import type { SkillLearningActivity } from '../../../shared/chat-protocol/events.js'

export type { ToolCallStatus } from '@/types/chat'

export { MESSAGE_PLATFORM_SESSION_ID } from '@/utils/messagePlatformSessions'

const CONTEXT_COMPACT_TIMEOUT_MS = 120_000

export interface SessionItem {
  id: string
  name: string
  updatedAt: string
  workingDirectory?: string
  isPinned?: boolean
  pinnedAt?: string
  isArchived?: boolean
  archivedAt?: string
  acpAgentId?: string
}

export interface ChatSearchHit {
  sessionId: string
  sessionName: string
  workingDirectory?: string
  isArchived?: boolean
  messageId?: string
  role?: 'user' | 'assistant'
  snippet: string
  createdAt: string
  seq?: number
}
export interface SessionContentMatch {
  messageId: string
  seq: number
  role: 'user' | 'assistant'
  snippet: string
  createdAt: string
  matchCount: number
}

export interface SessionContentSearch {
  matches: SessionContentMatch[]
  total: number
}

export type ChatSearchScope = 'all' | 'titles' | 'messages' | 'code'
export type ChatSearchArchiveFilter = 'all' | 'active' | 'archived'
export interface ChatSearchResponse { hits: ChatSearchHit[]; hasMore: boolean }

export interface MessageItem {
  clientSubmissionId?: string
  persistedId?: string
  id: string
  sessionId: string
  role: 'user' | 'assistant' | 'system'
  content: string
  seq?: number
  isInterrupted?: boolean
  isStopPlaceholder?: boolean
  skillLearning?: SkillLearningActivity
  steeringTurnId?: string
  assistantTurnId?: string
  attachments?: MessageAttachmentItem[]
  createdAt: string
}

export interface HistoryNavItem {
  id: string
  content: string
  seq: number
  attachments?: MessageAttachmentItem[]
  createdAt: string
}

export interface MessageAttachmentItem {
  id?: string
  name: string
  ext: string
  sizeBytes: number
  mimeType: string
  category?: string
  iconType: string
  previewUrl?: string
  /** sha256 of the retained bytes; identifies the file independently of its name. */
  contentHash?: string
  /** Local filesystem path hydrated by the backend for desktop inspection and context actions. */
  path?: string
}

export interface UploadedAttachmentItem extends MessageAttachmentItem {
  id: string
}

export interface SessionHistoryToolCallItem {
  outputDeferred?: boolean
  toolCallId: string
  toolName: string
  command: string
  params: Record<string, unknown>
  status: ToolCallStatus
  requiresApproval: boolean
  reviewStatus?: string
  reviewRisk?: string
  reviewReason?: string
  parentToolCallId?: string
  subagentRunId?: string
  teamRunId?: string
  memberRunId?: string
  output?: string
  error?: string
  metadata?: unknown
  startedAt?: string
  finishedAt?: string
}

export interface SessionHistoryThinkingItem {
  thinkingId: string
  parentToolCallId?: string
  subagentRunId?: string
  teamRunId?: string
  memberRunId?: string
  content: string
  status: string
  startedAt?: string
  finishedAt?: string
  durationMs?: number
}

export interface SessionHistoryReplyTimingItem {
  startedAt: string
  finishedAt: string
  durationMs: number
}

export interface SessionHistoryPayload {
  session?: SessionItem
  messages: MessageItem[]
  compactedUntilSeq?: number
  toolCallsByAssistantMessageId: Record<string, SessionHistoryToolCallItem[]>
  thinkingByAssistantMessageId: Record<string, SessionHistoryThinkingItem[]>
  replyTimingByAssistantMessageId?: Record<string, SessionHistoryReplyTimingItem>
  teamRuns?: TeamRunItem[]
  teamMemberRuns?: TeamMemberRunItem[]
  hasMore: boolean
}

export type TeamRunStatus = 'running' | 'succeeded' | 'partial_failed' | 'failed' | 'canceled' | 'interrupted'
export type TeamMemberRunStatus = 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled' | 'interrupted'

export interface TeamRunItem {
  id: string
  sessionId: string
  requestId: string
  assistantMessageId?: string
  status: TeamRunStatus
  maxMembers: number
  maxParallel: number
  lastError?: string
  startedAt: string
  finishedAt?: string
  createdAt?: string
  updatedAt?: string
}

export interface TeamMemberRunItem {
  id: string
  teamRunId: string
  toolCallId: string
  subagentRunId?: string
  title: string
  task: string
  modelConfigId?: string
  status: TeamMemberRunStatus
  answer?: string
  error?: string
  startedAt?: string
  finishedAt?: string
  createdAt?: string
  updatedAt?: string
}

export interface ContextLayerUsage {
  layer: string
  tokens: number
}

export interface ContextUsageData {
  sessionId: string
  modelConfigId: string
  usedTokens: number
  totalTokens: number
  usedPercent: number
  availablePercent: number
  isCompacted: boolean
  compactedUntilSeq?: number
  compactedAt?: string
  inputBudget?: number
  outputReserve?: number
  compactionBeforeTokens?: number
  compactionAfterTokens?: number
  compactionReason?: string
  compactionDurationMs?: number
  compactionFailure?: string
  layers?: ContextLayerUsage[]
  source?: 'estimated' | 'provider-reported'
  state?: 'compacting' | 'ready' | 'cooldown'
}

export interface ContextCompactionResult extends ContextUsageData {
  compacted: boolean
}

export interface SessionHistoryQuery {
  includeSession?: boolean
  compactTools?: boolean
  limit?: number
  before?: string
  beforeSeq?: number
  after?: string
  afterSeq?: number
}

export interface SessionListQuery {
  limit?: number
  offset?: number
  q?: string
  archived?: boolean
}

export interface SessionListResponse {
  sessions: SessionItem[]
  hasMore: boolean
}

export interface ToolCallItem {
  outputSource?: { sessionId: string; messageId: string }
  toolCallId: string
  toolName: string
  command: string
  params: Record<string, unknown>
  preamble?: string
  requiresApproval: boolean
  reviewStatus?: string
  reviewRisk?: string
  reviewReason?: string
  status: ToolCallStatus
  output?: string
  error?: string
  metadata?: unknown
  /** Millisecond timestamp used to interleave sub-agent thinking and nested tools. */
  startedAt?: number
  /** Millisecond timestamp used to derive completed reply duration. */
  finishedAt?: number
  /** Present on tools invoked inside a sub-agent run */
  parentToolCallId?: string
  subagentRunId?: string
  teamRunId?: string
  memberRunId?: string
  /** Streaming text from nested agent (parent run_subagent only) */
  subagentStream?: string
  /** Short title from subagent_start or params.title */
  subagentTitle?: string
  /** Task summary from subagent_start */
  subagentTask?: string
  /** Thinking entries generated by a nested sub-agent, scoped to the parent run_subagent tool. */
  subagentThinkings?: SubagentThinkingItem[]
  /** Backward-compatible single thinking entry. Prefer subagentThinkings for new code. */
  subagentThinking?: SubagentThinkingItem
}

export interface SubagentThinkingItem {
  content: string
  done: boolean
  startedAt?: number
  finishedAt?: number
  durationMs?: number
}

export const sessionAPI = {
  fork: async (id: string, payload?: { upToMessageId?: string; name?: string }): Promise<SessionItem> =>
    (await apiClient.post<SessionItem>(`/api/sessions/${encodeURIComponent(id)}/fork`, payload)).data,
  getHtmlRender: async (sessionId: string, renderId: string): Promise<string> =>
    (await apiClient.get<string>(`/api/sessions/${encodeURIComponent(sessionId)}/html-renders/${encodeURIComponent(renderId)}`, { responseType: 'text' })).data,
  pin: async (id: string, pinned: boolean) => (await apiClient.patch<SessionItem>(`/api/sessions/${encodeURIComponent(id)}/pin`, { pinned })).data,
  archive: async (id: string, archived: boolean) => (await apiClient.patch<SessionItem>(`/api/sessions/${encodeURIComponent(id)}/archive`, { archived })).data,
  get: async (id: string, signal?: AbortSignal) => (await apiClient.get<SessionItem>(`/api/sessions/${id}`, { signal })).data,
  search: async (q: string, scope: ChatSearchScope, offset = 0, signal?: AbortSignal, archived: ChatSearchArchiveFilter = 'all') =>
    (await apiClient.get<ChatSearchResponse>('/api/sessions/search', { params: { q, scope, archived, limit: 30, offset }, signal })).data,
  findContent: async (id: string, q: string, signal?: AbortSignal) =>
    (await apiClient.get<SessionContentSearch>(`/api/sessions/${encodeURIComponent(id)}/messages/search`, { params: { q }, signal })).data,
  list: async (query: SessionListQuery = {}) =>
    (await apiClient.get<SessionListResponse>('/api/sessions', { params: query })).data,
  create: async (name?: string, workingDirectory?: string) => (await apiClient.post<SessionItem>('/api/sessions', { name, workingDirectory })).data,
  validateWorkingDirectory: async (path: string) => (await apiClient.post<{ path: string; branch: string }>('/api/working-directory/validate', { path })).data,
  browseWorkingDirectory: async (path = '') => (await apiClient.get<{ path: string; parent: string; directories: { name: string; path: string }[]; places: { kind: string; path: string }[] }>('/api/working-directory/browse', { params: { path } })).data,
  rename: async (id: string, name: string) => apiClient.patch(`/api/sessions/${id}/name`, { name }),
  remove: async (id: string) => apiClient.delete(`/api/sessions/${id}`),
  rollbackMessage: async (sessionId: string, messageId: string): Promise<{ messageId: string; content: string; seq: number }> =>
    (await apiClient.post(`/api/sessions/${encodeURIComponent(sessionId)}/messages/${encodeURIComponent(messageId)}/rollback`)).data,
  history: async (id: string, query: SessionHistoryQuery = {}, signal?: AbortSignal) =>
    (
      await apiClient.get<SessionHistoryPayload>(`/api/sessions/${id}/messages`, {
        params: query, signal,
      })
    ).data,
  historyNav: async (id: string, signal?: AbortSignal) =>
    (
      await apiClient.get<{ items: HistoryNavItem[] }>(`/api/sessions/${encodeURIComponent(id)}/history-nav`, { signal })
    ).data.items ?? [],
  contextUsage: async (id: string, modelId: string) =>
    (
      await apiClient.get<ContextUsageData>(`/api/sessions/${id}/context-usage`, {
        params: { modelId },
      })
    ).data,
  compactContext: async (id: string, modelId: string) =>
    (await apiClient.post<ContextCompactionResult>(`/api/sessions/${id}/context/compact`, { modelId }, {
      timeout: CONTEXT_COMPACT_TIMEOUT_MS,
    })).data,
  stopBackgroundTask: async (taskId: string) =>
    (await apiClient.post(`/api/background-tasks/${encodeURIComponent(taskId)}/actions`, { action: 'stop' })).data,
  uploadAttachments: async (id: string, files: File[]) => {
    const formData = new FormData()
    files.forEach((file) => formData.append('files', file))
    return (
      await apiClient.post<{ items: UploadedAttachmentItem[] }>(`/api/sessions/${id}/attachments`, formData, {
        headers: { 'Content-Type': 'multipart/form-data' },
      })
    ).data
  },
}
