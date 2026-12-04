import { apiClient } from '@/api/client'

export const voiceSettingsChanged = 'slimebot:voice-settings-changed'

export type VoiceProvider = 'auto' | 'openai' | 'browser'

export interface VoiceStatus {
  enabled: boolean
  provider: VoiceProvider
  baseUrl: string
  hasApiKey: boolean
  apiKeyPreview: string
  model: string
  language: string
  effectiveProvider: 'openai' | 'browser' | ''
  effectiveBaseUrl: string
  effectiveModel: string
  configured: boolean
}

export interface UpdateVoiceSettingsPayload {
  enabled?: boolean
  provider?: VoiceProvider
  baseUrl?: string
  apiKey?: string
  clearApiKey?: boolean
  model?: string
  language?: string
}

export interface VoiceTranscribeResult {
  text: string
  provider: 'openai'
  model: string
}

export const voiceAPI = {
  status: async (signal?: AbortSignal) => (await apiClient.get<VoiceStatus>('/api/voice/status', { signal })).data,
  updateSettings: async (settings: UpdateVoiceSettingsPayload) =>
    (await apiClient.put<VoiceStatus>('/api/voice/settings', settings)).data,
  async transcribe(blob: Blob, language?: string, signal?: AbortSignal) {
    const form = new FormData()
    // The backend adds an extension from the file part's media type.
    form.append('file', blob, 'recording')
    if (language) form.append('language', language)
    return (await apiClient.post<VoiceTranscribeResult>('/api/voice/transcribe', form, { signal, timeout: 75_000 })).data
  },
}
