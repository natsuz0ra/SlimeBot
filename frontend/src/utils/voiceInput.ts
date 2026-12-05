import type { VoiceStatus } from '../api/voice'

export const VOICE_INPUT_ENABLED = false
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

export function pickRecorderMimeType(isTypeSupported: (mime: string) => boolean): string {
  return ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg;codecs=opus'].find(isTypeSupported) ?? ''
}

export function shouldUseBrowserSpeech(
  status: Pick<VoiceStatus, 'provider' | 'configured'> | null,
  hasBrowserSpeech: boolean,
  isDesktopElectron: boolean,
): boolean {
  if (!status || !hasBrowserSpeech) return false
  if (status.provider === 'browser') return true
  return status.provider === 'auto' && !status.configured && !isDesktopElectron
}

export function classifyVoicePressAction(holdMs: number, thresholdMs = voicePressThreshold): 'toggle' | 'hold' {
  return holdMs >= thresholdMs ? 'hold' : 'toggle'
}
