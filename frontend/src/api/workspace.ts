import { apiClient } from './client'

export interface WorkspaceTreeEntry {
  name: string
  path: string
  isDirectory: boolean
  isSymlink?: boolean
}

export interface WorkspaceFile {
  path: string
  content?: string
  language?: string
  size: number
  binary: boolean
  truncated: boolean
}

export interface WorkspaceGitLineStats {
  added: number
  deleted: number
  binary?: boolean
}

export interface WorkspaceGitChange {
  path: string
  oldPath?: string
  staged?: string
  unstaged?: string
  untracked?: boolean
  stagedStats?: WorkspaceGitLineStats
  unstagedStats?: WorkspaceGitLineStats
}

export interface WorkspaceGitStatus {
  isRepo: boolean
  branch?: string
  upstream?: string
  ahead: number
  behind: number
  changes: WorkspaceGitChange[]
  truncated: boolean
}

export interface WorkspaceGitBranch {
  name: string
  current?: boolean
  default?: boolean
}

export interface WorkspaceGitDiff {
  path: string
  diff?: string
  binary: boolean
  truncated: boolean
}

const endpoint = (sessionId: string, method: string) =>
  `/api/sessions/${encodeURIComponent(sessionId)}/workspace/${method}`

const previewEndpoint = (sessionId: string, method: 'tree' | 'file') =>
  sessionId ? endpoint(sessionId, method) : `/api/working-directory/${method}`

export const workspaceAPI = {
  branches: async (id: string, signal: AbortSignal) =>
    (await apiClient.get<WorkspaceGitBranch[]>(endpoint(id, 'git-branches'), { signal })).data,
  switchBranch: async (id: string, branch: string) => {
    await apiClient.post(endpoint(id, 'git-switch'), { branch }, { timeout: 125_000 })
  },
  searchFiles: async (id: string, workingDirectory: string, q: string, signal: AbortSignal) =>
    (await apiClient.get<string[]>(id ? endpoint(id, 'files') : '/api/working-directory/files', {
      params: id ? { q } : { workingDirectory, q }, signal,
    })).data,
  status: async (id: string, signal: AbortSignal) =>
    (await apiClient.get<WorkspaceGitStatus>(endpoint(id, 'git-status'), { signal })).data,
  diff: async (id: string, path: string, staged: boolean, signal: AbortSignal, oldPath?: string) =>
    (await apiClient.get<WorkspaceGitDiff>(endpoint(id, 'git-diff'), { params: { path, staged, oldPath }, signal })).data,
  tree: async (id: string, path: string, showHidden: boolean, signal: AbortSignal, workingDirectory: string) =>
    (await apiClient.get<WorkspaceTreeEntry[]>(previewEndpoint(id, 'tree'), {
      params: { path, showHidden, workingDirectory: id ? undefined : workingDirectory }, signal,
    })).data,
  file: async (id: string, path: string, signal: AbortSignal, workingDirectory: string) =>
    (await apiClient.get<WorkspaceFile>(previewEndpoint(id, 'file'), {
      params: { path, workingDirectory: id ? undefined : workingDirectory }, signal,
    })).data,
}
