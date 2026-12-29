import type { WorkspaceGitChange, WorkspaceGitStatus, WorkspaceTreeEntry } from '../api/workspace'
import type { LocalFileTarget } from './localFileLink'
import type { DesktopBrowser } from '../types/desktopBrowser'

export type InspectorTab = 'diff' | 'agents' | 'files' | 'browser' | 'launcher'
export type InspectorAction = InspectorTab | 'terminal' | 'checkpoints'
export type WorkspaceFileRequest = LocalFileTarget & { nonce: number; directory?: string }

// A restored session or window focus is not a request to inspect a protected
// directory. Check paths lexically so deciding whether to probe never does I/O.
export function deferWorkspaceAccess(path: string, platform?: string) {
  if (platform !== 'darwin' || !path) return false
  const location = workspaceAccessKey(path)
  if (location.split('/').includes('..')) return true
  if (/^\/(?:Volumes|Network|net)(?:\/|$)/i.test(location)
    || /^(?:\/|\/Users|\/Users\/[^/]+|\/Users\/[^/]+\/Library)$/i.test(location)
  ) return true
  const homeRelative = location.replace(/^\/Users\/[^/]+(?=\/)/i, '')
  const protectedFolders = /\/(?:Desktop|Documents|Downloads|Library\/(?:Mobile Documents|CloudStorage|Containers|Group Containers))(?:\/|$)/i
  const match = protectedFolders.exec(homeRelative)
  return Boolean(match && (homeRelative === location || match.index === 0))
}

export function workspaceAccess(platform?: string) {
  const decisions = new Map<string, boolean>()
  const key = platform === 'darwin' ? workspaceAccessKey : (path: string) => path
  return {
    canRefresh: (path: string) => decisions.get(key(path)) ?? !deferWorkspaceAccess(path, platform),
    allow: (path: string) => decisions.set(key(path), true),
    deny: (path: string) => decisions.set(key(path), false),
  }
}

function workspaceAccessKey(path: string) {
  const normalized = path.replace(/\/{2,}/g, '/').replace(/(?:\/\.)+(?=\/|$)/g, '').replace(/\/+$/, '')
  return normalized.replace(/^\/System\/Volumes\/Data(?=\/|$)/i, '') || '/'
}

export interface AgentInspectorTarget {
  agentId?: string
  tool?: { messageId: string; toolCallId: string }
}

export function shouldToggleCloseAgentInspector(
  current: { tab: InspectorTab | null; focusedAgentId?: string; selectedTool?: { messageId: string; toolCallId: string } },
  next: AgentInspectorTarget,
): boolean {
  if (current.tab !== 'agents') return false
  if (next.tool) {
    return current.selectedTool?.messageId === next.tool.messageId
      && current.selectedTool?.toolCallId === next.tool.toolCallId
  }
  return !current.selectedTool && (next.agentId ?? '') === (current.focusedAgentId ?? '')
}

export const launcherShortcuts: Readonly<Record<string, InspectorAction>> = {
  d: 'diff', a: 'agents', f: 'files', b: 'browser', t: 'terminal', c: 'checkpoints',
}

export function resolveLauncherShortcut(key: string, browserAvailable: boolean, canCheckpoint: boolean) {
  const action = launcherShortcuts[key.toLowerCase()]
  if ((action === 'browser' && !browserAvailable) || (action === 'checkpoints' && !canCheckpoint)) return
  return action
}

export function subscribeBrowserReveal(
  browser: Pick<DesktopBrowser, 'onReveal'> | undefined,
  currentId: () => string,
  reveal: (wide: boolean) => void,
) {
  return browser?.onReveal((id, size) => {
    if (id === currentId()) reveal(size === 'wide')
  })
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
  const windowsPath = isWindowsWorkspacePath(directory)
  const normalize = (value: string) => caseInsensitive || windowsPath ? value.toLowerCase() : value

  function splitPath(value: string) {
    const source = windowsPath || caseInsensitive ? value.replace(/\\/g, '/') : value
    const volume = source.startsWith('//') && (windowsPath || caseInsensitive)
      ? /^\/\/[^/]+\/[^/]+/.exec(source)?.[0]
      : /^(?:[a-z]:)?\//i.exec(source)?.[0]
    if (source.startsWith('//') && (!volume || volume === '/')) return
    const relative = source.slice(volume?.length ?? 0)
    if (/[:\\\x00-\x1f\x7f]/.test(relative)) return
    const parts: string[] = []
    for (const part of relative.split('/')) {
      if (!part || part === '.') continue
      if (part === '..') {
        if (parts.pop() === undefined) return
      } else {
        parts.push(part)
      }
    }
    return { volume, parts }
  }

  const root = splitPath(directory)
  const target = splitPath(path)
  if (!root?.volume || !target?.parts.length) return
  if (!target.volume) return target.parts.join('/')
  if (normalize(root.volume) !== normalize(target.volume)) return
  if (root.parts.length >= target.parts.length) return
  if (!root.parts.every((part, index) => normalize(part) === normalize(target.parts[index]!))) return
  return target.parts.slice(root.parts.length).join('/')
}

// Resolve only links inside the workspace and list each parent once.
// Preserve the original link text for matching rendered anchors.
export async function findDirectoryLinks(
  directory: string,
  paths: string[],
  windows: boolean,
  signal: AbortSignal,
  list: (parent: string) => Promise<Pick<WorkspaceTreeEntry, 'path' | 'isDirectory'>[]>,
) {
  const key = (path: string) => windows ? path.toLowerCase() : path
  const targets = new Map<string, string>()
  const parents = new Map<string, string>()
  for (const path of paths) {
    const relative = resolveWorkspacePath(directory, path, windows)
    if (!relative) continue
    const parent = relative.substring(0, relative.lastIndexOf('/'))
    targets.set(path, key(relative))
    parents.set(key(parent), parent)
  }

  const directories = new Set<string>()
  for (const parent of parents.values()) {
    if (signal.aborted) break
    for (const entry of await list(parent)) {
      if (entry.isDirectory) directories.add(key(entry.path))
    }
  }
  const result = new Set<string>()
  for (const [path, relative] of targets) {
    if (directories.has(relative)) result.add(path)
  }
  return result
}

export function resolveWorkspaceFilePreviewPath(directory: string, path: string, caseInsensitive = false) {
  const inside = resolveWorkspacePath(directory, path, caseInsensitive)
  if (inside) return inside
  if (!path) return

  const windowsPath = isWindowsWorkspacePath(directory) || isWindowsWorkspacePath(path)
  const normalizeSlashes = (value: string) => windowsPath || caseInsensitive ? value.replace(/\\/g, '/') : value
  const target = normalizeSlashes(path)
  const absolute = /^(?:[a-z]:\/|\/)/i.test(target)
  if (!absolute && !directory) return
  const combined = absolute ? target : `${normalizeSlashes(directory).replace(/\/+$/, '')}/${target}`
  const source = normalizeSlashes(combined)
  const volume = source.startsWith('//') && windowsPath
    ? /^\/\/[^/]+\/[^/]+/.exec(source)?.[0]
    : /^(?:[a-z]:)?\//i.exec(source)?.[0]
  if (!volume || (source.startsWith('//') && (!windowsPath || volume === '/'))) return

  const parts: string[] = []
  for (const part of source.slice(volume.length).split('/')) {
    if (!part || part === '.') continue
    if (part === '..') {
      if (parts.pop() === undefined) return
    } else {
      if (/[:\x00-\x1f\x7f]/.test(part)) return
      parts.push(part)
    }
  }
  return parts.length > 0 ? volume.replace(/\/?$/, '/') + parts.join('/') : volume
}

export function isWindowsWorkspacePath(path: string) {
  return /^(?:[a-z]:[\\/]|[\\/]{2}[^\\/]+[\\/][^\\/]+)/i.test(path)
}
