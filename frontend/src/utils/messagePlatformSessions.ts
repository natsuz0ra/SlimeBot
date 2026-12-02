import type { SessionItem } from '../api/chat'
import type { MessagePlatformConfig } from '../types/settings'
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

export function platformSessionName(id: string, translateOrTelegramLabel: ((key: string) => string) | string, sessionName?: string): string {
  if (isRoutedPlatformSessionId(id) && sessionName) return sessionName
  const platform = platformFromSessionId(id)
  if (!platform) return id
  if (typeof translateOrTelegramLabel === 'string') {
    return platform === 'telegram' ? translateOrTelegramLabel : platform
  }
  const brand = platform === 'wechat' ? 'weixin' : platform === 'googlechat' ? 'google_chat' : platform
  return resolvePlatformIcon(brand) ? translateOrTelegramLabel(`platformGateway.name.${brand}`) : platform
}

export function listPlatformSessions(
  sessions: SessionItem[],
  configuredPlatforms: Pick<MessagePlatformConfig, 'platform' | 'displayName' | 'isEnabled'>[] = [],
): SessionItem[] {
  const platformSessions = sessions.filter((session) => isMessagePlatformSessionId(session.id))
  const existing = new Set(platformSessions.map(session => platformFromSessionId(session.id)))
  for (const config of configuredPlatforms) {
    if (!config.isEnabled || existing.has(config.platform)) continue
    const id = config.platform === 'telegram' ? MESSAGE_PLATFORM_SESSION_ID : PREFIX + encodeURIComponent(config.platform)
    platformSessions.push({ id, name: config.displayName, updatedAt: '' })
    existing.add(config.platform)
  }
  if (!configuredPlatforms.length && !existing.has('telegram')) {
    platformSessions.unshift({ id: MESSAGE_PLATFORM_SESSION_ID, name: 'telegram', updatedAt: '' })
  }
  return platformSessions
}
