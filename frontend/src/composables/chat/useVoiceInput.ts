import { isAxiosError } from 'axios'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { voiceAPI, voiceOptions, voiceSettingsChanged, voiceTranscriptionTimeoutMs, type VoiceStatus } from '@/api/voice'
import { useToast } from '@/composables/useToast'
import { classifyVoicePressAction } from '@/utils/voiceInput'

type VoiceState = 'idle' | 'recording' | 'transcribing'

interface Recording {
  abort: AbortController
  sessionId: string
  project: string
  stream?: MediaStream
  audioContext?: AudioContext
  worklet?: AudioWorkletNode
  nativeId?: string
  status?: VoiceStatus
  draft?: string
  rawText?: string
  timer?: number
  deadline?: number
  frame?: number
}

const maxRecordingSeconds = 300
const silentLevels = Array<number>(28).fill(0)
const captureStartTimeout = 30_000
const captureFinishTimeout = 10_000

const nativeErrors = new Set([
  'voiceNativeBusy', 'voiceNativeInterrupted', 'voiceNativeModelMissing',
  'voiceNativeInferenceFailed', 'voiceNativeAudioInvalid', 'voiceNativeOperationFailed', 'voiceNativeVADUnavailable',
])

export function useVoiceInput(sessionId: () => string, onTranscript: (text: string) => void, getDraft?: () => string, behavior: {
  postProcess?: boolean
  project?: () => string
  feedback?: 'tooltip'
} = {}) {
  const { t } = useI18n()
  const toast = useToast()
  const voiceStatus = ref<VoiceStatus | null>(null)
  const state = ref<VoiceState>('idle')
  const elapsedSeconds = ref(0)
  const audioLevels = ref(silentLevels)
  const interimTranscript = ref('')
  const feedback = ref<{ key: string; level: 'error' | 'warning' }>()
  const missingModel = ref('')
  const speech = window.slimebotDesktop?.speech
  const blockedReason = computed(() => {
    if (voiceStatus.value?.enabled === false) return 'voiceDisabled'
    if (!speech) return 'voiceLocalDesktopOnly'
    if (!navigator.mediaDevices?.getUserMedia || typeof AudioWorkletNode === 'undefined') return 'voiceRecordingUnsupported'
    if (voiceStatus.value && (!voiceStatus.value.effectiveModel || missingModel.value === voiceStatus.value.effectiveModel)) {
      return 'voiceNotConfigured'
    }
    return ''
  })
  const completionRevision = ref(0)
  const failureRevision = ref(0)
  const cancellationRevision = ref(0)
  const canSkipPostProcessing = ref(false)
  let active: Recording | undefined
  let statusRequest: AbortController | undefined
  let statusPromise: Promise<VoiceStatus | null> | undefined
  let statusProject: string | undefined
  let statusPromiseProject: string | undefined
  let catalogGeneration = 0
  let unsubscribeCatalog: (() => void) | undefined
  let pointer: { id: number; startedAt: number; startedRecording: boolean; run?: Recording } | undefined

  function refreshStatus(): Promise<VoiceStatus | null> {
    statusRequest?.abort()
    const request = new AbortController()
    const project = behavior.project?.() ?? ''
    const runAtRequest = active
    statusRequest = request
    statusPromiseProject = project
    statusPromise = voiceAPI.status(request.signal, project).then(status => {
      if (request.signal.aborted) return null
      const previous = voiceStatus.value
      const previousProject = statusProject
      statusProject = project
      voiceStatus.value = status
      if (previous?.revision !== status.revision) feedback.value = undefined
      if (!status.enabled || (active && active.project !== project) ||
        (runAtRequest && active === runAtRequest && previous?.revision && previousProject === project && previous.revision !== status.revision)) cancelDictation()
      return status
    }).catch(() => {
      if (!request.signal.aborted && !active && behavior.feedback === 'tooltip') {
        feedback.value = { key: 'voiceStatusFailed', level: 'error' }
      }
      if (!request.signal.aborted && statusProject === project) {
        voiceStatus.value = null
        statusProject = undefined
      }
      return null
    }).finally(() => {
      if (statusRequest === request) {
        statusRequest = undefined
        statusPromise = undefined
        statusPromiseProject = undefined
      }
    })
    return statusPromise
  }

  async function refreshModel(model = voiceStatus.value?.effectiveModel) {
    const generation = ++catalogGeneration
    if (model !== missingModel.value) missingModel.value = ''
    if (!model || !speech?.catalog) return
    try {
      const catalog = await speech.catalog()
      if (generation !== catalogGeneration || catalog.error !== undefined) return
      missingModel.value = catalog.models.some(entry => entry.id === model && entry.state === 'installed') ? '' : model
      if (!missingModel.value && feedback.value?.key === 'voiceNativeModelMissing') feedback.value = undefined
    } catch {
      // The engine still validates the model when recording starts.
    }
  }

  function report(key: string, level: 'error' | 'warning') {
    if (behavior.feedback === 'tooltip') feedback.value = { key, level }
    else toast[level](t(key))
  }

  function releaseAudio(run: Recording) {
    window.cancelAnimationFrame(run.frame ?? 0)
    run.stream?.getTracks().forEach(track => track.stop())
    run.stream = undefined
    if (run.worklet) {
      run.worklet.port.onmessage = null
      run.worklet.port.close()
      run.worklet.disconnect()
      run.worklet = undefined
    }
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
    canSkipPostProcessing.value = false
    window.clearInterval(run.timer)
    window.clearTimeout(run.deadline)
    run.abort.abort()
    if (run.nativeId) void window.slimebotDesktop?.speech?.cancel(run.nativeId).catch(() => {})
    releaseAudio(run)
  }

  function cancelDictation() {
    if (!active) return
    cancellationRevision.value++
    cancel()
  }

  function fail(run: Recording, message: string) {
    if (active !== run) return
    failureRevision.value++
    cancel()
    report(message, 'error')
  }

  function complete(run: Recording, transcript: string) {
    if (active !== run) return
    const text = transcript.trim()
    cancel()
    if (run.sessionId !== sessionId()) return
    completionRevision.value++
    if (text) onTranscript(text)
    else report('voiceNoSpeech', 'warning')
  }

  function startTimer(run: Recording) {
    const startedAt = performance.now()
    run.timer = window.setInterval(() => {
      if (active !== run) return
      elapsedSeconds.value = Math.floor((performance.now() - startedAt) / 1000)
      if (elapsedSeconds.value >= maxRecordingSeconds) finish()
    }, 125)
  }

  function setDeadline(run: Recording, ms: number, message: string) {
    window.clearTimeout(run.deadline)
    run.deadline = window.setTimeout(() => fail(run, message), ms)
  }

  async function acquireAudio(run: Recording) {
    const preferences = run.status?.options
    const priority = preferences?.microphonePriority?.length ? preferences.microphonePriority : preferences?.microphoneId ? [preferences.microphoneId] : []
    let device = priority[0] ?? ''
    if (priority.length > 1) {
      try {
        const connected = new Set((await navigator.mediaDevices.enumerateDevices()).filter(item => item.kind === 'audioinput').map(item => item.deviceId))
        device = priority.find(id => connected.has(id)) ?? ''
      } catch {
        // getUserMedia below still reports permission and device failures.
      }
    }
    let stream: MediaStream
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: device ? { deviceId: { exact: device } } : true })
    } catch (error) {
      const name = error instanceof Error ? error.name : ''
      if (!device || (name !== 'OverconstrainedError' && name !== 'NotFoundError')) throw error
      stream = await navigator.mediaDevices.getUserMedia({ audio: true })
    }
    if (active !== run || state.value !== 'recording') {
      stream.getTracks().forEach(track => track.stop())
      return undefined
    }
    run.stream = stream
    for (const track of stream.getAudioTracks?.() ?? stream.getTracks()) {
      track.addEventListener?.('ended', () => {
        if (active === run) fail(run, 'voiceMicrophoneDisconnected')
      }, { once: true })
    }
    try {
      const context = new AudioContext()
      run.audioContext = context
      const analyser = context.createAnalyser()
      analyser.fftSize = 512
      context.createMediaStreamSource(stream).connect(analyser)
      void context.resume().catch(() => {})
      const samples = new Uint8Array(analyser.fftSize)
      let lastMeasurement = -Infinity
      const measure = (now: number) => {
        if (active !== run || state.value !== 'recording') return
        if (now - lastMeasurement >= 65) {
          lastMeasurement = now
          analyser.getByteTimeDomainData(samples)
          let energy = 0
          for (const value of samples) {
            const sample = (value - 128) / 128
            energy += sample * sample
          }
          const level = Math.min(1, Math.sqrt(energy / samples.length) * 5)
          audioLevels.value = [...audioLevels.value.slice(1), level]
        }
        run.frame = window.requestAnimationFrame(measure)
      }
      run.frame = window.requestAnimationFrame(measure)
    } catch {
      // Dictation can continue if the audio meter is unavailable.
    }
    return stream
  }

  async function completeCapturedText(run: Recording, text: string) {
    if (active !== run) return
    const { revision, options, projectVocabulary } = run.status ?? {}
    if (behavior.postProcess === false || !text.trim() || !revision || !(options?.cleanupEnabled || options?.removeFillers || options?.vocabulary.length || projectVocabulary?.length)) {
      complete(run, text)
      return
    }
    markTranscribing(run)
    run.rawText = text
    canSkipPostProcessing.value = true
    setDeadline(run, voiceTranscriptionTimeoutMs, 'voiceTranscriptionTimeout')
    try {
      complete(run, await voiceAPI.finalize(text, revision, run.draft ?? '', run.abort.signal, run.project))
    } catch (error) {
      if (active !== run) return
      if (isAxiosError(error) && error.response?.status === 409) fail(run, 'voiceModeChanged')
      else {
        complete(run, text)
        report('voiceCleanupFailed', 'warning')
      }
    }
  }

  async function startPcm(run: Recording, status: VoiceStatus) {
    const speech = window.slimebotDesktop?.speech
    if (!speech) return fail(run, 'voiceLocalDesktopOnly')
    if (!status.effectiveModel) return fail(run, 'voiceNativeModelMissing')
    if (!navigator.mediaDevices?.getUserMedia || typeof AudioWorkletNode === 'undefined') return fail(run, 'voiceRecordingUnsupported')
    const stream = await acquireAudio(run)
    if (!stream) return
    const context = run.audioContext
    if (!context) return fail(run, 'voiceRecordingUnsupported')
    await context.audioWorklet.addModule(new URL('../../utils/voicePcmProcessor.js?no-inline', import.meta.url).href)
    if (active !== run) return
    const options = voiceOptions(status.options)
    const seenWords = new Set<string>()
    const recognitionVocabulary = [...status.projectVocabulary, ...options.vocabulary]
      .map(word => word.term).filter(term => {
        const key = term.toLocaleLowerCase()
        if (seenWords.has(key)) return false
        seenWords.add(key)
        return true
      }).slice(0, 128)
    const id = crypto.randomUUID()
    run.nativeId = id
    let samples = 0
    let queue = Promise.resolve()
    const nativeFailure = (error: unknown) => {
      const message = error instanceof Error ? error.message : ''
      fail(run, nativeErrors.has(message) ? message : 'voiceNativeInferenceFailed')
    }
    queue = speech.begin(id, {
      model: status.effectiveModel, language: status.language, acceleration: options.acceleration,
      idle: options.idle, filterSilence: options.filterSilence, translate: options.translate, preview: options.preview,
      prompt: options.prompt, vocabulary: recognitionVocabulary,
    }).then(result => {
      if ('error' in result) throw new Error(result.error)
      if (active === run && options.filterSilence && result.filtering === false) report('voiceNativeVADUnavailable', 'warning')
      if (active === run && state.value === 'recording') window.clearTimeout(run.deadline)
    }).catch(nativeFailure)
    const worklet = new AudioWorkletNode(context, 'slimebot-speech-pcm', { numberOfInputs: 1, numberOfOutputs: 1, outputChannelCount: [1] })
    run.worklet = worklet
    worklet.onprocessorerror = () => fail(run, 'voiceRecordingFailed')
    worklet.port.onmessage = ({ data }: MessageEvent<Float32Array | null>) => {
      if (active !== run) return
      if (data === null) {
        releaseAudio(run)
        if (!samples) return complete(run, '')
        setDeadline(run, voiceTranscriptionTimeoutMs, 'voiceTranscriptionTimeout')
        void queue.then(async () => {
          if (active !== run) return
          const result = await speech.finish(id)
          if (result.error !== undefined) throw new Error(result.error)
          await completeCapturedText(run, result.text)
        }).catch(nativeFailure)
        return
      }
      const frame = data.subarray(0, Math.max(0, Math.min(data.length, 16000 * maxRecordingSeconds - samples)))
      samples += frame.length
      if (!frame.length) return
      queue = queue.then(async () => {
        if (active !== run) return
        const result = await speech.feed(id, frame)
        if (result.error !== undefined) throw new Error(result.error)
        if (active === run && options.preview && state.value === 'recording') {
          interimTranscript.value = [result.committed, result.tentative].filter(Boolean).join(' ')
        }
      }).catch(nativeFailure)
    }
    context.createMediaStreamSource(stream).connect(worklet)
    // The processor produces silence. Keeping an output drives the capture graph.
    worklet.connect(context.destination)
    startTimer(run)
  }

  function onVoiceSettingsChanged() {
    cancelDictation()
    void refreshStatus()
  }

  async function start() {
    if (active || voiceStatus.value?.enabled === false) return
    feedback.value = undefined
    const run: Recording = { abort: new AbortController(), sessionId: sessionId(), project: behavior.project?.() ?? '' }
    active = run
    state.value = 'recording'
    setDeadline(run, captureStartTimeout, 'voiceCaptureTimeout')
    try {
      let status: VoiceStatus | null | undefined
      const pending = statusPromiseProject === run.project ? statusPromise : undefined
      if (pending) status = await pending
      else if (statusProject === run.project) status = voiceStatus.value ?? undefined
      else status = await refreshStatus() ?? undefined
      if (active !== run) return
      if (!status) {
        fail(run, 'voiceStatusFailed')
        return
      }
      if (!status.enabled) {
        cancel()
        return
      }
      run.status = status
      if (status.options?.cleanupEnabled) run.draft = getDraft?.().slice(-500)
      await startPcm(run, status)
    } catch (error) {
      switch (error instanceof Error ? error.name : '') {
        case 'NotAllowedError':
        case 'SecurityError':
          fail(run, 'voicePermissionDenied')
          break
        case 'NotFoundError':
        case 'DevicesNotFoundError':
        case 'OverconstrainedError':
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
    if (!run.worklet) {
      complete(run, '')
      return
    }
    markTranscribing(run)
    setDeadline(run, captureFinishTimeout, 'voiceRecordingFailed')
    try {
      run.worklet.port.postMessage('finish')
    } catch {
      fail(run, 'voiceRecordingFailed')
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
    const gesture = voiceStatus.value?.options?.gesture ?? 'both'
    if (press.run === active && (!press.startedRecording || gesture === 'hold' ||
      (gesture === 'both' && classifyVoicePressAction(performance.now() - press.startedAt) === 'hold'))) finish()
  }

  function onPointerCancel(event: PointerEvent) {
    if (pointer?.id !== event.pointerId) return
    const press = pointer
    pointer = undefined
    if (state.value === 'recording' && press.startedRecording && press.run === active) cancelDictation()
  }

  function onClick(event: MouseEvent) {
    // Pointer input is handled at press/release. Keyboard and assistive activation use click.
    if (event.detail !== 0) return
    toggle()
  }

  function toggle() {
    if (state.value === 'recording') finish()
    else if (state.value === 'idle') void start()
  }

  function skipPostProcessing() {
    const run = active
    if (!run || run.rawText === undefined || !canSkipPostProcessing.value) return
    complete(run, run.rawText)
  }

  function onEscape(event: KeyboardEvent) {
    if (event.key !== 'Escape' || event.isComposing || !active) return
    event.preventDefault()
    event.stopPropagation()
    cancelDictation()
  }

  function onFocus() {
    if (!statusPromise) void refreshStatus()
    if (behavior.feedback === 'tooltip') void refreshModel()
  }

  watch(sessionId, cancel, { flush: 'sync' })
  if (behavior.feedback === 'tooltip') {
    watch(() => voiceStatus.value?.effectiveModel, model => { void refreshModel(model) })
  }

  onMounted(() => {
    void refreshStatus()
    window.addEventListener('focus', onFocus)
    window.addEventListener(voiceSettingsChanged, onVoiceSettingsChanged)
    window.addEventListener('keydown', onEscape, true)
    if (behavior.feedback === 'tooltip') {
      unsubscribeCatalog = speech?.onModelChanged?.(id => {
        if (id === voiceStatus.value?.effectiveModel) void refreshModel(id)
      })
    }
  })
  onUnmounted(() => {
    window.removeEventListener('focus', onFocus)
    window.removeEventListener(voiceSettingsChanged, onVoiceSettingsChanged)
    window.removeEventListener('keydown', onEscape, true)
    statusRequest?.abort()
    catalogGeneration++
    unsubscribeCatalog?.()
    cancel()
  })

  return { voiceStatus, state, elapsedSeconds, audioLevels, interimTranscript,
    blockedReason, feedback, completionRevision, failureRevision, cancellationRevision, canSkipPostProcessing,
    cancel: cancelDictation, finish, skipPostProcessing, onPointerDown, onPointerUp, onPointerCancel, onClick, toggle }
}
