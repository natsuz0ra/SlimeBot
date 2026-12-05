import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import {
  classifyVoicePressAction,
  formatRecordingDuration,
  insertTranscriptAtCursor,
  pickRecorderMimeType,
  shouldUseBrowserSpeech,
  VOICE_INPUT_ENABLED,
} from '../src/utils/voiceInput.ts'

test('formats recording time in minutes and seconds', () => {
  for (const [seconds, expected] of [[0, '0:00'], [-1, '0:00'], [4.8, '0:04'], [65, '1:05'], [120, '2:00']] as const) {
    assert.equal(formatRecordingDuration(seconds), expected)
  }
})

test('inserts at the cursor or replaces the selection with language-aware spacing', () => {
  assert.deepEqual(insertTranscriptAtCursor('', 0, 0, ' 你好 '), { value: '你好', caret: 2 })
  assert.deepEqual(insertTranscriptAtCursor('hello world', 5, 5, 'brave'), { value: 'hello brave world', caret: 11 })
  assert.deepEqual(insertTranscriptAtCursor('onetwo', 3, 3, 'new'), { value: 'one new two', caret: 7 })
  assert.deepEqual(insertTranscriptAtCursor('one old two', 4, 7, 'new'), { value: 'one new two', caret: 7 })
  assert.deepEqual(insertTranscriptAtCursor('one!', 3, 3, '2'), { value: 'one 2!', caret: 5 })
  assert.deepEqual(insertTranscriptAtCursor('hello', 5, 5, ', world'), { value: 'hello, world', caret: 12 })
  assert.deepEqual(insertTranscriptAtCursor('你好世界', 2, 2, '美丽'), { value: '你好美丽世界', caret: 4 })
  assert.deepEqual(insertTranscriptAtCursor('one', -1, 99, '   '), { value: 'one', caret: 0 })
})

test('chooses recorder MIME types in compatibility order', () => {
  const preference = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg;codecs=opus']
  for (let index = 0; index < preference.length; index++) {
    assert.equal(pickRecorderMimeType(type => preference.slice(index).includes(type)), preference[index])
  }
  assert.equal(pickRecorderMimeType(() => false), '')
})

test('selects browser speech only for explicit browser mode or eligible web auto fallback', () => {
  assert.equal(shouldUseBrowserSpeech(null, true, false), false)
  assert.equal(shouldUseBrowserSpeech({ provider: 'auto', configured: false }, true, false), true)
  assert.equal(shouldUseBrowserSpeech({ provider: 'auto', configured: false }, true, true), false)
  assert.equal(shouldUseBrowserSpeech({ provider: 'auto', configured: false }, false, false), false)
  assert.equal(shouldUseBrowserSpeech({ provider: 'auto', configured: true }, true, false), false)
  assert.equal(shouldUseBrowserSpeech({ provider: 'openai', configured: false }, true, false), false)
  assert.equal(shouldUseBrowserSpeech({ provider: 'browser', configured: true }, true, false), true)
  assert.equal(shouldUseBrowserSpeech({ provider: 'browser', configured: true }, true, true), true)
  assert.equal(shouldUseBrowserSpeech({ provider: 'browser', configured: true }, false, false), false)
})

test('classifies presses at the 350 millisecond hold threshold', () => {
  assert.equal(classifyVoicePressAction(0), 'toggle')
  assert.equal(classifyVoicePressAction(349), 'toggle')
  assert.equal(classifyVoicePressAction(350), 'hold')
  assert.equal(classifyVoicePressAction(900), 'hold')
  assert.equal(classifyVoicePressAction(199, 200), 'toggle')
  assert.equal(classifyVoicePressAction(200, 200), 'hold')
})

test('renders the mic between model selection and the primary action, outside plan confirmation', () => {
  const composer = readFileSync(new URL('../src/components/chat/ChatComposer.vue', import.meta.url), 'utf8')
  const plan = composer.indexOf('v-if="planConfirmationVisible"')
  const composerContent = composer.indexOf('<template v-else>', plan)
  const model = composer.indexOf('class="composer-model-trigger')
  const mic = composer.indexOf('ref="voiceButtonRef"')
  const send = composer.indexOf('@click="onPrimaryAction"')
  assert.ok(plan > 0 && plan < composerContent && composerContent < model && model < mic && mic < send)
  assert.match(composer.slice(model, send), /@pointerup="voiceInput\.onPointerUp"/)
})

test('keeps dictation UI and voice status loading behind the disabled feature flag', () => {
  const composer = readFileSync(new URL('../src/components/chat/ChatComposer.vue', import.meta.url), 'utf8')
  const settings = readFileSync(new URL('../src/components/settings/SettingsBasicTab.vue', import.meta.url), 'utf8')

  assert.equal(VOICE_INPUT_ENABLED, false)
  assert.match(composer, /const voiceInput = VOICE_INPUT_ENABLED \? proxyRefs\(useVoiceInput\(insertVoiceTranscript\)\) : undefined/)
  assert.match(composer, /v-if="VOICE_INPUT_ENABLED && voiceInput && voiceInput\.voiceStatus\?\.enabled !== false"\s+class="composer-voice-controls/)
  assert.match(composer, /v-if="VOICE_INPUT_ENABLED && voiceInput\?\.interimTranscript" class="composer-voice-preview/)
  assert.match(settings, /<section v-if="VOICE_INPUT_ENABLED"[^>]*aria-labelledby="settings-voice-title"/)
  assert.match(settings, /onMounted\(\(\) => \{[^}]*if \(VOICE_INPUT_ENABLED\) void loadVoice\(\)/)
})

test('desktop grants media permission to the trusted renderer for audio capture only', () => {
  const main = readFileSync(new URL('../../desktop/main.cjs', import.meta.url), 'utf8')
  const registration = main.match(/webSession\.setPermissionRequestHandler\([\s\S]*?\r?\n  \}\)/)?.[0]
  assert.ok(registration)
  const rendererOrigin = 'http://127.0.0.1:1234'
  const webContents = { getURL: () => `${rendererOrigin}/chat` }
  type Details = { requestingUrl?: string; mediaTypes?: string[] }
  type Handler = (contents: typeof webContents, permission: string, callback: (allowed: boolean) => void, details?: Details) => void
  let handle: Handler | undefined
  runInNewContext(registration, {
    rendererOrigin,
    window: { webContents, isDestroyed: () => false },
    webSession: { setPermissionRequestHandler: (callback: Handler) => { handle = callback } },
  })
  assert.ok(handle)
  const request = (permission: string, details: Details, contents = webContents) => {
    let granted: boolean | undefined
    handle?.(contents, permission, value => { granted = value }, details)
    return granted
  }
  assert.equal(request('media', { mediaTypes: ['audio'] }), true)
  assert.equal(request('media', {}), true)
  assert.equal(request('media', { mediaTypes: ['video'] }), false)
  assert.equal(request('media', { mediaTypes: ['audio', 'video'] }), false)
  assert.equal(request('media', { mediaTypes: [] }), false)
  assert.equal(request('media', { requestingUrl: 'https://untrusted.example/', mediaTypes: ['audio'] }), false)
  assert.equal(request('media', { mediaTypes: ['audio'] }, { ...webContents }), false)
  assert.equal(request('geolocation', {}), false)
  assert.equal(request('clipboard-write', {}), true)
})
