import type { SessionItem } from '@/api/chat'

export interface SessionGroup {
  path: string
  name: string
  sessions: SessionItem[]
}

export function workspaceDirectoryName(path?: string): string {
  const trimmed = path?.trim() ?? ''
  if (!trimmed) return ''
  const clean = trimmed.replace(/[\\/]+$/, '') || trimmed
  return clean.split(/[\\/]/).filter(Boolean).pop() || clean
}

export function groupSessionsByDirectory(sessions: SessionItem[], unclassifiedLabel: string, excludedId = ''): SessionGroup[] {
  const groups = new Map<string, SessionGroup>()
  for (const session of sessions) {
    if (session.id === excludedId) continue
    const path = session.workingDirectory || ''
    if (!groups.has(path)) {
      const name = workspaceDirectoryName(path) || unclassifiedLabel
      groups.set(path, { path, name, sessions: [] })
    }
    groups.get(path)!.sessions.push(session)
  }
  return [...groups.values()].sort((a, b) => a.path === '' ? 1 : b.path === '' ? -1 : 0)
}

/** Sessions with an unsent draft float to the top of their project while everyone else keeps the existing order. */
export function sortDraftsFirst(sessions: SessionItem[], hasDraft?: (id: string) => boolean): SessionItem[] {
  if (!hasDraft) return sessions
  return [...sessions].sort((a, b) => Number(hasDraft(b.id)) - Number(hasDraft(a.id)))
}

export function buildSidebarSessionGroups(
  sessions: SessionItem[],
  unclassifiedLabel: string,
  directoryFilter?: string,
  hasDraft?: (id: string) => boolean,
) {
  const activeSessions = sessions.filter(session => !session.isArchived)
  const directories = groupSessionsByDirectory(activeSessions, unclassifiedLabel)
  const filtered = directoryFilter === undefined ? activeSessions : activeSessions.filter(session => (session.workingDirectory ?? '') === directoryFilter)
  const pinnedSessions = filtered.filter(session => session.isPinned)
    .sort((a, b) => (b.pinnedAt ?? '').localeCompare(a.pinnedAt ?? '') || b.updatedAt.localeCompare(a.updatedAt))
  const directoryGroups = groupSessionsByDirectory(filtered.filter(session => !session.isPinned), unclassifiedLabel)
    .map(group => ({ ...group, sessions: sortDraftsFirst(group.sessions, hasDraft) }))
  const archivedSessions = sessions
    .filter(session => session.isArchived && (directoryFilter === undefined || (session.workingDirectory ?? '') === directoryFilter))
    .sort((a, b) => (b.archivedAt ?? '').localeCompare(a.archivedAt ?? '') || b.updatedAt.localeCompare(a.updatedAt))
  return { directories, pinnedSessions, directoryGroups, archivedSessions }
}
