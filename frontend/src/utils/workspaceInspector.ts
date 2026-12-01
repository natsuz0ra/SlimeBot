import type { WorkspaceGitChange, WorkspaceGitStatus } from '../api/workspace'

export type InspectorTab = 'diff' | 'agents' | 'files' | 'launcher'
export type InspectorAction = InspectorTab | 'terminal' | 'checkpoints'

export const launcherShortcuts: Readonly<Record<string, InspectorAction>> = {
  d: 'diff', a: 'agents', f: 'files', t: 'terminal', c: 'checkpoints',
}

export function workspaceLineTotals(status?: WorkspaceGitStatus) {
  let added = 0
  let deleted = 0
  let partial = Boolean(status?.truncated)
  for (const change of status?.changes ?? []) {
    for (const stats of [
      ...(change.staged ? [change.stagedStats] : []),
      ...(change.unstaged || change.untracked ? [change.unstagedStats] : []),
    ]) {
      if (stats) {
        added += stats.added
        deleted += stats.deleted
      } else {
        partial = true
      }
    }
  }
  return { added, deleted, partial }
}

export function selectWorkspaceChange(changes: WorkspaceGitChange[], requestedPath = '') {
  const matching = changes.find(change => change.path === requestedPath || change.oldPath === requestedPath)
  const change = matching ?? changes[0]
  if (!change) return
  return { path: change.path, staged: Boolean(change.staged && !change.unstaged && !change.untracked) }
}

export function inspectionState(railVisible: boolean, tab: InspectorTab | null, wide: boolean, sidebarVisible: boolean) {
  return {
    rail: railVisible && tab === null,
    sidebar: sidebarVisible && !(tab && wide),
  }
}

export function resolveWorkspacePath(directory: string, path: string, caseInsensitive = false) {
  const normalize = (value: string) => caseInsensitive ? value.replace(/\\/g, '/').toLowerCase() : value
  const prefix = normalize(directory).replace(/\/+$/, '') + '/'
  const normalized = normalize(path)
  if (normalized.startsWith(prefix)) return (caseInsensitive ? path.replace(/\\/g, '/') : path).slice(prefix.length)
  return (caseInsensitive ? path.replace(/\\/g, '/') : path).replace(/^\.\//, '')
}
