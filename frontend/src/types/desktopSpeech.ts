import type { VoiceOptions } from '@/api/voice'

export interface SpeechLocalModel {
  id: string
  name: string
  description: string
  filename: string
  size: number
  languages: string[]
  recommended?: boolean
  supportsStreaming: boolean
  supportsTranslation: boolean
  supportsLanguageDetection: boolean
  benchmark?: {
    accuracy?: Record<string, { grade: string; errorPercent: number }>
    secondsPer30s?: { cpu?: number; accelerated?: number }
  }
  state: 'missing' | 'downloading' | 'verifying' | 'installed' | 'failed'
  received: number
  linked: boolean
  sourcePath?: string
}

interface SpeechRunOptions {
  model: string
  language: string
  acceleration: string
  idle: string
  filterSilence: boolean
  translate: boolean
  preview: boolean
  prompt: string
  vocabulary: string[]
}

type SpeechReply<T = object> = (T & { error?: undefined }) | { error: string }

export interface DesktopSpeech {
  catalog: () => Promise<SpeechReply<{
    models: SpeechLocalModel[]
    silenceModel: Pick<SpeechLocalModel, 'id' | 'state' | 'size' | 'received'>
    engineVersion: string
  }>>
  devices: () => Promise<SpeechReply<{ devices: { id: string; name: string }[] }>>
  diagnostics: () => Promise<SpeechReply<{ diagnostics: string }>>
  configure: (options: { idle: VoiceOptions['idle'] }) => Promise<SpeechReply>
  download: (id: string) => Promise<SpeechReply>
  cancelDownload: (id: string) => Promise<SpeechReply>
  link: (id: string, directory: boolean) => Promise<SpeechReply>
  delete: (id: string) => Promise<SpeechReply>
  begin: (id: string, options: SpeechRunOptions) => Promise<SpeechReply<{ streaming: boolean; filtering: boolean; backend: string }>>
  feed: (id: string, pcm: Float32Array) => Promise<SpeechReply<{ committed: string; tentative: string }>>
  finish: (id: string) => Promise<SpeechReply<{ text: string }>>
  cancel: (id: string) => Promise<SpeechReply>
  onModelChanged: (callback: (id: string) => void) => () => void
  onState: (callback: (state: 'idle' | 'recording' | 'transcribing') => void) => () => void
}
