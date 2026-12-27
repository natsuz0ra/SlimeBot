import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import {
  classifyVoicePressAction,
  formatRecordingDuration,
  formatVoiceShortcut,
  insertTranscriptAtCursor,
  matchesVoiceShortcut,
  voiceShortcutFromEvent,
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

test('classifies presses at the 350 millisecond hold threshold', () => {
  assert.equal(classifyVoicePressAction(0), 'toggle')
  assert.equal(classifyVoicePressAction(349), 'toggle')
  assert.equal(classifyVoicePressAction(350), 'hold')
  assert.equal(classifyVoicePressAction(900), 'hold')
  assert.equal(classifyVoicePressAction(199, 200), 'toggle')
  assert.equal(classifyVoicePressAction(200, 200), 'hold')
})

test('records and matches the platform modifier and explicit Control/Meta chords', (t) => {
  const ctrl = { key: 'D', code: 'KeyD', ctrlKey: true, metaKey: false, altKey: false, shiftKey: true } as KeyboardEvent
  const meta = { ...ctrl, ctrlKey: false, metaKey: true }
  const both = { ...ctrl, metaKey: true }
  const desktop = { platform: '' }
  const original = Object.getOwnPropertyDescriptor(globalThis, 'slimebotDesktop')
  Object.defineProperty(globalThis, 'slimebotDesktop', { configurable: true, value: desktop })
  t.after(() => {
    if (original) Object.defineProperty(globalThis, 'slimebotDesktop', original)
    else Reflect.deleteProperty(globalThis, 'slimebotDesktop')
  })
  for (const platform of ['win32', 'linux', 'darwin']) {
    desktop.platform = platform
    const mac = platform === 'darwin'
    const primary = mac ? meta : ctrl
    const secondary = mac ? ctrl : meta
    const other = mac ? 'ctrl' : 'meta'
    assert.equal(voiceShortcutFromEvent(primary), 'mod+shift+d')
    assert.equal(voiceShortcutFromEvent(secondary), other + '+shift+d')
    assert.equal(voiceShortcutFromEvent(both), 'mod+' + other + '+shift+d')
    assert.equal(matchesVoiceShortcut('mod+shift+d', primary), true)
    assert.equal(matchesVoiceShortcut('mod+shift+d', secondary), false)
    assert.equal(matchesVoiceShortcut('mod+shift+d', both), false)
    assert.equal(matchesVoiceShortcut(other + '+shift+d', secondary), true)
    assert.equal(matchesVoiceShortcut('mod+' + other + '+shift+d', both), true)
    assert.equal(matchesVoiceShortcut('mod+shift+d', { ...primary, shiftKey: false }), false)
    assert.equal(matchesVoiceShortcut('', primary), false)
  }
  assert.equal(voiceShortcutFromEvent({ ...ctrl, ctrlKey: false }), undefined)
  assert.equal(formatVoiceShortcut('control+cmd+shift+d', true), '⌃ + ⌘ + Shift + D')
  assert.equal(formatVoiceShortcut('mod+shift+d', false), 'Ctrl + Shift + D')
})

test('matches both canonical and legacy shortcuts for the plus key', () => {
  const event = { key: '+', code: 'Equal', ctrlKey: true, metaKey: false, altKey: false, shiftKey: true } as KeyboardEvent
  assert.equal(voiceShortcutFromEvent(event, false), 'mod+shift+plus')
  assert.equal(matchesVoiceShortcut('mod+shift+plus', event, false), true)
  assert.equal(matchesVoiceShortcut('mod+shift++', event, false), true)
  assert.equal(matchesVoiceShortcut('mod+shift+plus', { ...event, key: '=', shiftKey: false }, false), false)
  const numpad = { ...event, code: 'NumpadAdd', shiftKey: false }
  assert.equal(matchesVoiceShortcut('mod+plus', numpad, false), true)
  assert.equal(voiceShortcutFromEvent(numpad, false), 'mod+plus')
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

test('enables dictation and settings, with a cancellation control during transcription', () => {
  const composer = readFileSync(new URL('../src/components/chat/ChatComposer.vue', import.meta.url), 'utf8')
  const settings = readFileSync(new URL('../src/components/settings/SettingsVoiceSection.vue', import.meta.url), 'utf8')

  assert.match(composer, /useVoiceInput\(\(\) => props.sessionId, insertVoiceTranscript,/)
  assert.match(composer, /:inert="voiceInput\.state === 'idle' \|\| undefined"[\s\S]*?class="composer-voice-cancel/)
  assert.match(composer, /<span class="composer-voice-transcribing" role="status">[\s\S]*?voiceTranscribing/)
  assert.match(composer, /aria-disabled="voiceInput\.blockedReason \? true : undefined"/)
  assert.match(composer, /voiceUnavailable \? mdiMicrophoneOff/)
  assert.doesNotMatch(composer, /voiceSetupAction/)
  assert.match(composer, /v-if="voiceInput.interimTranscript" class="composer-voice-preview" role="status"/)
  assert.match(settings, /<section [^>]*aria-labelledby="settings-voice-title"/)
  assert.match(settings, /onMounted\(\(\) => \{[^}]*void loadVoice\(\)/)
  assert.doesNotMatch(settings, /<Mic\b/)
  assert.match(settings, /grid-template-rows: 0fr[\s\S]*?transition: grid-template-rows 240ms/)
  assert.match(settings, /voice-device-collapse-open[\s\S]*?grid-template-rows: 1fr/)
  assert.match(settings, /@media \(prefers-reduced-motion: reduce\)/)
})

test('desktop grants media permission to the trusted renderer for audio capture only', () => {
  const main = readFileSync(new URL('../../desktop/main.cjs', import.meta.url), 'utf8')
  const registration = main.match(/webSession\.setPermissionRequestHandler\([\s\S]*?\r?\n  \}\)/)?.[0]
  assert.ok(registration)
  const rendererOrigin = 'http://127.0.0.1:1234'
  const webContents = { getURL: () => `${rendererOrigin}/chat` }
  type Details = { isMainFrame?: boolean; requestingUrl?: string; mediaTypes?: string[] }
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
    handle?.(contents, permission, value => { granted = value }, { isMainFrame: true, ...details })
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
  assert.equal(request('clipboard-read', {}), false)
  assert.equal(request('media', { isMainFrame: false, mediaTypes: ['audio'] }), false)
  assert.equal(request('clipboard-write', { isMainFrame: false }), false)
})
