import { isAxiosError } from 'axios'
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { voiceAPI, voiceSettingsChanged, type VoiceStatus } from '@/api/voice'
import { useToast } from '@/composables/useToast'
import { classifyVoicePressAction, pickRecorderMimeType, shouldUseBrowserSpeech } from '@/utils/voiceInput'

type VoiceState = 'idle' | 'recording' | 'transcribing'

interface SpeechResult {
  isFinal: boolean
  0: { transcript: string }
}

interface BrowserSpeech extends EventTarget {
  lang: string
  continuous: boolean
  interimResults: boolean
  onstart: (() => void) | null
  onresult: ((event: { results: ArrayLike<SpeechResult> }) => void) | null
  onerror: ((event: { error: string }) => void) | null
  onend: (() => void) | null
  start(): void
  stop(): void
  abort(): void
}

type SpeechConstructor = new () => BrowserSpeech

interface Recording {
  abort: AbortController
  stream?: MediaStream
  audioContext?: AudioContext
  recorder?: MediaRecorder
  speech?: BrowserSpeech
  timer?: number
  finishTimer?: number
  frame?: number
}

const maxRecordingSeconds = 120
const maxAudioBytes = 25 * 2 ** 20
const silentLevels = [0, 0, 0, 0]

const speechErrors: Record<string, string> = {
  'not-allowed': 'voicePermissionDenied',
  'service-not-allowed': 'voicePermissionDenied',
  'audio-capture': 'voiceMicrophoneMissing',
  'language-not-supported': 'voiceSpeechUnsupported',
  network: 'voiceSpeechNetworkError',
}

const uploadErrors: Record<string, string> = {
  voice_not_configured: 'voiceNotConfigured',
  voice_disabled: 'voiceDisabled',
  voice_browser_only: 'voiceModeChanged',
  voice_empty_audio: 'voiceNoSpeech',
  audio_too_large: 'voiceAudioTooLarge',
}

export function resolveBrowserVoice(status: VoiceStatus) {
  const browser = window as Window & { SpeechRecognition?: SpeechConstructor; webkitSpeechRecognition?: SpeechConstructor }
  const Speech = browser.SpeechRecognition ?? browser.webkitSpeechRecognition
  const desktop = Boolean(window.slimebotDesktop) || /\bElectron\//i.test(navigator.userAgent)
  return shouldUseBrowserSpeech(status, Boolean(Speech), desktop) ? Speech : undefined
}

export function useVoiceInput(onTranscript: (text: string) => void) {
  const { t } = useI18n()
  const toast = useToast()
  const voiceStatus = ref<VoiceStatus | null>(null)
  const state = ref<VoiceState>('idle')
  const elapsedSeconds = ref(0)
  const audioLevels = ref(silentLevels)
  const interimTranscript = ref('')
  let active: Recording | undefined
  let statusRequest: AbortController | undefined
  let statusPromise: Promise<VoiceStatus | null> | undefined
  let pointer: { id: number; startedAt: number; startedRecording: boolean; run?: Recording } | undefined

  function refreshStatus(): Promise<VoiceStatus | null> {
    statusRequest?.abort()
    const request = new AbortController()
    statusRequest = request
    statusPromise = voiceAPI.status(request.signal).then(status => {
      if (request.signal.aborted) return null
      voiceStatus.value = status
      if (!status.enabled) cancel()
      return status
    }).catch(() => null).finally(() => {
      if (statusRequest === request) {
        statusRequest = undefined
        statusPromise = undefined
      }
    })
    return statusPromise
  }

  function releaseAudio(run: Recording) {
    window.cancelAnimationFrame(run.frame ?? 0)
    run.stream?.getTracks().forEach(track => track.stop())
    run.stream = undefined
    if (run.audioContext) void run.audioContext.close().catch(() => {})
    run.audioContext = undefined
  }

  function cancel() {
    const run = active
    if (!run) return
    active = undefined
    pointer = undefined
    state.value = 'idle'
    elapsedSeconds.value = 0
    audioLevels.value = silentLevels
    interimTranscript.value = ''
    window.clearInterval(run.timer)
    window.clearTimeout(run.finishTimer)
    run.abort.abort()
    if (run.recorder && run.recorder.state !== 'inactive') run.recorder.stop()
    if (run.speech) {
      run.speech.onstart = run.speech.onresult = run.speech.onerror = run.speech.onend = null
      run.speech.abort()
    }
    releaseAudio(run)
  }

  function fail(run: Recording, message: string) {
    if (active !== run) return
    cancel()
    toast.error(t(message))
  }

  function complete(run: Recording, transcript: string) {
    if (active !== run) return
    const text = transcript.trim()
    cancel()
    if (text) onTranscript(text)
    else toast.warning(t('voiceNoSpeech'))
  }

  function startTimer(run: Recording) {
    const startedAt = performance.now()
    run.timer = window.setInterval(() => {
      elapsedSeconds.value = Math.floor((performance.now() - startedAt) / 1000)
      if (elapsedSeconds.value >= maxRecordingSeconds) finish()
    }, 125)
  }

  async function acquireAudio(run: Recording) {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
    if (active !== run || state.value !== 'recording') {
      stream.getTracks().forEach(track => track.stop())
      return undefined
    }
    run.stream = stream
    try {
      const context = new AudioContext()
      run.audioContext = context
      const analyser = context.createAnalyser()
      analyser.fftSize = 512
      context.createMediaStreamSource(stream).connect(analyser)
      void context.resume().catch(() => {})
      const samples = new Uint8Array(analyser.fftSize)
      const segment = samples.length / silentLevels.length
      const measure = () => {
        analyser.getByteTimeDomainData(samples)
        audioLevels.value = silentLevels.map((_, bar) => {
          let energy = 0
          for (let i = bar * segment; i < (bar + 1) * segment; i++) {
            const sample = ((samples[i] ?? 128) - 128) / 128
            energy += sample * sample
          }
          return Math.min(1, Math.sqrt(energy / segment) * 5)
        })
        run.frame = window.requestAnimationFrame(measure)
      }
      run.frame = window.requestAnimationFrame(measure)
    } catch {
      // Dictation can continue if the audio meter is unavailable.
    }
    return stream
  }

  function startBrowserSpeech(run: Recording, Speech: SpeechConstructor, language: string) {
    const speech = new Speech()
    run.speech = speech
    speech.continuous = true
    speech.interimResults = true
    if (language.toLowerCase() !== 'auto') speech.lang = language
    let finalText = ''
    speech.onstart = () => {
      if (active !== run || state.value !== 'recording') return
      startTimer(run)
      if (typeof navigator.mediaDevices?.getUserMedia === 'function') void acquireAudio(run).catch(() => {})
    }
    speech.onresult = ({ results }) => {
      if (active !== run) return
      const all = Array.from(results)
      finalText = all.filter(result => result.isFinal).map(result => result[0].transcript).join('')
      interimTranscript.value = all.map(result => result[0].transcript).join('').trim()
    }
    speech.onerror = ({ error }) => {
      if (error === 'no-speech') complete(run, finalText)
      else fail(run, speechErrors[error] ?? 'voiceRecognitionFailed')
    }
    speech.onend = () => complete(run, finalText)
    speech.start()
  }

  async function upload(run: Recording, blob: Blob) {
    releaseAudio(run)
    if (active !== run) return
    if (!blob.size) {
      complete(run, '')
      return
    }
    try {
      const { text } = await voiceAPI.transcribe(blob, undefined, run.abort.signal)
      complete(run, text)
    } catch (error) {
      const code = isAxiosError<{ code?: string }>(error) ? error.response?.data?.code : undefined
      fail(run, (code && uploadErrors[code]) || 'voiceTranscriptionFailed')
    }
  }

  async function startMediaRecorder(run: Recording) {
    if (typeof MediaRecorder === 'undefined' || !navigator.mediaDevices?.getUserMedia) {
      fail(run, 'voiceRecordingUnsupported')
      return
    }
    const stream = await acquireAudio(run)
    if (!stream) return
    const mimeType = pickRecorderMimeType(type => MediaRecorder.isTypeSupported(type))
    const recorder = new MediaRecorder(stream, { ...(mimeType && { mimeType }), audioBitsPerSecond: 64_000 })
    const chunks: Blob[] = []
    let size = 0
    run.recorder = recorder
    recorder.ondataavailable = ({ data }) => {
      if (active !== run || !data.size) return
      size += data.size
      if (size > maxAudioBytes) fail(run, 'voiceAudioTooLarge')
      else chunks.push(data)
    }
    recorder.onerror = () => fail(run, 'voiceRecordingFailed')
    recorder.onstop = () => {
      if (active !== run) return
      markTranscribing(run)
      void upload(run, new Blob(chunks, { type: recorder.mimeType || chunks[0]?.type || mimeType }))
    }
    recorder.start(250)
    startTimer(run)
  }

  async function start() {
    if (active || voiceStatus.value?.enabled === false) return
    const run: Recording = { abort: new AbortController() }
    active = run
    state.value = 'recording'
    try {
      const initialStatus = voiceStatus.value ?? await (statusPromise ?? refreshStatus())
      const status = initialStatus ?? voiceStatus.value ?? await statusPromise
      if (active !== run) return
      if (!status) {
        fail(run, 'voiceStatusFailed')
        return
      }
      const Speech = resolveBrowserVoice(status)
      if (Speech) {
        startBrowserSpeech(run, Speech, status.language)
      } else if (status.provider === 'browser') {
        fail(run, 'voiceSpeechUnsupported')
      } else if (!status.configured) {
        fail(run, 'voiceNotConfigured')
      } else {
        await startMediaRecorder(run)
      }
    } catch (error) {
      switch (error instanceof Error ? error.name : '') {
        case 'NotAllowedError':
        case 'SecurityError':
          fail(run, 'voicePermissionDenied')
          break
        case 'NotFoundError':
        case 'DevicesNotFoundError':
          fail(run, 'voiceMicrophoneMissing')
          break
        default:
          fail(run, 'voiceRecordingFailed')
      }
    }
  }

  function markTranscribing(run: Recording) {
    state.value = 'transcribing'
    interimTranscript.value = ''
    window.clearInterval(run.timer)
    window.cancelAnimationFrame(run.frame ?? 0)
  }

  function finish() {
    const run = active
    if (!run || state.value !== 'recording') return
    if (!run.speech && !run.recorder) {
      complete(run, '')
      return
    }
    markTranscribing(run)
    if (run.speech) {
      releaseAudio(run)
      run.finishTimer = window.setTimeout(() => fail(run, 'voiceRecognitionFailed'), 10_000)
      run.speech.stop()
    } else if (run.recorder && run.recorder.state !== 'inactive') {
      run.recorder.stop()
    }
  }

  function onPointerDown(event: PointerEvent) {
    if (event.button !== 0 || !event.isPrimary || pointer || state.value === 'transcribing') return
    const startedRecording = state.value === 'idle'
    event.preventDefault()
    const button = event.currentTarget as HTMLButtonElement
    button.setPointerCapture(event.pointerId)
    const press = { id: event.pointerId, startedAt: performance.now(), startedRecording, run: active }
    pointer = press
    if (startedRecording) void start()
    press.run = active
  }

  function onPointerUp(event: PointerEvent) {
    const press = pointer
    if (!press || press.id !== event.pointerId) return
    pointer = undefined
    if (press.run === active && (!press.startedRecording || classifyVoicePressAction(performance.now() - press.startedAt) === 'hold')) finish()
  }

  function onPointerCancel(event: PointerEvent) {
    if (pointer?.id !== event.pointerId) return
    const press = pointer
    pointer = undefined
    if (press.startedRecording && press.run === active) cancel()
  }

  function onClick(event: MouseEvent) {
    // Pointer input is handled at press/release. Keyboard and assistive activation use click.
    if (event.detail !== 0) return
    if (state.value === 'recording') finish()
    else if (state.value === 'idle') void start()
  }

  function onEscape(event: KeyboardEvent) {
    if (event.key !== 'Escape' || event.isComposing || state.value !== 'recording') return
    event.preventDefault()
    event.stopPropagation()
    cancel()
  }

  function onFocus() {
    if (!statusPromise) void refreshStatus()
  }

  onMounted(() => {
    void refreshStatus()
    window.addEventListener('focus', onFocus)
    window.addEventListener(voiceSettingsChanged, refreshStatus)
    window.addEventListener('keydown', onEscape, true)
  })
  onUnmounted(() => {
    window.removeEventListener('focus', onFocus)
    window.removeEventListener(voiceSettingsChanged, refreshStatus)
    window.removeEventListener('keydown', onEscape, true)
    statusRequest?.abort()
    cancel()
  })

  return { voiceStatus, state, elapsedSeconds, audioLevels, interimTranscript, cancel, onPointerDown, onPointerUp, onPointerCancel, onClick }
}
