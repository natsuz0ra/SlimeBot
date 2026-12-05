import { apiClient } from '@/api/client'

export const voiceSettingsChanged = 'slimebot:voice-settings-changed'
export const voiceTranscriptionTimeoutMs = 75_000

export type VoiceProvider = 'local'

export interface VoiceOptions {
  microphoneId: string
  microphonePriority: string[]
  gesture: 'both' | 'hold' | 'toggle'
  shortcut: string
  filterSilence: boolean
  preview: boolean
  translate: boolean
  removeFillers: boolean
  vocabulary: { term: string; alias?: string; aliases?: string[] }[]
  prompt: string
  acceleration: string
  idle: 'immediately' | '2min' | '5min' | '10min' | '15min' | '1h' | 'never'
  cleanupEnabled: boolean
  cleanupModel: string
  cleanupInstructions: string
  correctionCue: string
}

export function voiceOptions(options?: Partial<VoiceOptions>): VoiceOptions {
  const merged = {
    microphoneId: '', microphonePriority: [], gesture: 'both', shortcut: 'mod+shift+d', filterSilence: true, preview: true, translate: false,
    removeFillers: false, vocabulary: [], prompt: '', acceleration: 'auto', idle: '5min',
    cleanupEnabled: false, cleanupModel: '', cleanupInstructions: '', correctionCue: '', ...options,
  } as VoiceOptions
  if (!merged.microphonePriority.length && merged.microphoneId) merged.microphonePriority = [merged.microphoneId]
  return merged
}

export interface VoiceStatus {
  enabled: boolean
  provider: VoiceProvider
  model: string
  language: string
  effectiveProvider: 'local'
  effectiveModel: string
  configured: boolean
  revision: string
  options: VoiceOptions
  projectVocabulary: VoiceOptions['vocabulary']
}

export interface UpdateVoiceSettingsPayload {
  enabled?: boolean
  provider?: VoiceProvider
  model?: string
  language?: string
  options?: VoiceOptions
  project?: string
  projectVocabulary?: VoiceOptions['vocabulary']
}

export const voiceAPI = {
  status: async (signal?: AbortSignal, project = '') => (await apiClient.get<VoiceStatus>('/api/voice/status', { signal, params: project ? { project } : undefined })).data,
  updateSettings: async (settings: UpdateVoiceSettingsPayload) =>
    (await apiClient.put<VoiceStatus>('/api/voice/settings', settings)).data,
  async finalize(text: string, revision: string, draft: string, signal: AbortSignal, project = '') {
    return (await apiClient.post<{ text: string }>('/api/voice/finalize', { text, revision, draft, project }, { signal })).data.text
  },
}
