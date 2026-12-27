import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { after, before, test, type TestContext } from 'node:test'
import { createRenderer, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { createServer, type ViteDevServer } from 'vite'
import type { VoiceStatus } from '../src/api/voice'

let server: ViteDevServer
let voiceAPI: typeof import('../src/api/voice').voiceAPI
let useVoiceInput: typeof import('../src/composables/chat/useVoiceInput').useVoiceInput
let toastState: typeof import('../src/composables/useToast').toastState

before(async () => {
  server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: 'custom' })
  const api = await server.ssrLoadModule('/src/api/voice.ts')
  const composable = await server.ssrLoadModule('/src/composables/chat/useVoiceInput.ts')
  voiceAPI = api.voiceAPI
  useVoiceInput = composable.useVoiceInput
  ;({ toastState } = await server.ssrLoadModule('/src/composables/useToast.ts'))
})
after(async () => { await server?.close() })

const initialStatus: VoiceStatus = {
  enabled: true, provider: 'local', model: 'moonshine-tiny', language: 'zh', effectiveProvider: 'local',
  effectiveModel: 'moonshine-tiny', configured: true, revision: 'revision-a', projectVocabulary: [],
  options: {
    microphoneId: '', microphonePriority: [], gesture: 'both', shortcut: 'mod+shift+d', filterSilence: true, preview: true, translate: false,
    removeFillers: false, vocabulary: [], prompt: '', acceleration: 'auto', idle: '5min',
    cleanupEnabled: false, cleanupModel: '', cleanupInstructions: '', correctionCue: '',
  },
}
const flush = () => new Promise<void>(resolve => setImmediate(resolve))

function mountVoice(t: TestContext, voiceStatus: () => VoiceStatus | Promise<VoiceStatus>, windowProperties = {}, behavior: Parameters<typeof useVoiceInput>[3] = {}) {
  const browser = Object.assign(new EventTarget(), {
    document: { hidden: true },
    setInterval: () => 1, clearInterval: () => {},
    setTimeout: (callback: () => void, delay: number) => { if (delay === 0) queueMicrotask(callback); return 2 },
    clearTimeout: () => {},
    requestAnimationFrame: () => 1, cancelAnimationFrame: () => {},
  }, windowProperties)
  const statusProjects: Array<string | undefined> = []
  t.mock.method(voiceAPI, 'status', async (_signal, project) => {
    statusProjects.push(project)
    return voiceStatus()
  })
  const saved = Object.getOwnPropertyDescriptor(globalThis, 'window')
  Object.defineProperty(globalThis, 'window', { configurable: true, value: browser })
  const renderer = createRenderer({
    createComment: () => ({}), createElement: () => ({}), createText: () => ({}),
    setText: () => {}, setElementText: () => {}, insert: () => {}, remove: () => {}, patchProp: () => {},
    parentNode: () => null, nextSibling: () => null,
  })
  let capture!: ReturnType<typeof useVoiceInput>
  const transcripts: string[] = []
  const sessionId = ref('a')
  const app = renderer.createApp({
    setup() {
      capture = useVoiceInput(() => sessionId.value, text => transcripts.push(text), undefined, behavior)
      return () => null
    },
  })
  app.use(createI18n({ legacy: false, locale: 'en', missingWarn: false, messages: { en: {} } }))
  app.mount({})
  t.after(() => {
    app.unmount()
    if (saved) Object.defineProperty(globalThis, 'window', saved)
    else Reflect.deleteProperty(globalThis, 'window')
  })
  return { capture, transcripts, browser, sessionId, statusProjects }
}

function installNativeAudio(t: TestContext) {
  let current: MockWorklet
  class MockWorklet {
    port = {
      onmessage: null as ((event: { data: Float32Array | null }) => void) | null,
      close() {},
      postMessage: (message: string) => { if (message === 'finish') this.port.onmessage?.({ data: null }) },
    }
    constructor() { current = this }
    connect() {}
    disconnect() {}
  }
  class MockAudioContext {
    audioWorklet = { addModule: async () => {} }
    destination = {}
    createAnalyser() { return { fftSize: 512, getByteTimeDomainData() {} } }
    createMediaStreamSource() { return { connect() {} } }
    resume() { return Promise.resolve() }
    close() { return Promise.resolve() }
  }
  Object.defineProperty(globalThis, 'AudioContext', { configurable: true, value: MockAudioContext })
  Object.defineProperty(globalThis, 'AudioWorkletNode', { configurable: true, value: MockWorklet })
  t.after(() => {
    Reflect.deleteProperty(globalThis, 'AudioContext')
    Reflect.deleteProperty(globalThis, 'AudioWorkletNode')
  })
  return { worklet: () => current! }
}

test('recording state and waveform are ready before the first paint and audio startup is cancellable', async t => {
  const frames: FrameRequestCallback[] = []
  const afterFrame: Array<() => void> = []
  const getUserMedia = t.mock.fn(async () => ({ getTracks: () => [{ stop() {} }] }))
  t.mock.getter(globalThis, 'navigator', () => ({ mediaDevices: { getUserMedia } }) as unknown as Navigator)
  installNativeAudio(t)
  const speech = { begin: t.mock.fn(async () => ({})), cancel: async () => ({}) }
  const { capture } = mountVoice(t, () => initialStatus, {
    document: { hidden: false },
    requestAnimationFrame: (callback: FrameRequestCallback) => frames.push(callback),
    setTimeout: (callback: () => void, delay: number) => delay === 0 ? afterFrame.push(callback) : 0,
    slimebotDesktop: { speech },
  })
  await flush()

  capture.toggle()
  assert.equal(capture.state.value, 'recording')
  assert.deepEqual(capture.audioLevels.value, Array(12).fill(0))
  assert.equal(getUserMedia.mock.callCount(), 0)
  frames.shift()!(0)
  assert.equal(getUserMedia.mock.callCount(), 0)
  capture.cancel()
  afterFrame.shift()!()
  await flush()
  assert.equal(getUserMedia.mock.callCount(), 0)

  capture.toggle()
  frames.shift()!(0)
  afterFrame.shift()!()
  await flush()
  assert.equal(getUserMedia.mock.callCount(), 1)
  assert.equal(speech.begin.mock.callCount(), 1)
})

test('native PCM streams previews and completes cleanup even without the optional silence model', async t => {
  const stopTrack = t.mock.fn()
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop: stopTrack }] }) },
  }) as unknown as Navigator)
  const audio = installNativeAudio(t)
  const speech = {
    begin: t.mock.fn(async () => ({ filtering: false })),
    feed: t.mock.fn(async () => ({ committed: '本地', tentative: '预览' })),
    finish: t.mock.fn(async () => ({ text: 'Um, local transcript' })),
    cancel: t.mock.fn(async () => ({})),
  }
  const finalize = t.mock.method(voiceAPI, 'finalize', async () => 'local transcript')
  const status = { ...initialStatus, projectVocabulary: [{ term: 'ProjectWord' }], options: { ...initialStatus.options, removeFillers: true, vocabulary: [{ term: 'SharedWord' }] } }
  const { capture, transcripts } = mountVoice(t, () => status, { slimebotDesktop: { speech } })
  await flush()

  capture.toggle()
  await flush(); await flush()
  assert.equal(capture.state.value, 'recording')
  assert.equal(speech.begin.mock.callCount(), 1)
  assert.equal(toastState.items.at(-1)?.message, 'voiceNativeVADUnavailable')
  assert.deepEqual(speech.begin.mock.calls[0].arguments[1].vocabulary, ['ProjectWord', 'SharedWord'])
  audio.worklet().port.onmessage?.({ data: new Float32Array(160).fill(0.25) })
  await flush()
  assert.equal(capture.interimTranscript.value, '本地 预览')

  capture.toggle()
  await flush(); await flush()
  assert.equal(capture.state.value, 'idle')
  assert.deepEqual(transcripts, ['local transcript'])
  assert.equal(finalize.mock.calls[0].arguments[1], 'revision-a')
  assert.equal(stopTrack.mock.callCount(), 1)
})

test('microphone priority selects the first connected preferred input', async t => {
  const constraints: MediaStreamConstraints[] = []
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: {
      enumerateDevices: async () => [{ kind: 'audioinput', deviceId: 'mic-a' }, { kind: 'audioinput', deviceId: 'mic-b' }],
      getUserMedia: async (options: MediaStreamConstraints) => {
        constraints.push(options)
        return { getTracks: () => [{ stop() {} }] }
      },
    },
  }) as unknown as Navigator)
  installNativeAudio(t)
  const speech = {
    begin: async () => ({}), feed: async () => ({ committed: '', tentative: '' }),
    finish: async () => ({ text: '' }), cancel: async () => ({}),
  }
  const status = { ...initialStatus, options: { ...initialStatus.options, microphonePriority: ['mic-b', 'mic-a'] } }
  const { capture } = mountVoice(t, () => status, { slimebotDesktop: { speech } })
  await flush()
  capture.toggle()
  await flush(); await flush()
  assert.deepEqual(constraints[0], { audio: { deviceId: { exact: 'mic-b' } } })
  capture.cancel()
})

test('raw transcription can skip a pending language-model cleanup', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  const audio = installNativeAudio(t)
  const speech = {
    begin: async () => ({}), feed: async () => ({ committed: '', tentative: '' }),
    finish: async () => ({ text: 'Um, raw transcript' }), cancel: async () => ({}),
  }
  let resolveCleanup!: (text: string) => void
  const cleanup = new Promise<string>(resolve => { resolveCleanup = resolve })
  t.mock.method(voiceAPI, 'finalize', async () => cleanup)
  const status = { ...initialStatus, options: { ...initialStatus.options, removeFillers: true } }
  const { capture, transcripts } = mountVoice(t, () => status, { slimebotDesktop: { speech } })
  await flush()
  capture.toggle(); await flush(); await flush()
  audio.worklet().port.onmessage?.({ data: new Float32Array(160) }); await flush()
  capture.toggle(); await flush(); await flush()
  assert.equal(capture.canSkipPostProcessing.value, true)
  capture.skipPostProcessing()
  assert.deepEqual(transcripts, ['Um, raw transcript'])
  resolveCleanup('cleaned transcript'); await flush()
  assert.deepEqual(transcripts, ['Um, raw transcript'])
})

test('project-only dictionaries trigger post-processing', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  const audio = installNativeAudio(t)
  const speech = {
    begin: async () => ({}), feed: async () => ({ committed: '', tentative: '' }),
    finish: async () => ({ text: 'slim bot' }), cancel: async () => ({}),
  }
  const finalize = t.mock.method(voiceAPI, 'finalize', async () => 'SlimeBot')
  const status = { ...initialStatus, projectVocabulary: [{ term: 'SlimeBot', aliases: ['slim bot'] }] }
  const { capture, transcripts } = mountVoice(t, () => status, { slimebotDesktop: { speech } }, { project: () => 'G:/work/a' })
  await flush()
  capture.toggle(); await flush(); await flush()
  audio.worklet().port.onmessage?.({ data: new Float32Array(160) }); await flush()
  capture.toggle(); await flush(); await flush()
  assert.equal(finalize.mock.callCount(), 1)
  assert.equal(finalize.mock.calls[0].arguments[4], 'G:/work/a')
  assert.deepEqual(transcripts, ['SlimeBot'])
})

test('project changes refresh status before the next recording', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  installNativeAudio(t)
  const speech = {
    begin: t.mock.fn(async () => ({})), feed: async () => ({ committed: '', tentative: '' }),
    finish: async () => ({ text: '' }), cancel: async () => ({}),
  }
  let project = 'G:/work/a'
  const status = () => ({ ...initialStatus, revision: project, projectVocabulary: [{ term: project }] })
  const { capture, statusProjects } = mountVoice(t, status, { slimebotDesktop: { speech } }, { project: () => project })
  await flush()
  project = 'G:/work/b'
  capture.toggle(); await flush()
  for (let attempt = 0; attempt < 10 && speech.begin.mock.callCount() === 0; attempt++) await flush()
  assert.equal(statusProjects.at(-1), project)
  assert.deepEqual(speech.begin.mock.calls[0].arguments[1].vocabulary, [project])
  capture.cancel()
})

test('native startup failure advances the failure outcome revision', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  installNativeAudio(t)
  const speech = {
    begin: async () => ({ error: 'voiceNativeInferenceFailed' }), feed: async () => ({}),
    finish: async () => ({ text: '' }), cancel: async () => ({}),
  }
  const { capture } = mountVoice(t, () => initialStatus, { slimebotDesktop: { speech } })
  await flush()
  capture.toggle(); await flush(); await flush()
  assert.equal(capture.failureRevision.value, 1)
  assert.equal(capture.completionRevision.value, 0)
})

test('a recording started during settings refresh waits for the new configuration', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  installNativeAudio(t)
  const speech = {
    begin: t.mock.fn(async () => ({})), feed: async () => ({ committed: '', tentative: '' }),
    finish: async () => ({ text: '' }), cancel: async () => ({}),
  }
  let refreshing = false
  let resolveRefresh!: (status: VoiceStatus) => void
  const refreshed = { ...initialStatus, effectiveModel: 'moonshine-small', revision: 'revision-b' }
  const { capture, browser } = mountVoice(t, () => refreshing
    ? new Promise<VoiceStatus>(resolve => { resolveRefresh = resolve })
    : initialStatus, { slimebotDesktop: { speech } })
  await flush()
  refreshing = true
  browser.dispatchEvent(new Event('slimebot:voice-settings-changed'))
  capture.toggle(); await flush()
  assert.equal(speech.begin.mock.callCount(), 0)
  resolveRefresh(refreshed)
  for (let attempt = 0; attempt < 10 && speech.begin.mock.callCount() === 0; attempt++) await flush()
  assert.equal(capture.state.value, 'recording')
  assert.equal(speech.begin.mock.calls[0].arguments[1].model, 'moonshine-small')
  capture.cancel()
})

test('explicit cancellation advances its outcome revision and discards late native results', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  const audio = installNativeAudio(t)
  let resolveFinish!: (result: { text: string }) => void
  const speech = {
    begin: async () => ({}), feed: async () => ({ committed: '', tentative: '' }),
    finish: async () => new Promise<{ text: string }>(resolve => { resolveFinish = resolve }),
    cancel: async () => ({}),
  }
  const { capture, transcripts } = mountVoice(t, () => initialStatus, { slimebotDesktop: { speech } })
  await flush()
  capture.toggle(); await flush(); await flush()
  audio.worklet().port.onmessage?.({ data: new Float32Array(160) }); await flush()
  capture.toggle(); await flush()
  capture.cancel()
  assert.equal(capture.cancellationRevision.value, 1)
  assert.equal(capture.completionRevision.value, 0)
  resolveFinish({ text: 'stale' }); await flush()
  assert.deepEqual(transcripts, [])
})

test('native initialization remains bounded by the capture startup deadline', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  installNativeAudio(t)
  const timeouts: Array<() => void> = []
  const speech = {
    begin: t.mock.fn(async () => new Promise<Record<string, never>>(() => {})),
    feed: async () => ({ committed: '', tentative: '' }), finish: async () => ({ text: '' }), cancel: async () => ({}),
  }
  const { capture } = mountVoice(t, () => initialStatus, {
    setTimeout: (callback: () => void, delay: number) => {
      if (delay === 0) { queueMicrotask(callback); return 0 }
      return timeouts.push(callback)
    },
    slimebotDesktop: { speech },
  })
  await flush()
  capture.toggle()
  for (let attempt = 0; attempt < 10 && speech.begin.mock.callCount() === 0; attempt++) await flush()
  assert.equal(speech.begin.mock.callCount(), 1)
  assert.equal(timeouts.length, 1)
  timeouts[0]!()
  assert.equal(capture.state.value, 'idle')
  assert.equal(capture.failureRevision.value, 1)
})

test('session changes and settings changes cancel native work and discard late results', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  const audio = installNativeAudio(t)
  let resolveFinish!: (result: { text: string }) => void
  const speech = {
    begin: async () => ({}), feed: async () => ({ committed: '', tentative: '' }),
    finish: t.mock.fn(async () => new Promise<{ text: string }>(resolve => { resolveFinish = resolve })),
    cancel: t.mock.fn(async () => ({})),
  }
  let status = initialStatus
  const { capture, transcripts, browser, sessionId } = mountVoice(t, () => status, { slimebotDesktop: { speech } })
  await flush()
  capture.toggle(); await flush(); await flush()
  audio.worklet().port.onmessage?.({ data: new Float32Array(160) }); await flush()
  capture.toggle(); await flush()
  assert.equal(capture.state.value, 'transcribing')
  sessionId.value = 'b'
  assert.equal(speech.cancel.mock.callCount(), 1)
  resolveFinish({ text: 'stale result' }); await flush()
  assert.deepEqual(transcripts, [])
  assert.equal(capture.state.value, 'idle')

  sessionId.value = 'a'
  capture.toggle(); await flush(); await flush()
  status = { ...status, revision: 'revision-b' }
  browser.dispatchEvent(new Event('slimebot:voice-settings-changed'))
  await flush()
  assert.equal(capture.state.value, 'idle')
  assert.equal(speech.cancel.mock.callCount(), 2)
})

test('composer reports uninstalled models and microphone denial in its tooltip without a toast', async t => {
  const getUserMedia = t.mock.fn(async () => { throw new DOMException('Access denied', 'NotAllowedError') })
  t.mock.getter(globalThis, 'navigator', () => ({ mediaDevices: { getUserMedia } }) as unknown as Navigator)
  installNativeAudio(t)
  let installed = false
  let modelChanged: ((id: string) => void) | undefined
  const speech = {
    begin: t.mock.fn(),
    catalog: async () => ({ models: [{ id: initialStatus.effectiveModel, state: installed ? 'installed' : 'missing' }] }),
    onModelChanged(callback: (id: string) => void) {
      modelChanged = callback
      return () => { modelChanged = undefined }
    },
  }
  const toastCount = toastState.items.length
  const { capture } = mountVoice(t, () => initialStatus, { slimebotDesktop: { speech } }, { feedback: 'tooltip' })
  await flush(); await flush()
  assert.equal(capture.blockedReason.value, 'voiceNotConfigured')
  assert.equal(getUserMedia.mock.callCount(), 0)

  installed = true
  modelChanged?.(initialStatus.effectiveModel)
  await flush()
  assert.equal(capture.blockedReason.value, '')
  capture.toggle(); await flush()
  assert.deepEqual(capture.feedback.value, { key: 'voicePermissionDenied', level: 'error' })
  assert.equal(toastState.items.length, toastCount)
  assert.equal(speech.begin.mock.callCount(), 0)
})

test('releasing the original microphone press completes hold-to-record', async t => {
  t.mock.getter(globalThis, 'navigator', () => ({
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) },
  }) as unknown as Navigator)
  const audio = installNativeAudio(t)
  const speech = {
    begin: async () => ({}), feed: async () => ({ committed: '', tentative: '' }),
    finish: async () => ({ text: 'voice result' }), cancel: async () => ({}),
  }
  const status: VoiceStatus = { ...initialStatus, options: { ...initialStatus.options, gesture: 'hold' } }
  const { capture, transcripts } = mountVoice(t, () => status, { slimebotDesktop: { speech } })
  await flush()
  const setPointerCapture = t.mock.fn()
  const event = { button: 0, isPrimary: true, pointerId: 7, preventDefault() {}, currentTarget: { setPointerCapture } } as unknown as PointerEvent
  capture.onPointerDown(event)
  await flush(); await flush()
  assert.equal(capture.state.value, 'recording')
  assert.equal(setPointerCapture.mock.callCount(), 1)
  audio.worklet().port.onmessage?.({ data: new Float32Array(160) })
  capture.onPointerUp(event)
  await flush(); await flush()
  assert.equal(capture.state.value, 'idle')
  assert.deepEqual(transcripts, ['voice result'])
})

test('voice implementation has no browser speech or audio upload fallback', () => {
  const composable = readFileSync(new URL('../src/composables/chat/useVoiceInput.ts', import.meta.url), 'utf8')
  const api = readFileSync(new URL('../src/api/voice.ts', import.meta.url), 'utf8')
  assert.doesNotMatch(composable, /SpeechRecognition|MediaRecorder|voiceAPI\.transcribe/)
  assert.doesNotMatch(api, /voice\/transcribe|voice\/models/)
})
