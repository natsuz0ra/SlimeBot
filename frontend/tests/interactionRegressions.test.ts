import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { after, before, test, type TestContext } from 'node:test'
import { createRenderer, createSSRApp, h, nextTick, reactive, ref, ssrContextKey, type Component, type Ref, type SetupContext } from 'vue'
import { renderToString } from 'vue/server-renderer'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createServer, type ViteDevServer } from 'vite'
import type { UpdateVoiceSettingsPayload, VoiceOptions, VoiceStatus } from '../src/api/voice'
import type { BrowserState } from '../src/types/desktopBrowser'

const flush = () => new Promise<void>(resolve => setImmediate(resolve))
const source = (file: string) => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')
let server: ViteDevServer
let voiceAPI: typeof import('../src/api/voice').voiceAPI
let voiceOptions: typeof import('../src/api/voice').voiceOptions
let waitForVoiceSettingsSaves: typeof import('../src/utils/voiceSettingsAutosave').waitForVoiceSettingsSaves

before(async () => {
  server = await createServer({ server: { middlewareMode: true, hmr: false }, appType: 'custom' })
  ;({ voiceAPI, voiceOptions } = await server.ssrLoadModule('/src/api/voice.ts'))
  ;({ waitForVoiceSettingsSaves } = await server.ssrLoadModule('/src/utils/voiceSettingsAutosave.ts'))
})
after(async () => { await server?.close() })

const renderer = createRenderer({
  createComment: () => ({}), createElement: () => ({}), createText: () => ({}),
  setText() {}, setElementText() {}, insert() {}, remove() {}, patchProp() {},
  parentNode: () => null, nextSibling: () => null,
})

class TestElement extends EventTarget {
  closest() { return null }
}

function rendererFixture(t: TestContext, windowProperties = {}, documentProperties = {}, globals = {}) {
  const browserWindow = Object.assign(new EventTarget(), {
    setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {},
    requestAnimationFrame: () => 1, cancelAnimationFrame() {},
  }, windowProperties)
  const browserDocument = Object.assign(new EventTarget(), {
    querySelector: () => null,
    documentElement: { style: {} },
  }, documentProperties)
  const cleanup: Array<() => void> = []
  for (const [key, value] of Object.entries({
    window: browserWindow, document: browserDocument, HTMLElement: TestElement,
    HTMLTextAreaElement: TestElement, Element: TestElement, ...globals,
  })) {
    const descriptor = Object.getOwnPropertyDescriptor(globalThis, key)
    Object.defineProperty(globalThis, key, { configurable: true, value })
    cleanup.push(() => {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor)
      else Reflect.deleteProperty(globalThis, key)
    })
  }
  t.after(() => { for (const dispose of cleanup.reverse()) dispose() })

  function mount<T>(setup: () => T, router?: ReturnType<typeof createRouter>) {
    let state!: T
    const app = renderer.createApp({ setup() { state = setup(); return () => null } })
    if (router) app.use(router)
    app.use(createI18n({ legacy: false, locale: 'en', missingWarn: false, messages: { en: {} } }))
    app.provide(ssrContextKey, {})
    app.mount({})
    cleanup.push(() => app.unmount())
    return state
  }

  // Use the actual compiled setup, with an inert renderer for template refs and lifecycle hooks.
  async function mountSFC<T>(name: string, props = {}, emit: SetupContext['emit'] = () => {}) {
    const { default: component } = await server.ssrLoadModule(`/src/components/${name}.vue`)
    return mount(() => component.setup(props, { emit, expose() {} }) as T)
  }

  return { browserWindow, browserDocument, mount, mountSFC }
}

function keyboardEvent(type: 'keydown' | 'keyup', key: string, init: Partial<KeyboardEvent> = {}) {
  return Object.assign(new Event(type, { cancelable: true }), {
    key, code: '', isComposing: false, repeat: false, ctrlKey: false, metaKey: false, shiftKey: false, altKey: false, ...init,
  }) as KeyboardEvent
}

function status(options: Partial<VoiceOptions> = {}): VoiceStatus {
  return {
    enabled: true, provider: 'local', model: 'fixture', language: 'auto', effectiveProvider: 'local',
    effectiveModel: 'fixture', configured: true, revision: 'fixture-revision',
    options: voiceOptions(options), projectVocabulary: [{ term: 'Existing project word' }],
  }
}

async function composerFixture(t: TestContext, gesture: VoiceOptions['gesture'], shortcut = 'mod+shift+d') {
  let pad: Worklet
  class Worklet {
    port = {
      onmessage: undefined as ((event: { data: Float32Array | null }) => void) | undefined,
      postMessage: (command: string) => { if (command === 'finish') this.port.onmessage?.({ data: null }) },
      close() {},
    }
    constructor() { pad = this }
    connect() {}
    disconnect() {}
  }
  class AudioContext {
    audioWorklet = { addModule: async () => {} }
    destination = {}
    createAnalyser() { return { fftSize: 512, getByteTimeDomainData() {} } }
    createMediaStreamSource() { return { connect() {} } }
    resume() { return Promise.resolve() }
    close() { return Promise.resolve() }
  }
  const speech = {
    begin: t.mock.fn(async () => ({})), feed: async () => ({ committed: '', tentative: '' }),
    finish: t.mock.fn(async () => ({ text: '   ' })), cancel: async () => ({}),
  }
  let dialog = false
  const send = t.mock.fn()
  const fixture = rendererFixture(t, {
    document: { hidden: true },
    setTimeout: (callback: () => void, delay: number) => { if (delay === 0) queueMicrotask(callback); return 1 },
    slimebotDesktop: { speech },
  }, {
    querySelector: (selector: string) => selector === '[role="dialog"]' && dialog ? {} : null,
  }, {
    AudioWorkletNode: Worklet, AudioContext,
    navigator: { mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) } },
  })
  t.mock.method(voiceAPI, 'status', async () => status({ gesture, shortcut }))
  const composer = await fixture.mountSFC<{
    voiceInput: { state: string; feedback?: { key: string }; finish(): void; cancel(): void },
    requestSend(): void,
  }>('chat/ChatComposer', {
    modelValue: 'existing draft', modelSelectOptions: [], thinkingSelectOptions: [], pendingFiles: [], sessionId: 'a',
  }, send)
  await flush()
  return {
    ...fixture, composer, speech, send,
    setDialog: (value: boolean) => { dialog = value },
    recordFrame: () => pad.port.onmessage?.({ data: new Float32Array(160).fill(0.25) }),
  }
}

const dictation = { code: 'KeyD', ctrlKey: true, shiftKey: true }

test('the composer renders the send arrow or stop square with the matching label and disabled state', async t => {
  rendererFixture(t)
  const { default: composer } = await server.ssrLoadModule('/src/components/chat/ChatComposer.vue') as { default: Component }
  const scenarios = [
    { modelValue: 'draft', label: 'Send', mode: 'send' },
    { modelValue: '', sendDisabled: true, label: 'Send', mode: 'send', disabled: true },
    { modelValue: '', sendDisabled: true, isStreaming: true, label: 'Stop', mode: 'stop' },
    { modelValue: '', sendDisabled: true, isStreaming: true, stopDisabled: true, label: 'Stop', mode: 'stop', disabled: true },
    { modelValue: 'follow-up', isStreaming: true, label: 'Steer', mode: 'send' },
  ]
  for (const { label, mode, disabled = false, ...props } of scenarios) {
    const app = createSSRApp(() => h(composer, {
      modelSelectOptions: [], thinkingSelectOptions: [], subagentModelSelectOptions: [], pendingFiles: [],
      selectedModelId: '', selectedThinkingLevel: '', selectedSubagentModelId: '', modelOptionsCount: 0,
      sendDisabled: false, sendBlocked: false, stopDisabled: false, isStreaming: false,
      stopBackgroundTask: async () => false, stopBackgroundTasks: () => false,
      sessionId: 'a', workingDirectory: '', placeholder: '', planMode: false, approvalMode: 'standard', workspaceEditable: false,
      ...props,
    }))
    app.use(createI18n({ legacy: false, locale: 'en', missingWarn: false, messages: {
      en: { send: 'Send', shortcutStopStream: 'Stop', steerSend: 'Steer' },
    } }))
    app.directive('tooltip', {})
    const html = await renderToString(app)
    const action = html.match(new RegExp(`(<button\\b[^>]*aria-label="${label}"[^>]*>)([\\s\\S]*?)<\\/button>`))
    assert.ok(action, label)
    assert.match(action[1], /\brounded-full\b/)
    assert.match(action[1], new RegExp(`\\b${mode}-btn\\b`))
    assert.equal(/\sdisabled(?=[\s>])/.test(action[1]), disabled, label)
    const expectedIcon = mode === 'stop'
      ? /composer-stop-icon/
      : props.isStreaming
        ? /lucide-corner-up-right/
        : /lucide-arrow-up/
    assert.match(action[2], expectedIcon)
    assert.match(action[2], /aria-hidden="true"/)
  }
})

test('the global dictation shortcut leaves an open dialog and its keyboard event alone', async t => {
  const { browserWindow, composer, setDialog } = await composerFixture(t, 'hold')
  setDialog(true)
  const blocked = keyboardEvent('keydown', 'D', dictation)
  browserWindow.dispatchEvent(blocked)
  assert.equal(blocked.defaultPrevented, false)
  assert.equal(composer.voiceInput.state, 'idle')
  setDialog(false)
  const allowed = keyboardEvent('keydown', 'D', dictation)
  browserWindow.dispatchEvent(allowed)
  assert.equal(allowed.defaultPrevented, true)
  assert.equal(composer.voiceInput.state, 'recording')
})

test('hold dictation ends when the original physical key or a held modifier is released', async t => {
  const { browserWindow, composer, recordFrame, speech } = await composerFixture(t, 'hold', 'mod+shift+plus')
  for (const release of [keyboardEvent('keyup', '=', { code: 'Equal' }),
    keyboardEvent('keyup', 'Shift', { code: 'ShiftLeft', ctrlKey: true })]) {
    browserWindow.dispatchEvent(keyboardEvent('keydown', '+', { ...dictation, code: 'Equal' }))
    await flush()
    recordFrame()
    browserWindow.dispatchEvent(keyboardEvent('keyup', 'x', { code: 'KeyX' }))
    assert.equal(composer.voiceInput.state, 'recording')
    browserWindow.dispatchEvent(release)
    assert.equal(release.defaultPrevented, true)
    await flush()
    assert.equal(composer.voiceInput.state, 'idle')
  }
  assert.equal(speech.finish.mock.callCount(), 2)
})

test('window blur finishes hold dictation immediately', async t => {
  const held = await composerFixture(t, 'hold')
  held.browserWindow.dispatchEvent(keyboardEvent('keydown', 'D', dictation))
  held.browserWindow.dispatchEvent(new Event('blur'))
  assert.equal(held.composer.voiceInput.state, 'idle')
})

test('window blur finishes a combined gesture only after the hold threshold', async t => {
  let now = 1000
  t.mock.method(performance, 'now', () => now)
  const combined = await composerFixture(t, 'both')
  combined.browserWindow.dispatchEvent(keyboardEvent('keydown', 'D', dictation))
  await flush()
  now += 349
  combined.browserWindow.dispatchEvent(new Event('blur'))
  assert.equal(combined.composer.voiceInput.state, 'recording')
  combined.composer.voiceInput.cancel()
  combined.browserWindow.dispatchEvent(keyboardEvent('keydown', 'D', dictation))
  await flush()
  combined.recordFrame()
  now += 350
  combined.browserWindow.dispatchEvent(new Event('blur'))
  await flush()
  assert.equal(combined.speech.finish.mock.callCount(), 1)
  assert.equal(combined.composer.voiceInput.state, 'idle')
})

test('voiceNoSpeech clears pending auto-send while preserving the existing draft', async t => {
  const { browserWindow, composer, recordFrame, speech, send } = await composerFixture(t, 'toggle')
  browserWindow.dispatchEvent(keyboardEvent('keydown', 'D', dictation))
  await flush()
  recordFrame()
  composer.requestSend()
  await flush()
  assert.equal(speech.finish.mock.callCount(), 1)
  assert.deepEqual(composer.voiceInput.feedback, { key: 'voiceNoSpeech', level: 'warning' })
  assert.equal(send.mock.callCount(), 0)
  speech.finish.mock.mockImplementation(async () => ({ text: 'later transcript' }))
  browserWindow.dispatchEvent(keyboardEvent('keydown', 'D', dictation))
  await flush()
  recordFrame()
  composer.voiceInput.finish()
  await flush()
  assert.equal(speech.finish.mock.callCount(), 2)
  assert.equal(send.mock.callCount(), 0)
  composer.requestSend()
  assert.deepEqual(send.mock.calls.map(call => call.arguments), [['send']])
})

test('dictation uses the shortcuts recorder, preserves voice options and handles conflicts', async t => {
  // The renderer reads the desktop bridge through both window and globalThis.
  const bridge = { slimebotDesktop: { platform: 'win32' } }
  const { mountSFC, browserWindow } = rendererFixture(t, bridge, {}, bridge)
  const { settingAPI } = await server.ssrLoadModule('/src/api/settings.ts')
  t.mock.method(settingAPI, 'get', async () => ({ keyboardShortcuts: {} }))
  const general = t.mock.method(settingAPI, 'update', async () => ({}))
  let current = status({ shortcut: 'mod+alt+p', gesture: 'hold', prompt: 'Keep me' })
  t.mock.method(voiceAPI, 'status', async () => current)
  const update = t.mock.method(voiceAPI, 'updateSettings', async ({ options }: UpdateVoiceSettingsPayload) => {
    current = status(options)
    return current
  })
  const changed = t.mock.fn()
  browserWindow.addEventListener('slimebot:voice-settings-changed', changed)
  const input = await mountSFC<{
    startRecording(action: string): void
    keycapParts(action: string): string[]
    onWindowKeydown(event: KeyboardEvent): void
    pendingConflict: Ref<{ conflictAction: string } | null>
    applyChord(action: string, chord: string, clear: string): Promise<void>
    resetAll(): void
  }>('settings/SettingsShortcutsTab')
  await flush()
  assert.deepEqual(input.keycapParts('dictation'), ['Ctrl', 'Alt', 'P'])
  for (const [key, shiftKey] of [['Tab', false], ['Tab', true], ['Escape', false], ['Escape', true]] as const) {
    input.startRecording('dictation')
    const event = keyboardEvent('keydown', key, { shiftKey })
    const stop = t.mock.method(event, 'stopPropagation')
    input.onWindowKeydown(event)
    assert.equal(event.defaultPrevented, false)
    assert.equal(stop.mock.callCount(), 0)
  }
  input.startRecording('dictation')
  input.onWindowKeydown(keyboardEvent('keydown', 'k', { ctrlKey: true }))
  assert.equal(input.pendingConflict.value?.conflictAction, 'toggle-search')
  input.startRecording('toggle-search')
  input.onWindowKeydown(keyboardEvent('keydown', 'p', { ctrlKey: true, altKey: true }))
  assert.equal(input.pendingConflict.value?.conflictAction, 'dictation')
  assert.equal(update.mock.callCount(), 0)
  input.startRecording('dictation')
  const shortcut = keyboardEvent('keydown', 'Escape', { ctrlKey: true })
  input.onWindowKeydown(shortcut)
  assert.equal(shortcut.defaultPrevented, true)
  await flush()
  assert.equal(current.options.shortcut, 'mod+escape')
  assert.equal(current.options.gesture, 'hold')
  assert.equal(current.options.prompt, 'Keep me')
  assert.equal(changed.mock.callCount(), 1)
  input.startRecording('dictation')
  input.onWindowKeydown(keyboardEvent('keydown', 'Backspace'))
  await flush()
  assert.equal(current.options.shortcut, '')
  input.resetAll()
  await flush()
  assert.equal(current.options.shortcut, 'mod+shift+d')
  assert.equal(general.mock.callCount(), 0)
  await input.applyChord('toggle-search', 'mod+shift+d', 'dictation')
  assert.equal(current.options.shortcut, '')
  assert.deepEqual(general.mock.calls[0]?.arguments[0], { keyboardShortcuts: { 'toggle-search': 'mod+shift+d' } })
  input.resetAll()
  await flush()
  assert.equal(current.options.shortcut, 'mod+shift+d')
  assert.deepEqual(general.mock.calls[1]?.arguments[0], { keyboardShortcuts: {} })
})

test('invalid UTF-8 byte lengths and dictionary counts leave unrelated voice settings autosaves usable', async t => {
  const { mountSFC } = rendererFixture(t)
  const previous = status({
    prompt: 'Existing prompt', cleanupInstructions: 'Existing instructions',
    correctionCue: 'Existing cue', vocabulary: [{ term: 'Existing shared word' }],
  })
  t.mock.method(voiceAPI, 'status', async () => previous)
  const update = t.mock.method(voiceAPI, 'updateSettings', async (_payload: UpdateVoiceSettingsPayload) => previous)
  const settings = await mountSFC<{
    options: Ref<VoiceOptions>, words: Ref<string>, projectWords: Ref<string>,
    promptInvalid: Ref<boolean>, cleanupInvalid: Ref<boolean>, cueInvalid: Ref<boolean>,
    sharedVocabularyError: Ref<string>, projectVocabularyError: Ref<string>, flushSave(): void,
  }>('settings/SettingsVoiceSection', { workingDirectory: '/fixture' })
  await flush()

  settings.words.value = '界'.repeat(43) // 129 bytes for one vocabulary term.
  settings.projectWords.value = Array.from({ length: 129 }, (_, i) => `Word ${i}`).join('\n')
  settings.options.value.prompt = '界'.repeat(667)
  settings.options.value.cleanupInstructions = '😀'.repeat(501)
  settings.options.value.correctionCue = '😀'.repeat(33)
  settings.options.value.preview = false
  await nextTick()
  await waitForVoiceSettingsSaves()
  assert.equal(settings.promptInvalid.value, true)
  assert.equal(settings.cleanupInvalid.value, true)
  assert.equal(settings.cueInvalid.value, true)
  assert.equal(settings.sharedVocabularyError.value, 'voiceVocabularyEntryLimit')
  assert.equal(settings.projectVocabularyError.value, 'voiceVocabularyCountLimit')
  assert.deepEqual(update.mock.calls.map(call => call.arguments[0]), [
    { project: '/fixture', options: { ...previous.options, preview: false } },
  ])

  settings.words.value = '界'.repeat(42) + 'ab'
  settings.projectWords.value = settings.projectWords.value.split('\n').slice(0, 128).join('\n')
  settings.options.value.prompt = '😀'.repeat(500)
  settings.options.value.cleanupInstructions = 'Use this\nline'
  settings.options.value.correctionCue = '😀'.repeat(32)
  await nextTick()
  settings.flushSave()
  await waitForVoiceSettingsSaves()
  assert.equal(update.mock.callCount(), 2)
  const corrected = update.mock.calls[1]!.arguments[0]
  assert.equal(corrected.options?.prompt, settings.options.value.prompt)
  assert.equal(corrected.options?.cleanupInstructions, 'Use this\nline')
  assert.equal(corrected.options?.correctionCue, settings.options.value.correctionCue)
  assert.deepEqual(corrected.options?.vocabulary, [{ term: settings.words.value }])
  assert.equal(corrected.projectVocabulary?.length, 128)
})

test('a microphone reorder caps the saved list while keeping the chosen device and another setting', async t => {
  const { mountSFC } = rendererFixture(t)
  const previous = status()
  t.mock.method(voiceAPI, 'status', async () => previous)
  const update = t.mock.method(voiceAPI, 'updateSettings', async (_payload: UpdateVoiceSettingsPayload) => previous)
  const settings = await mountSFC<{ options: Ref<VoiceOptions> }>('settings/SettingsVoiceSection')
  const devices = Array.from({ length: 20 }, (_, i) => ({ deviceId: `mic-${i}`, label: `Mic ${i}` }))
  const list = await mountSFC<{ reorder(source: string, target: string): void; reachedLimit: Ref<boolean> }>(
    'settings/VoiceMicrophoneList', { modelValue: [], devices }, (_event, ids: string[]) => {
      settings.options.value.microphonePriority = ids
    },
  )
  await flush()
  list.reorder('mic-19', 'mic-0')
  settings.options.value.filterSilence = false
  await nextTick()
  await waitForVoiceSettingsSaves()
  assert.equal(list.reachedLimit.value, true)
  assert.deepEqual(update.mock.calls.map(call => call.arguments[0]), [{ project: '', options: {
    ...previous.options, filterSilence: false, microphoneId: 'mic-19',
    microphonePriority: ['mic-19', ...devices.slice(0, 15).map(device => device.deviceId)],
  } }])
})

test('ToggleSwitch renders the switch role and the checked state in both positions', async () => {
  const { default: toggle } = await server.ssrLoadModule('/src/components/ui/ToggleSwitch.vue') as { default: Component }
  for (const modelValue of [true, false]) {
    const html = await renderToString(h(toggle, { modelValue }), {})
    assert.match(html, new RegExp(`<button\\b[^>]*role="switch"[^>]*aria-checked="${modelValue}"`))
  }
})

test('skills focus waits for the requested row and does not steal focus on later list refreshes', async t => {
  const { mountSFC } = rendererFixture(t)
  const props = reactive({ focusedSkillId: 'learned', skillsRows: [] as Array<{ id: string }> })
  const skills = await mountSFC<{ list: Ref<unknown> }>('settings/SettingsSkillsTab', props)
  const focus = t.mock.fn()
  const scrollIntoView = t.mock.fn()
  skills.list.value = { querySelectorAll: () => props.skillsRows.map(row => ({
    dataset: { skillId: row.id }, focus, scrollIntoView,
  })) }
  await nextTick()
  assert.equal(focus.mock.callCount(), 0)
  props.skillsRows = [{ id: 'learned' }]
  await nextTick()
  assert.equal(focus.mock.callCount(), 1)
  props.skillsRows = [{ id: 'learned' }, { id: 'other' }]
  await nextTick()
  assert.equal(focus.mock.callCount(), 1)
  props.focusedSkillId = 'other'
  await nextTick()
  assert.equal(focus.mock.callCount(), 2)
  assert.equal(scrollIntoView.mock.callCount(), 2)
})

test('basic settings separate the proxy latency and HTTP status with a middot', () => {
  assert.match(source('components/settings/SettingsBasicTab.vue'), /latencyMs\s*\}\} ms<span v-if="proxyTestResult\.statusCode"> · HTTP \{\{ proxyTestResult\.statusCode \}\}<\/span>/)
})

async function workspaceBrowserFixture(t: TestContext) {
  let stateListener!: (sessionId: string, state: BrowserState) => void
  const initial: BrowserState = { url: 'https://example.test/', loading: false, error: '', canGoBack: false, canGoForward: false }
  const bounds = t.mock.fn(async (_id: string, _rect: unknown) => {})
  const close = t.mock.fn()
  const timers = new Map<number, { callback: () => void; delay: number }>()
  const frames = new Map<number, () => void>()
  let nextId = 0
  const { browserWindow, mountSFC } = rendererFixture(t, {
    slimebotDesktop: { browser: {
      state: async () => initial, setBounds: bounds,
      action: async () => { throw new Error('browser IPC unavailable') },
      onState: (callback: typeof stateListener) => { stateListener = callback; return () => {} },
    } },
    setTimeout: (callback: () => void, delay: number) => { timers.set(++nextId, { callback, delay }); return nextId },
    clearTimeout: (id: number) => timers.delete(id),
    requestAnimationFrame: (callback: () => void) => { frames.set(++nextId, callback); return nextId },
    cancelAnimationFrame: (id: number) => frames.delete(id),
  }, {}, { ResizeObserver: class { observe() {} disconnect() {} } })
  const props = reactive({ sessionId: 'a', obscured: false })
  const view = await mountSFC<{
    address: Ref<string>, viewport: Ref<unknown>, resetAddress(): void, editAddress(): void, run(action: string, value: string): void,
  }>('home/WorkspaceBrowser', props, close)
  const rect = { x: 12, y: 24, width: 350, height: 500 }
  view.viewport.value = { getBoundingClientRect: () => rect }
  await flush()
  function paint() {
    for (const [id, callback] of [...frames]) { frames.delete(id); callback() }
  }
  return { browserWindow, view, props, paint, timers, bounds, rect, close, initial, stateListener }
}

test('browser measures the settled viewport after a resize during a pending frame', async t => {
  const { browserWindow, paint, bounds, rect } = await workspaceBrowserFixture(t)
  browserWindow.dispatchEvent(new Event('resize'))
  paint()
  rect.width = 674
  paint()
  assert.deepEqual(bounds.mock.calls.at(-1)?.arguments, ['a', rect])
})

test('browser address blur and Escape cancel the draft and restore the latest URL even after load failure', async t => {
  const { view, initial, close, stateListener } = await workspaceBrowserFixture(t)
  const workspace = source('components/home/WorkspaceBrowser.vue')
  assert.match(workspace, /class="browser-address"[^>]*@blur="resetAddress"\s+@keydown\.escape\.stop\.prevent="resetAddress"/)
  const failingUrl = 'https://example.test/failed'
  view.editAddress()
  view.address.value = 'draft'
  stateListener('a', { ...initial, url: failingUrl, error: 'loadFailed' })
  assert.equal(view.address.value, 'draft')
  view.resetAddress()
  assert.equal(view.address.value, failingUrl)
  stateListener('a', { ...initial, url: 'https://example.test/other', error: 'loadFailed' })
  assert.equal(view.address.value, 'https://example.test/other')
  view.editAddress()
  view.address.value = 'https://example.test/ipc-unavailable'
  view.run('navigate', view.address.value)
  await flush()
  assert.equal(view.address.value, 'https://example.test/other')
  assert.equal(close.mock.callCount(), 0)
})

test('the native browser hides during overlays and resize and waits out the reveal delay despite resize events', async t => {
  const { browserWindow, props, paint, timers, bounds, rect } = await workspaceBrowserFixture(t)
  const home = source('pages/HomePage.vue')
  const obscured = home.match(/const browserObscured = computed\(\(\) => ([\s\S]*?)\nconst /)?.[1]
  assert.ok(obscured)
  for (const input of ['utilityRailResizing.value', 'inspectorRef.value?.inspectorResizing', 'composerRef.value?.menuOpen']) {
    assert.ok(obscured.includes(input), input)
  }
  assert.match(home, /<WorkspaceBrowser\b[^>]*:obscured="browserObscured"/)
  assert.match(source('components/chat/ChatComposer.vue'), /<ComposerModelMenu\b[^>]*:open="menuOpen"/)
  paint()
  assert.deepEqual(bounds.mock.calls.map(call => call.arguments), [['a', rect]])
  browserWindow.dispatchEvent(new Event('resize'))
  props.obscured = true
  paint()
  assert.deepEqual(bounds.mock.calls.at(-1)?.arguments, ['a', null])
  props.obscured = false
  browserWindow.dispatchEvent(new Event('resize'))
  paint()
  assert.equal(bounds.mock.callCount(), 2)
  const scheduled = [...timers.entries()]
  assert.deepEqual(scheduled.map(([, timer]) => timer.delay), [190])
  props.obscured = true
  assert.equal(timers.size, 0)
  props.obscured = false
  for (const [id, timer] of timers) { timers.delete(id); timer.callback() }
  paint()
  assert.deepEqual(bounds.mock.calls.map(call => call.arguments), [['a', rect], ['a', null], ['a', null], ['a', rect]])
})

test('Escape closes background tasks and the global shortcut leaves a stream running while the popover is open', async t => {
  let popoverOpen = true
  const { browserWindow, browserDocument, mount, mountSFC } = rendererFixture(t, {}, {
    querySelector: (selector: string) => popoverOpen && selector.includes('.bg-tasks-popover') ? {} : null,
  })
  const { useHomeShortcuts } = await server.ssrLoadModule('/src/composables/home/useHomeShortcuts.ts') as typeof import('../src/composables/home/useHomeShortcuts')
  const no = () => false
  const onAction = t.mock.fn()
  mount(() => useHomeShortcuts({
    hasModalOpen: no, searchVisible: no, settingsVisible: no, shortcutsHelpVisible: no, hasPopoverOrMenuOpen: no,
    editingMessage: no, pendingPlanConfirmation: no, isTasksWorkspace: no, isStreaming: () => true,
    stopDisabled: no, isMessagePlatformSession: no, onAction,
  }))
  const bar = await mountSFC<{ open: Ref<boolean> }>('chat/BackgroundTasksBar', { tasks: [{ taskId: 'one' }] })
  bar.open.value = true
  browserWindow.dispatchEvent(keyboardEvent('keydown', 'Escape'))
  assert.equal(onAction.mock.callCount(), 0)
  const dismiss = keyboardEvent('keydown', 'Escape')
  const stopped = t.mock.method(dismiss, 'stopPropagation')
  browserDocument.dispatchEvent(dismiss)
  assert.equal(bar.open.value, false)
  assert.equal(dismiss.defaultPrevented, true)
  assert.equal(stopped.mock.callCount(), 1)
  popoverOpen = false
  browserWindow.dispatchEvent(dismiss)
  assert.equal(onAction.mock.callCount(), 0)
  browserWindow.dispatchEvent(keyboardEvent('keydown', 'Escape'))
  assert.deepEqual(onAction.mock.calls.map(call => call.arguments), [['stop-stream']])
})

test('a failed background task stop unlocks the same task for a retry', async t => {
  const { mountSFC } = rendererFixture(t)
  const { promise: first, resolve: rejectStop } = Promise.withResolvers<boolean>()
  const { promise: second, reject: failStop } = Promise.withResolvers<boolean>()
  let attempt = 0
  const stopTask = t.mock.fn((_id: string) => [first, second, Promise.resolve(true)][attempt++]!)
  const props = reactive({ tasks: [{ taskId: 'one' }], stopTask })
  const bar = await mountSFC<{ stopOne(id: string): Promise<void>; stoppingIds: Ref<Set<string>> }>('chat/BackgroundTasksBar', props)
  const request = bar.stopOne('one')
  assert.equal(bar.stoppingIds.value.has('one'), true)
  await bar.stopOne('one')
  assert.equal(stopTask.mock.callCount(), 1)
  rejectStop(false)
  await request
  assert.equal(bar.stoppingIds.value.has('one'), false)
  const secondRequest = bar.stopOne('one')
  failStop(new Error('offline'))
  await secondRequest
  assert.equal(bar.stoppingIds.value.has('one'), false)
  await bar.stopOne('one')
  assert.equal(bar.stoppingIds.value.has('one'), true)
  props.tasks = []
  await nextTick()
  assert.equal(bar.stoppingIds.value.has('one'), false)
  assert.equal(stopTask.mock.callCount(), 3)
})

class ChatScroller extends TestElement {
  scrollHeight = 1000
  clientHeight = 400
  offsetWidth = 800
  clientWidth = 785
  scrollTop = 600
  classList = { add() {}, remove() {}, toggle() {} }
  querySelector() { return null }
  getBoundingClientRect() { return { left: 0, right: this.offsetWidth } }
  scrollTo({ top }: { top: number }) { this.scrollTop = Math.min(top, this.scrollHeight - this.clientHeight) }
}

function scrollStore() {
  return reactive({
    currentSessionId: 'a', focusedMessageId: '', hasNewerHistory: false, hasMoreHistory: false,
    waiting: false, streamingStarted: false, messages: [{ id: 'reply', content: 'initial' }], replyBatches: [], sessions: [],
    loadSessions: async () => {}, connectSocket() {}, setChatViewActive() {}, refreshContextUsage: async () => {},
  })
}

async function scrollComposable() {
  const loaded = await server.ssrLoadModule('/src/composables/home/useHomeScroll.ts') as typeof import('../src/composables/home/useHomeScroll')
  return loaded.useHomeScroll
}

test('sending from older history follows the newest messages as soon as the send has loaded them', async t => {
  const { mount } = rendererFixture(t)
  const useHomeScroll = await scrollComposable()
  const { useHomeSessionActions } = await server.ssrLoadModule('/src/composables/home/useHomeSessionActions.ts') as typeof import('../src/composables/home/useHomeSessionActions')
  const store = scrollStore()
  const scroller = new ChatScroller()
  scroller.scrollTop = 250
  store.hasNewerHistory = true
  store.focusedMessageId = 'older-message'
  const { promise: newerHistory, resolve: loaded } = Promise.withResolvers<void>()
  const sendMessage = t.mock.fn(async () => {
    await newerHistory
    store.hasNewerHistory = false
    scroller.scrollHeight = 1400
    return true
  })
  const chatStore = Object.assign(store, { sendMessage }) as unknown as Parameters<typeof useHomeScroll>[0]['store']
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/tasks', name: 'tasks', component: {} }] })
  await router.push('/tasks')
  const inputValue = ref('send from history')
  const { actions, scroll } = mount(() => {
    const scroll = useHomeScroll({ store: chatStore, isEmptySession: ref(false) })
    const actions = useHomeSessionActions({
      t: key => key, store: chatStore, sendDisabled: ref(false),
      uiState: { inputValue, pendingFiles: ref([]), loading: ref(false) } as Parameters<typeof useHomeSessionActions>[0]['uiState'],
      modelState: { selectedModelId: ref('model'), thinkingLevel: ref('off'), subagentModelId: ref(''), refreshModelOptions: async () => {} },
      toast: { warning: assert.fail, error: assert.fail } as Parameters<typeof useHomeSessionActions>[0]['toast'],
      scrollState: scroll,
    })
    scroll.setMessagesRef(scroller)
    return { actions, scroll }
  }, router)
  await nextTick()
  const sending = actions.sendMessage()
  await nextTick()
  assert.equal(scroller.scrollTop, 250)
  assert.equal(store.focusedMessageId, '')
  loaded()
  await sending
  await nextTick()
  assert.equal(scroller.scrollTop, 1000)
  assert.equal(scroll.autoStickToBottom.value, true)
  assert.equal(inputValue.value, '')
})

test('a scrollbar drag can leave and rejoin bottom-follow while a reply grows', async t => {
  const { browserWindow, mount } = rendererFixture(t, {}, {}, { getComputedStyle: () => ({ direction: 'ltr' }) })
  const useHomeScroll = await scrollComposable()
  let now = 1000
  t.mock.method(performance, 'now', () => now)
  const store = scrollStore()
  store.waiting = true
  const scroller = new ChatScroller()
  const scroll = mount(() => {
    const scroll = useHomeScroll({ store: store as unknown as Parameters<typeof useHomeScroll>[0]['store'], isEmptySession: ref(false) })
    scroll.setMessagesRef(scroller)
    return scroll
  })
  await nextTick()
  scroller.dispatchEvent(Object.assign(new Event('pointerdown'), { button: 0, pointerId: 3, clientX: 795 }))
  scroller.scrollTop = 425
  scroller.dispatchEvent(new Event('scroll'))
  store.messages[0]!.content = 'streaming'
  scroller.scrollHeight = 1200
  await nextTick()
  assert.equal(scroll.autoStickToBottom.value, false)
  assert.equal(scroller.scrollTop, 425)

  now += 400
  scroller.scrollTop = 800
  scroller.dispatchEvent(new Event('scroll'))
  assert.equal(scroll.autoStickToBottom.value, true)
  browserWindow.dispatchEvent(Object.assign(new Event('pointerup'), { pointerId: 3 }))
  scroller.scrollHeight += 100
  store.messages[0]!.content += ' reply'
  await nextTick()
  await nextTick()
  assert.equal(scroller.scrollTop, 900)
})

test('coalesced manual approvals return to the latest page and respect subsequent reading', async t => {
  const frames = new Map<number, FrameRequestCallback>()
  let frameId = 0
  const { mount } = rendererFixture(t, {}, {}, {
    requestAnimationFrame: (callback: FrameRequestCallback) => { frames.set(++frameId, callback); return frameId },
    cancelAnimationFrame: (id: number) => frames.delete(id),
  })
  const useHomeScroll = await scrollComposable()
  const scroller = new ChatScroller()
  const store = reactive({
    ...scrollStore(), hasNewerHistory: true, focusedMessageId: 'older', loadingOlderHistory: true,
    liveManualApproval: undefined as { sessionId: string; toolCallId: string } | undefined,
    pendingApprovalToolCallIds: ['approval-1', 'approval-2'],
    isSessionVisible: (id: string): boolean => store.currentSessionId === id,
    selectSession: t.mock.fn(async (_id: string, _target: undefined, stillRequested: () => boolean) => {
      await flush()
      if (stillRequested()) store.hasNewerHistory = false
    }),
  })
  const scroll = mount(() => {
    const scroll = useHomeScroll({ store: store as unknown as Parameters<typeof useHomeScroll>[0]['store'], isEmptySession: ref(false) })
    scroll.setMessagesRef(scroller)
    return scroll
  })
  const runFrames = () => {
    for (const [id, callback] of [...frames]) {
      frames.delete(id)
      callback(0)
    }
  }
  scroller.scrollTop = 250
  await nextTick()
  store.liveManualApproval = { sessionId: 'b', toolCallId: 'ignored' }
  assert.equal(frames.size, 0)
  store.liveManualApproval = { sessionId: 'a', toolCallId: 'approval-1' }
  store.liveManualApproval = { sessionId: 'a', toolCallId: 'approval-2' }
  assert.equal(frames.size, 1)
  runFrames()
  await flush()
  assert.equal(store.selectSession.mock.callCount(), 1)
  assert.equal(store.focusedMessageId, '')
  assert.equal(scroller.scrollTop, 600)

  scroller.dispatchEvent(Object.assign(new Event('wheel'), { deltaY: -50 }))
  scroller.scrollTop = 300
  scroller.dispatchEvent(new Event('scroll'))
  scroller.scrollHeight = 1200
  scroll.settleToolExpansion()
  assert.equal(scroller.scrollTop, 300)

  store.hasNewerHistory = true
  store.focusedMessageId = 'old-again'
  store.liveManualApproval = { sessionId: 'a', toolCallId: 'approval-1' }
  runFrames()
  scroller.dispatchEvent(Object.assign(new Event('wheel'), { deltaY: -50 }))
  await flush()
  assert.equal(store.focusedMessageId, 'old-again')
  assert.equal(scroller.scrollTop, 300)
})
