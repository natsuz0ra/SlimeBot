import assert from 'node:assert/strict'
import { after, before, test, type TestContext } from 'node:test'
import { createRenderer } from 'vue'
import { createI18n } from 'vue-i18n'
import { createServer, type ViteDevServer } from 'vite'
import type { VoiceStatus } from '../src/api/voice'

let server: ViteDevServer
let voiceAPI: typeof import('../src/api/voice').voiceAPI
let useVoiceInput: typeof import('../src/composables/chat/useVoiceInput').useVoiceInput

before(async () => {
  server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: 'custom' })
  const api = await server.ssrLoadModule('/src/api/voice.ts')
  const composable = await server.ssrLoadModule('/src/composables/chat/useVoiceInput.ts')
  voiceAPI = api.voiceAPI
  useVoiceInput = composable.useVoiceInput
})
after(async () => { await server?.close() })

const initialStatus: VoiceStatus = {
  enabled: true, provider: 'auto', baseUrl: '', hasApiKey: false, apiKeyPreview: '', model: '', language: 'zh',
  effectiveProvider: '', effectiveBaseUrl: '', effectiveModel: '', configured: false,
}
const flush = () => new Promise<void>(resolve => setImmediate(resolve))

function mountVoice(t: TestContext, voiceStatus: () => VoiceStatus, windowProperties = {}) {
  const browser = Object.assign(new EventTarget(), {
    setInterval: () => 1, clearInterval: () => {}, setTimeout: () => 2, clearTimeout: () => {},
    cancelAnimationFrame: () => {},
  }, windowProperties)
  t.mock.method(voiceAPI, 'status', async () => voiceStatus())
  const saved = Object.getOwnPropertyDescriptor(globalThis, 'window')
  Object.defineProperty(globalThis, 'window', { configurable: true, value: browser })
  const renderer = createRenderer({
    createComment: () => ({}), createElement: () => ({}), createText: () => ({}),
    setText: () => {}, setElementText: () => {}, insert: () => {}, remove: () => {}, patchProp: () => {},
    parentNode: () => null, nextSibling: () => null,
  })
  let capture!: ReturnType<typeof useVoiceInput>
  const transcripts: string[] = []
  const app = renderer.createApp({
    setup() {
      capture = useVoiceInput(text => transcripts.push(text))
      return () => null
    },
  })
  app.use(createI18n({ legacy: false, locale: 'en' }))
  app.mount({})
  t.after(() => {
    app.unmount()
    if (saved) Object.defineProperty(globalThis, 'window', saved)
    else Reflect.deleteProperty(globalThis, 'window')
  })
  return { capture, transcripts, browser }
}

function pressEvent(id: number) {
  return {
    button: 0, isPrimary: true, pointerId: id, preventDefault() {},
    currentTarget: { setPointerCapture() {} },
  } as unknown as PointerEvent
}

test('browser fallback toggles, previews speech, supports push-to-talk and discards on Escape', async t => {
  class Speech {
    static current: Speech
    lang = ''
    onstart: (() => void) | null = null
    onend: (() => void) | null = null
    onresult: ((event: { results: unknown[] }) => void) | null = null
    aborted = false
    constructor() { Speech.current = this }
    start() { this.onstart?.() }
    stop() { this.onend?.() }
    abort() { this.aborted = true }
    result(transcript: string, isFinal: boolean) {
      this.onresult?.({ results: [{ isFinal, 0: { transcript } }] })
    }
  }
  let now = 0
  t.mock.method(performance, 'now', () => now)
  const { capture, transcripts, browser } = mountVoice(t, () => initialStatus, { webkitSpeechRecognition: Speech })
  await flush()

  const press = pressEvent(1)
  capture.onPointerDown(press)
  Speech.current.result('临时', false)
  assert.equal(capture.interimTranscript.value, '临时')
  assert.equal(Speech.current.lang, 'zh')
  now = 100
  capture.onPointerUp(press)
  assert.equal(capture.state.value, 'recording')
  Speech.current.result(' 完成 ', true)
  capture.onClick({ detail: 0 } as MouseEvent)
  assert.equal(capture.state.value, 'idle')
  assert.deepEqual(transcripts, ['完成'])

  capture.onPointerDown(press)
  Speech.current.result('按住说话', true)
  now = 450
  capture.onPointerUp(press)
  assert.equal(capture.state.value, 'idle')
  assert.deepEqual(transcripts, ['完成', '按住说话'])

  capture.onClick({ detail: 0 } as MouseEvent)
  const cancelled = Speech.current
  cancelled.result('丢弃', true)
  const escape = Object.assign(new Event('keydown', { cancelable: true }), { key: 'Escape' })
  browser.dispatchEvent(escape)
  assert.equal(escape.defaultPrevented, true)
  assert.equal(cancelled.aborted, true)
  assert.equal(capture.interimTranscript.value, '')
  assert.deepEqual(transcripts, ['完成', '按住说话'])
})

test('desktop uses recorded audio and cancels in-flight transcription when voice is disabled', async t => {
  class Recorder {
    static isTypeSupported = (type: string) => type === 'audio/webm'
    state = 'inactive'
    mimeType = 'audio/webm'
    ondataavailable?: (event: { data: Blob }) => void
    onstop?: () => void
    start() { this.state = 'recording' }
    stop() {
      this.state = 'inactive'
      this.ondataavailable?.({ data: new Blob(['audio sample'], { type: this.mimeType }) })
      this.onstop?.()
    }
  }
  let status: VoiceStatus = { ...initialStatus, configured: true, effectiveProvider: 'openai' }
  const stopTrack = t.mock.fn()
  t.mock.getter(globalThis, 'navigator', () => ({
    userAgent: 'Electron/39.0',
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop: stopTrack }] }) },
  }) as unknown as Navigator)
  Object.defineProperty(globalThis, 'MediaRecorder', { configurable: true, value: Recorder })
  t.after(() => { Reflect.deleteProperty(globalThis, 'MediaRecorder') })
  let resolveUpload!: (result: { text: string; provider: 'openai'; model: string }) => void
  const upload = t.mock.method(voiceAPI, 'transcribe', async () => new Promise(resolve => { resolveUpload = resolve }))
  const { capture, transcripts, browser } = mountVoice(t, () => status, { slimebotDesktop: {} })
  await flush()

  capture.onClick({ detail: 0 } as MouseEvent)
  await flush()
  assert.equal(capture.state.value, 'recording')
  capture.onClick({ detail: 0 } as MouseEvent)
  assert.equal(capture.state.value, 'transcribing')
  assert.equal(stopTrack.mock.callCount(), 1)
  const [blob, , signal] = upload.mock.calls[0].arguments
  assert.equal(blob.type, 'audio/webm')
  assert.equal(await blob.text(), 'audio sample')
  assert.equal(signal?.aborted, false)

  status = { ...status, enabled: false }
  browser.dispatchEvent(new Event('slimebot:voice-settings-changed'))
  await flush()
  assert.equal(signal?.aborted, true)
  resolveUpload({ text: 'stale result', provider: 'openai', model: 'whisper-1' })
  await flush()
  assert.deepEqual(transcripts, [])
  assert.equal(capture.state.value, 'idle')
  assert.equal(capture.voiceStatus.value?.enabled, false)
})
