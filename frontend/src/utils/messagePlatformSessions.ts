import type { SessionItem } from '../api/chat'
import { resolvePlatformIcon } from './platformIcons'

export const MESSAGE_PLATFORM_SESSION_ID = 'im-platform-session'
const PREFIX = `${MESSAGE_PLATFORM_SESSION_ID}:`

export function platformFromSessionId(id: string | undefined): string | undefined {
  if (id === MESSAGE_PLATFORM_SESSION_ID) return 'telegram'
  if (!id?.startsWith(PREFIX)) return undefined
  try {
    return decodeURIComponent(id.slice(PREFIX.length).split(':', 1)[0]!) || undefined
  } catch {
    return undefined
  }
}

export function isRoutedPlatformSessionId(id: string): boolean {
  return id.startsWith(PREFIX) && id.includes(':', PREFIX.length)
}

export function isMessagePlatformSessionId(id: string | undefined): boolean {
  return platformFromSessionId(id) !== undefined
}

export function canManageSession(id: string): boolean {
  return !isMessagePlatformSessionId(id) || isRoutedPlatformSessionId(id)
}

function platformBrand(platform: string): string {
  return platform === 'wechat' ? 'weixin' : platform === 'googlechat' ? 'google_chat' : platform
}

export function platformLabel(platform: string, translate: (key: string) => string): string {
  const brand = platformBrand(platform)
  return resolvePlatformIcon(brand) ? translate(`platformGateway.name.${brand}`) : platform
}

export function platformSessionName(id: string, translateOrTelegramLabel: ((key: string) => string) | string, sessionName?: string): string {
  if (isRoutedPlatformSessionId(id) && sessionName) return sessionName
  const platform = platformFromSessionId(id)
  if (!platform) return id
  if (typeof translateOrTelegramLabel === 'string') {
    return platform === 'telegram' ? translateOrTelegramLabel : platform
  }
  return platformLabel(platform, translateOrTelegramLabel)
}

export function platformSessionTitle(id: string, translate: (key: string) => string, sessionName?: string): string {
  const platform = platformFromSessionId(id)
  if (!platform) return id
  const label = platformLabel(platform, translate)
  const platformNames = [platform, platformBrand(platform), label].map(name => name.toLowerCase())
  let title = sessionName?.trim() ?? ''
  const separator = title.indexOf('·')
  if (separator >= 0 && platformNames.includes(title.slice(0, separator).trim().toLowerCase())) {
    title = title.slice(separator + 1).trim()
  }
  const fallback = translate('newSession')
  const defaults = [...platformNames, fallback.toLowerCase(), 'new chat', 'new session', '新会话']
  return title && !defaults.includes(title.toLowerCase()) ? title : fallback
}

export function listPlatformSessions(sessions: SessionItem[]): SessionItem[] {
  return sessions.filter(session => isMessagePlatformSessionId(session.id))
}

export function groupPlatformSessions(sessions: SessionItem[], translate: (key: string) => string) {
  const groups = new Map<string, { platform: string; label: string; sessions: SessionItem[] }>()
  for (const session of listPlatformSessions(sessions)) {
    const platform = platformBrand(platformFromSessionId(session.id)!)
    let group = groups.get(platform)
    if (!group) {
      group = { platform, label: platformLabel(platform, translate), sessions: [] }
      groups.set(platform, group)
    }
    group.sessions.push({ ...session, name: platformSessionTitle(session.id, translate, session.name) })
  }
  return [...groups.values()]
}
