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

export function voiceShortcutFromEvent(event: KeyboardEvent): string | undefined {
  const key = voiceShortcutKey(event.key)
  if (!key || ['control', 'meta', 'alt', 'shift'].includes(key) || !(event.ctrlKey || event.metaKey || event.altKey)) return
  return [event.ctrlKey || event.metaKey ? 'mod' : '', event.altKey ? 'alt' : '', event.shiftKey ? 'shift' : '', key].filter(Boolean).join('+')
}

export function matchesVoiceShortcut(shortcut: string, event: KeyboardEvent): boolean {
  const parts = shortcut.toLowerCase().split('+').filter(Boolean)
  const key = parts.pop()
  if (!key || key !== voiceShortcutKey(event.key)) return false
  const modifiers = new Set(parts)
  const mod = modifiers.has('mod')
  const ctrl = mod || modifiers.has('ctrl') || modifiers.has('control')
  const meta = mod || modifiers.has('meta') || modifiers.has('cmd')
  return event.ctrlKey === (mod ? event.ctrlKey : ctrl) && event.metaKey === (mod ? event.metaKey : meta) &&
    (mod ? event.ctrlKey || event.metaKey : true) &&
    event.altKey === modifiers.has('alt') && event.shiftKey === modifiers.has('shift')
}

export function voiceShortcutKey(key: string): string {
  const normalized = key.toLowerCase()
  return ({ ' ': 'space', spacebar: 'space', esc: 'escape', control: 'control' } as Record<string, string>)[normalized] ?? normalized
}
