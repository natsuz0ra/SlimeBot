export function resolveShortcutPlatform(platform?: string): string {
  const desktopPlatform = (globalThis as typeof globalThis & {
    slimebotDesktop?: { platform?: string }
  }).slimebotDesktop?.platform
  return platform ?? desktopPlatform ?? (
    typeof navigator !== 'undefined' ? navigator.platform || navigator.userAgent || '' : ''
  )
}

export function detectMacPlatform(platform?: string): boolean {
  const value = resolveShortcutPlatform(platform)
  return value === 'darwin' || /mac|iphone|ipad|ipod/i.test(value)
}
