import { detectMacPlatform, resolveShortcutPlatform } from './platform'

export const voicePressThreshold = 350

export function formatRecordingDuration(seconds: number): string {
  const elapsed = Math.max(0, Math.floor(seconds))
  return `${Math.floor(elapsed / 60)}:${String(elapsed % 60).padStart(2, '0')}`
}

const latinWordStart = /^[\p{Script=Latin}\p{N}]/u
const latinPhraseEnd = /[\p{Script=Latin}\p{N}]\p{M}*[.!?,:;)"]*$/u

export function insertTranscriptAtCursor(value: string, selectionStart: number, selectionEnd: number, transcript: string) {
  const start = Math.max(0, Math.min(value.length, selectionStart))
  const end = Math.max(start, Math.min(value.length, selectionEnd))
  const text = transcript.trim()
  if (!text) return { value, caret: start }

  const before = value.slice(0, start)
  const after = value.slice(end)
  const prefix = latinPhraseEnd.test(before) && latinWordStart.test(text) ? ' ' : ''
  const suffix = latinPhraseEnd.test(text) && latinWordStart.test(after) ? ' ' : ''
  const inserted = before + prefix + text
  return { value: inserted + suffix + after, caret: inserted.length }
}

export function classifyVoicePressAction(holdMs: number, thresholdMs = voicePressThreshold): 'toggle' | 'hold' {
  return holdMs >= thresholdMs ? 'hold' : 'toggle'
}

export function voiceShortcutFromEvent(event: KeyboardEvent, isMac = detectMacPlatform()): string | undefined {
  const key = event.key === '+' ? 'plus' : voicePhysicalKey(event)
  if (!key || ['control', 'meta', 'alt', 'shift'].includes(key) || !(event.ctrlKey || event.metaKey || event.altKey)) return
  const primary = isMac ? event.metaKey : event.ctrlKey
  return [
    primary && 'mod',
    isMac && event.ctrlKey && 'ctrl',
    !isMac && event.metaKey && 'meta',
    event.altKey && 'alt',
    event.shiftKey && 'shift',
    key,
  ].filter(Boolean).join('+')
}

export function matchesVoiceShortcut(shortcut: string, event: KeyboardEvent, isMac = detectMacPlatform()): boolean {
  const parts = splitVoiceShortcut(shortcut)
  const key = parts.pop()
  if (!key || (key !== voicePhysicalKey(event) && key !== voiceShortcutKey(event.key))) return false
  const modifiers = new Set(parts)
  const mod = modifiers.has('mod')
  const ctrl = (mod && !isMac) || modifiers.has('ctrl') || modifiers.has('control')
  const meta = (mod && isMac) || modifiers.has('meta') || modifiers.has('cmd')
  return Boolean(event.ctrlKey) === ctrl && Boolean(event.metaKey) === meta &&
    Boolean(event.altKey) === modifiers.has('alt') && Boolean(event.shiftKey) === modifiers.has('shift')
}

export function formatVoiceShortcut(shortcut: string, isMac: boolean): string {
  const labels: Record<string, string> = {
    mod: isMac ? '⌘' : 'Ctrl',
    ctrl: isMac ? '⌃' : 'Ctrl',
    meta: isMac ? '⌘' : /win/i.test(resolveShortcutPlatform()) ? 'Win' : 'Meta',
    alt: isMac ? 'Option' : 'Alt',
    shift: 'Shift',
    space: 'Space',
    plus: '+',
    escape: 'Esc',
    backspace: isMac ? 'Delete' : 'Backspace',
    delete: isMac ? 'Forward Delete' : 'Delete',
  }
  return splitVoiceShortcut(shortcut).map(key =>
    labels[key === 'control' ? 'ctrl' : key === 'cmd' ? 'meta' : key] ?? key.toUpperCase(),
  ).join(' + ')
}

export function splitVoiceShortcut(shortcut: string): string[] {
  const normalized = shortcut.toLowerCase()
  return (normalized.endsWith('++') ? normalized.slice(0, -1) + 'plus' : normalized).split('+').filter(Boolean)
}

const physicalPunctuation: Record<string, string> = {
  Backquote: '\x60', Minus: '-', Equal: '=', BracketLeft: '[', BracketRight: ']', Backslash: '\\',
  Semicolon: ';', Quote: "'", Comma: ',', Period: '.', Slash: '/',
  NumpadAdd: 'plus', NumpadSubtract: '-', NumpadMultiply: '*', NumpadDivide: '/', NumpadDecimal: '.',
}

export function voicePhysicalKey(event: KeyboardEvent): string {
  const code = event.code ?? ''
  const alphanumeric = /^(?:Key|Digit|Numpad)([a-z0-9])$/i.exec(code)?.[1]
  return alphanumeric?.toLowerCase() ?? physicalPunctuation[code] ?? voiceShortcutKey(event.key)
}

export function voiceShortcutReleased(press: KeyboardEvent, release: KeyboardEvent): boolean {
  if (press.code && press.code !== 'Unidentified' && release.code && release.code !== 'Unidentified') {
    if (press.code === release.code) return true
  } else if (voicePhysicalKey(press) === voicePhysicalKey(release)) return true
  switch (voiceShortcutKey(release.key)) {
    case 'control': return press.ctrlKey
    case 'meta': return press.metaKey
    case 'alt': return press.altKey
    case 'shift': return press.shiftKey
    default: return false
  }
}

export function voiceShortcutKey(key: string): string {
  const normalized = key.toLowerCase()
  return ({ ' ': 'space', '+': 'plus', spacebar: 'space', esc: 'escape', control: 'control' } as Record<string, string>)[normalized] ?? normalized
}

export const maxVoiceMicrophones = 16
export const maxVoiceVocabulary = 128

export function validVoiceText(value: string, maxBytes: number, multiline = false): boolean {
  const text = multiline ? value.replace(/[\r\n\t]/g, '') : value
  return new TextEncoder().encode(value).length <= maxBytes && !/\p{Cc}/u.test(text)
}

export async function openVoiceMicrophone(
  devices: MediaDevices, priority: readonly string[], isCurrent: () => boolean = () => true,
): Promise<MediaStream | undefined> {
  let candidates = [...new Set(priority.filter(Boolean))]
  if (candidates.length) {
    try {
      const connected = new Set((await devices.enumerateDevices())
        .filter(device => device.kind === 'audioinput' && device.deviceId).map(device => device.deviceId))
      if (connected.size) candidates = candidates.filter(id => connected.has(id))
    } catch {
      // The preferred devices may still be available after permission is granted.
    }
  }
  for (const id of [...candidates, '']) {
    if (!isCurrent()) return
    try {
      const stream = await devices.getUserMedia({ audio: id ? { deviceId: { exact: id } } : true })
      if (isCurrent()) return stream
      stream.getTracks().forEach(track => track.stop())
      return
    } catch (error) {
      const name = error instanceof Error ? error.name : ''
      if (!id || (name !== 'OverconstrainedError' && name !== 'NotFoundError')) throw error
    }
  }
}
