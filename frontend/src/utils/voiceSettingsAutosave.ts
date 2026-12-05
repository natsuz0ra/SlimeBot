import type { UpdateVoiceSettingsPayload, VoiceOptions } from '@/api/voice'

export interface VoiceSettingsSnapshot {
  enabled: boolean
  model: string
  language: string
  options: VoiceOptions
  projectVocabulary?: VoiceOptions['vocabulary']
}

export function voiceSettingsChanges(previous: VoiceSettingsSnapshot, next: VoiceSettingsSnapshot): UpdateVoiceSettingsPayload {
  const changes: UpdateVoiceSettingsPayload = {}
  if (previous.enabled !== next.enabled) changes.enabled = next.enabled
  if (previous.model !== next.model) changes.model = next.model
  if (previous.language !== next.language) changes.language = next.language
  if (JSON.stringify(previous.options) !== JSON.stringify(next.options)) changes.options = next.options
  if (JSON.stringify(previous.projectVocabulary) !== JSON.stringify(next.projectVocabulary)) changes.projectVocabulary = next.projectVocabulary
  return changes
}

let pending = Promise.resolve()

export function queueVoiceSettingsSave(save: () => Promise<void>) {
  const operation = pending.then(save)
  pending = operation.catch(() => {})
  return operation
}

export function waitForVoiceSettingsSaves() {
  return pending
}
