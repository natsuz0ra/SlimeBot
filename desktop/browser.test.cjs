const assert = require('node:assert/strict')
const { EventEmitter } = require('node:events')
const { test } = require('node:test')
const { runInNewContext } = require('node:vm')
const { setImmediate: nextTick } = require('node:timers/promises')
const { createBrowserHost, createBrowserSession } = require('./browser.cjs')
const { startBrowserBridge } = require('./browser-bridge.cjs')

const renderer = 'http://127.0.0.1:7391'
const backend = 'http://127.0.0.1:55231'
const getProtectedOrigins = () => [renderer, backend]

function fixture({ debuggerFactory } = {}) {
  const views = new Set()
  const messages = []
  const session = {}
  const window = Object.assign(new EventEmitter(), {
    webContents: { getZoomFactor: () => 1.25, isDestroyed: () => false, send: (...args) => messages.push(args) },
    getContentBounds: () => ({ width: 1000, height: 800 }),
    isDestroyed: () => false,
    contentView: { addChildView: view => views.add(view), removeChildView: view => views.delete(view) },
  })
  class View {
    constructor(options) {
      this.options = options
      let history = []
      let index = -1
      const commit = url => this.webContents.emit('did-navigate', {}, url)
      this.webContents = Object.assign(new EventEmitter(), {
        debugger: debuggerFactory?.(),
        navigationHistory: {
          canGoBack: () => index > 0,
          canGoForward: () => index + 1 < history.length,
          goBack: () => commit(history[--index]),
          goForward: () => commit(history[++index]),
        },
        setWindowOpenHandler: handler => { this.openPopup = handler },
        async loadURL(url, options) {
          this.loadOptions = options
          this.emit('did-start-navigation', { url, isMainFrame: true })
          if (url.endsWith('/failure')) this.emit('did-fail-load', {}, -102, 'ERR_CONNECTION_REFUSED', url, true)
          else {
            history = [...history.slice(0, index + 1), url]
            index++
            commit(url)
          }
          this.emit('did-stop-loading')
        },
        reload() { this.reloaded = true },
        getTitle: () => 'Fixture',
        zoom: 1,
        getZoomFactor() { return this.zoom },
        setZoomFactor(factor) { this.zoom = factor },
        stop() { this.emit('did-stop-loading') },
        isDestroyed: () => false,
        close() { this.closed = true },
      })
    }
    setVisible(visible) { this.visible = visible }
    setBounds(bounds) { this.bounds = bounds }
    getBounds() { return this.bounds }
  }
  const host = createBrowserHost(window, { session, WebContentsView: View, getProtectedOrigins })
  return { host, views, session, messages, window }
}

test('automation opens and observes the same page as manual actions and respects session disposal', async () => {
  const { host, views, messages } = fixture()
  const run = (id, command, params = {}) => host.automate(id, command, params, new AbortController().signal)
  assert.deepEqual((await run('a', 'status')).output.tabId, null)
  assert.equal((await run('a', 'open', { url: 'localhost:5173/first' })).output.title, 'Fixture')
  assert.equal(messages.some(x => x[0] === 'desktop:browser-reveal'), false)
  const before = (await run('a', 'status')).output
  assert.deepEqual((await run('a', 'open', { show: true, size: 'wide' })).output, before)
  assert.deepEqual(messages.at(-1), ['desktop:browser-reveal', 'a', 'wide'])
  await run('b', 'open', { url: 'example.test/other', show: false })
  assert.equal(messages.filter(x => x[0] === 'desktop:browser-reveal').length, 1)
  await run('a', 'open', { show: true })
  assert.deepEqual(messages.at(-1), ['desktop:browser-reveal', 'a', 'standard'])
  host.action('a', 'navigate', 'localhost:5173/second')
  assert.equal((await run('a', 'status')).output.url, 'http://localhost:5173/second')
  assert.equal((await run('b', 'status')).output.url, 'https://example.test/other')
  assert.equal((await run('a', 'navigate', { url: backend })).output.loadError, 'blockedAddress')
  await run('a', 'discard')
  assert.match((await run('a', 'open')).error, /deleted/)
  assert.equal(views.size, 1)
  host.dispose()
  assert.equal(views.size, 0)
})

test('browser bridge authenticates and validates desktop requests before dispatch', async t => {
  const calls = []
  const bridge = await startBrowserBridge(() => ({ automate(...args) {
    calls.push(args)
    return { output: { available: true } }
  } }))
  t.after(() => bridge.close())
  const request = (body, headers = {}) => fetch(bridge.origin + '/automation', {
    method: 'POST',
    headers: { 'content-type': 'application/json', authorization: 'Bearer ' + bridge.config.token, ...headers },
    body: JSON.stringify(body),
  })
  const body = { sessionId: 'session-a', command: 'status', params: {} }
  for (const [input, headers, status] of [
    [body, { origin: 'http://untrusted.test' }, 403],
    [body, { authorization: 'Bearer wrong' }, 403],
    [body, { 'content-type': 'text/plain' }, 400],
    [{ ...body, sessionId: '../not-a-session' }, {}, 400],
    [{ ...body, command: 'open', params: { show: true, size: 'fullscreen' } }, {}, 400],
    [{ ...body, command: 'evaluate', params: { expression: '0', sessionId: 'another' } }, {}, 400],
    [{ ...body, command: 'wait_for', params: { loaded: 'false' } }, {}, 400],
    [{ ...body, command: 'wait_for', params: { timeoutMs: 5 } }, {}, 400],
    [{ ...body, params: { tooLarge: 'x'.repeat(65536) } }, {}, 413],
  ]) {
    assert.equal((await request(input, headers)).status, status)
  }
  assert.equal(calls.length, 0)
  assert.deepEqual(await (await request(body)).json(), { output: { available: true } })
  assert.deepEqual(calls[0].slice(0, 3), ['session-a', 'status', {}])
  const reveal = { show: true, size: 'wide' }
  assert.equal((await request({ ...body, command: 'open', params: reveal })).status, 200)
  assert.deepEqual(calls.at(-1).slice(0, 3), ['session-a', 'open', reveal])
  for (const loaded of [true, false]) {
    const params = { loaded }
    assert.equal((await request({ ...body, command: 'wait_for', params })).status, 200)
    assert.deepEqual(calls.at(-1).slice(0, 3), ['session-a', 'wait_for', params])
  }
})

test('the first message adopts a manually navigated draft page without replacing any saved page', async () => {
  const { host, views } = fixture()
  host.action('new_chat', 'navigate', 'http://localhost:5173/draft')
  host.action('saved', 'navigate', 'http://localhost:5173/saved')
  host.adoptDraft('saved')
  assert.equal(host.state('saved').url, 'http://localhost:5173/saved')
  host.adoptDraft('created')
  assert.equal(views.size, 2)
  assert.equal(host.state('new_chat').url, '')
  assert.equal((await host.automate('created', 'status', {}, AbortSignal.abort().constructor.timeout(500))).output.url, 'http://localhost:5173/draft')
})

test('browser fits the clipped view and restores natural zoom when expanded', () => {
  const { host, views } = fixture()
  host.action('a', 'navigate', 'example.test')
  const [view] = views
  assert.equal(view.webContents.getZoomFactor(), 1)
  for (const [x, width, height, expected] of [
    [320, 640, 640, 0.625], [0, 280, 640, 0.5], [0, 544, 264, 0.708], [0, 544, 640, 0.708],
    [0, 768, 120, 1], [0, 820, 640, 1],
  ]) {
    host.setBounds('a', { x, y: 0, width, height })
    assert.equal(view.webContents.getZoomFactor(), expected)
  }
  host.dispose()
})

test('visible pages reassert frame zoom even if Chromium reports the previous factor', t => {
  const { host, views } = fixture()
  host.setBounds('a', { x: 0, y: 0, width: 576, height: 480 })
  host.action('a', 'navigate', 'example.test')
  const [view] = views
  const contents = view.webContents
  const zoom = t.mock.method(contents, 'setZoomFactor')
  for (const event of ['dom-ready', 'did-finish-load']) {
    contents.zoom = 1
    contents.emit(event)
    assert.equal(contents.zoom, 0.75)
    contents.emit(event)
  }
  assert.equal(zoom.mock.callCount(), 4)
  host.setBounds('a', null)
  contents.emit('dom-ready')
  assert.equal(zoom.mock.callCount(), 4)
})

test('window changes reclip the selected view until disposal', () => {
  const { host, views, window } = fixture()
  host.setBounds('a', { x: 0, y: 0, width: 800, height: 480 })
  host.action('a', 'navigate', 'example.test')
  const [view] = views
  const events = ['resize', 'maximize', 'unmaximize', 'enter-full-screen', 'leave-full-screen']
  for (const [i, event] of events.entries()) {
    const width = 528 + i * 96
    window.getContentBounds = () => ({ width, height: 800 })
    window.emit(event)
    assert.equal(view.bounds.width, width)
    assert.equal(view.webContents.zoom, width / 960)
  }
  host.dispose()
  for (const event of events) assert.equal(window.listenerCount(event), 0)
})

test('new tab and window links reuse the current view and preserve Back', () => {
  const { host, views } = fixture()
  host.action('a', 'navigate', 'example.test')
  const [view] = views
  for (const disposition of ['foreground-tab', 'background-tab', 'new-window', 'default']) {
    const url = disposition === 'default' ? 'http://localhost:5173/page' : 'https://other.test/' + disposition
    assert.deepEqual(view.openPopup({ url, disposition }), { action: 'deny' })
    assert.deepEqual([...views], [view])
    assert.equal(host.state('a').url, url)
    host.action('a', 'back')
    assert.equal(host.state('a').url, 'https://example.test/')
  }
})

test('new window forms forward the post data and multipart boundary', () => {
  const { host, views } = fixture()
  host.action('a', 'navigate', 'example.test')
  const [view] = views
  const data = [{ type: 'rawData', bytes: Buffer.from('a=b') }]
  for (const [contentType, boundary, header] of [
    ['application/x-www-form-urlencoded', undefined, 'application/x-www-form-urlencoded'],
    ['multipart/form-data', 'abc', 'multipart/form-data; boundary=abc'],
  ]) {
    const postBody = { data, contentType, boundary }
    assert.deepEqual(view.openPopup({ url: 'https://example.test/post', postBody }), { action: 'deny' })
    assert.deepEqual(view.webContents.loadOptions, { postData: data, extraHeaders: 'content-type: ' + header })
  }
})

test('blocked popup probes and downloads leave the page untouched', () => {
  const { host, views, messages } = fixture()
  host.action('a', 'navigate', 'example.test')
  const [view] = views
  const before = messages.length
  const urls = [backend, renderer, 'http://localhost:7391', 'about:blank', 'javascript:void(0)', 'file:///a', 'data:,a', '']
  for (const details of [undefined, { disposition: 'save-to-disk', url: 'https://other.test/' }, ...urls.map(url => ({ url }))]) {
    assert.deepEqual(view.openPopup(details), { action: 'deny' })
    assert.equal(messages.length, before)
    assert.equal(host.state('a').url, 'https://example.test/')
  }
})

test('session views retain independent history, hide behind dialogs and release on close', () => {
  const { host, views, session } = fixture()
  const bounds = { x: 440, y: 64, width: 420, height: 640 }
  host.setBounds('a', bounds)
  host.action('a', 'navigate', 'localhost:5173/one')
  host.action('a', 'navigate', 'example.test/two')
  const [a] = views
  assert.equal(a.options.webPreferences.session, session)
  assert.equal(a.options.webPreferences.sandbox, true)
  assert.equal(a.options.webPreferences.contextIsolation, true)
  assert.equal(a.options.webPreferences.nodeIntegration, false)
  assert.equal(a.options.webPreferences.preload, undefined)
  assert.equal(a.visible, true)
  assert.deepEqual(a.bounds, { x: 550, y: 80, width: 450, height: 720 })
  assert.equal(host.state('a').url, 'https://example.test/two')
  host.action('a', 'back')
  assert.equal(host.state('a').url, 'http://localhost:5173/one')
  assert.equal(host.state('a').canGoForward, true)

  host.setBounds('b', bounds)
  host.action('b', 'navigate', '127.0.0.1:9000/failure')
  const [, b] = views
  assert.equal(a.visible, false)
  assert.equal(b.visible, false)
  assert.equal(host.state('b').error, 'loadFailed')
  host.action('b', 'navigate', 'http://127.0.0.1:9000/success')
  assert.equal(b.visible, true)
  assert.equal(host.state('b').error, '')
  host.action('b', 'reload')
  assert.equal(b.webContents.reloaded, true)
  host.setBounds('b', null)
  assert.equal(b.visible, false)
  host.setBounds('a', bounds)
  host.setBounds('b', null)
  assert.equal(a.visible, true)
  host.action('a', 'forward')
  assert.equal(host.state('a').url, 'https://example.test/two')

  host.close('b')
  assert.equal(b.webContents.closed, true)
  assert.equal(host.state('b').url, '')
  host.dispose()
  assert.equal(a.webContents.closed, true)
  assert.equal(views.size, 0)
})

test('destroyed browser views no longer report themselves visible', async () => {
  const { host, views } = fixture()
  const status = async () => (await host.automate('a', 'status', {}, new AbortController().signal)).output
  host.setBounds('a', { x: 440, y: 64, width: 420, height: 640 })
  host.action('a', 'navigate', 'localhost:5173/one')
  const [view] = views
  assert.equal((await status()).visible, true)
  view.webContents.emit('destroyed')
  assert.equal((await status()).visible, false)
  assert.equal(host.state('a').error, 'loadFailed')
})

test('protected desktop origins, non-HTTP navigation, popups and guest permissions are blocked', () => {
  const { host, views } = fixture()
  const browserSession = Object.assign(new EventEmitter(), {
    setPermissionCheckHandler(handler) { this.check = handler },
    setPermissionRequestHandler(handler) { this.request = handler },
    webRequest: { onBeforeRequest(handler) { this.handle = handler } },
  })
  const sessionAPI = { fromPartition(partition) {
    assert.equal(partition, 'slimebot-browser')
    return browserSession
  } }
  for (let i = 0; i < 2; i++) assert.equal(createBrowserSession(sessionAPI, getProtectedOrigins), browserSession)
  assert.equal(browserSession.listenerCount('will-download'), 1)
  let preventedDownloads = 0
  browserSession.emit('will-download', { preventDefault: () => { preventedDownloads++ } })
  assert.equal(preventedDownloads, 1)
  assert.equal(browserSession.check({}, 'media'), false)
  browserSession.request({}, 'media', allowed => assert.equal(allowed, false))
  for (const url of [`${backend}/api/sessions`, 'ws://localhost:7391/ws/chat', 'http://[::ffff:127.0.0.1]:55231/', 'http://[::ffff:0:0]:55231/']) {
    browserSession.webRequest.handle({ url }, result => assert.equal(result.cancel, true))
  }
  browserSession.webRequest.handle({ url: 'http://localhost:5173/' }, result => assert.equal(result.cancel, false))

  for (const url of ['127.1:55231/api/sessions', 'http://[::ffff:0:0]:55231/']) {
    host.action('a', 'navigate', url)
    assert.equal(host.state('a').error, 'blockedAddress')
  }
  host.action('a', 'navigate', 'file:///test')
  assert.equal(host.state('a').error, 'invalidAddress')
  assert.equal(views.size, 0)
  host.action('a', 'navigate', 'dev.local:5173/')
  const [view] = views
  assert.equal(host.state('a').url, 'http://dev.local:5173/')
  assert.deepEqual(view.openPopup(), { action: 'deny' })
  let redirectPrevented = false
  view.webContents.emit('will-redirect', { preventDefault: () => { redirectPrevented = true } }, 'https://example.test/next', false, true)
  assert.equal(redirectPrevented, false)
  for (const [event, url, error] of [
    ['will-frame-navigate', 'slimebot:settings', 'invalidAddress'],
    ['will-redirect', `${renderer}/api/sessions`, 'blockedAddress'],
  ]) {
    let prevented = false
    const eventTarget = { preventDefault: () => { prevented = true } }
    if (event === 'will-redirect') view.webContents.emit(event, eventTarget, url, false, true)
    else view.webContents.emit(event, { ...eventTarget, url, isMainFrame: true })
    assert.equal(prevented, true)
    assert.equal(host.state('a').error, error)
  }
})

test('about:blank and about:srcdoc are allowed only for subframe navigation', () => {
  const { host, views } = fixture()
  host.action('a', 'navigate', 'example.test')
  const [{ webContents }] = views
  for (const isMainFrame of [false, true]) {
    for (const url of ['about:blank', 'about:srcdoc']) {
      for (const name of ['will-frame-navigate', 'will-redirect']) {
        let prevented = false
        webContents.emit(name, { url, isMainFrame, preventDefault: () => { prevented = true } }, url, false, isMainFrame)
        assert.equal(prevented, isMainFrame, `${name} ${url} main frame=${isMainFrame}`)
      }
      assert.equal(host.state('a').error, isMainFrame ? 'invalidAddress' : '')
      assert.equal(host.state('a').url, 'https://example.test/')
    }
  }
})

function automationFixture(handleCommand) {
  const calls = []
  const worlds = new Map()
  const objects = new Map()
  let attached = false
  const element = {
    isConnected: true, localName: 'input', getAttribute: () => null,
    getClientRects: () => [{}], matches: selector => selector.startsWith('textarea'),
    scrollIntoView() {}, focus() {},
  }
  const cdp = Object.assign(new EventEmitter(), {
    isAttached: () => attached,
    attach() { attached = true },
    detach() { attached = false; worlds.clear(); this.emit('detach') },
    async sendCommand(method, args) {
      calls.push([method, args])
      const response = handleCommand?.(method, args)
      if (response !== undefined) return response
      if (method === 'Page.getFrameTree') return { frameTree: { frame: { id: 'fixture-frame' } } }
      if (method === 'Page.createIsolatedWorld') {
        const contextId = calls.length
        worlds.set(contextId, {
          TextEncoder, setTimeout: () => 1,
          document: { body: { innerText: 'Fixture' }, querySelectorAll: () => [element], querySelector: () => element },
          getComputedStyle: () => ({ visibility: 'visible' }),
        })
        return { executionContextId: contextId }
      }
      if (method === 'Runtime.evaluate') {
        const value = await runInNewContext(args.expression, worlds.get(args.contextId))
        if (args.returnByValue) return { result: { value } }
        const objectId = String(calls.length)
        objects.set(objectId, { contextId: args.contextId, value })
        return { result: { objectId } }
      }
      if (method === 'Runtime.callFunctionOn') {
        const { contextId, value } = objects.get(args.objectId)
        const serialize = runInNewContext(`(${args.functionDeclaration})`, worlds.get(contextId))
        return { result: { value: serialize.call(value) } }
      }
      if (method === 'Runtime.releaseObjectGroup') objects.clear()
      return {}
    },
  })
  const { host, views } = fixture({ debuggerFactory: () => cdp })
  host.action('a', 'navigate', 'example.test')
  const [{ webContents }] = views
  const run = (command, params = {}, signal = new AbortController().signal) => host.automate('a', command, params, signal)
  return { run, webContents, calls, cdp }
}

test('same-document navigation preserves the automation world and invalidates snapshot refs', async () => {
  const { run, webContents, calls } = automationFixture()
  const initial = await run('snapshot')
  const url = 'https://example.test/#section'
  webContents.emit('did-start-navigation', { url, isMainFrame: true, isSameDocument: true })
  webContents.emit('did-navigate-in-page', {}, url, true)
  assert.match((await run('type', { ref: initial.output.elements[0].ref, text: 'value' })).error, /stale/)
  assert.equal((await run('snapshot')).output.url, url)
  assert.equal(calls.filter(([method]) => method === 'Page.createIsolatedWorld').length, 1)
  await run('navigate', { url: 'https://example.test/other' })
  assert.equal((await run('snapshot')).output.url, 'https://example.test/other')
  assert.equal(calls.filter(([method]) => method === 'Page.createIsolatedWorld').length, 2)
})

test('evaluate uses a separate world and the main process enforces a 16 KiB JSON result limit', async () => {
  let returnedJSON
  const { run, calls } = automationFixture(method => method === 'Runtime.callFunctionOn' && returnedJSON !== undefined
    ? { result: { value: { json: returnedJSON } } } : undefined)
  const snapshot = await run('snapshot')
  const isolated = await run('evaluate', { expression: 'typeof globalThis.slimebotSnapshotTargets' })
  assert.equal(isolated.output.value, 'undefined')
  assert.equal(isolated.output.untrustedPageData, true)
  assert.deepEqual(calls.filter(([method]) => method === 'Page.createIsolatedWorld').map(([, args]) => args.worldName),
    ['SlimeBot browser automation', 'SlimeBot browser evaluation'])
  assert.ok((await run('type', { ref: snapshot.output.elements[0].ref, text: 'value' })).output)
  assert.match((await run('evaluate', { expression: '"x".repeat(16384)' })).error, /size limit/)
  const boundary = 'é'.repeat(8191)
  returnedJSON = JSON.stringify(boundary)
  assert.equal((await run('evaluate', { expression: '0' })).output.value, boundary)
  returnedJSON = JSON.stringify(boundary + 'é')
  assert.match((await run('evaluate', { expression: '0' })).error, /size limit/)
})

test('macOS type replacement dispatches the selectAll editing command before inserting text', async t => {
  t.mock.property(process, 'platform', 'darwin')
  const { run, calls } = automationFixture()
  assert.ok((await run('type', { selector: 'input', replace: true, text: 'replacement' })).output)
  const input = calls.filter(([method]) => method.startsWith('Input.'))
  assert.deepEqual(input, [
    ['Input.dispatchKeyEvent', { type: 'keyDown', key: 'a', code: 'KeyA', modifiers: 4, windowsVirtualKeyCode: 65, commands: ['selectAll'] }],
    ['Input.dispatchKeyEvent', { type: 'keyUp', key: 'a', code: 'KeyA', modifiers: 4, windowsVirtualKeyCode: 65 }],
    ['Input.insertText', { text: 'replacement' }],
  ])
  calls.length = 0
  assert.ok((await run('type', { selector: 'input', replace: false, text: 'append' })).output)
  assert.deepEqual(calls.filter(([method]) => method.startsWith('Input.')), [['Input.insertText', { text: 'append' }]])
})

test('aborting returns promptly and keeps the page busy until the underlying command settles', async () => {
  const { promise: entered, resolve: enter } = Promise.withResolvers()
  const { promise: pending, resolve: settle } = Promise.withResolvers()
  let hold = true
  const { run, cdp } = automationFixture(method => {
    if (method !== 'Runtime.evaluate' || !hold) return
    hold = false
    enter()
    return pending
  })
  const controller = new AbortController()
  const operation = run('snapshot', {}, controller.signal)
  await entered
  controller.abort()
  assert.match((await operation).error, /canceled/)
  assert.equal(cdp.isAttached(), false)
  assert.match((await run('snapshot')).error, /busy/)
  settle({ result: { value: { json: '{}' } } })
  await nextTick()
  assert.equal((await run('snapshot')).output.text, 'Fixture')
})

test('wait_for loaded true waits for navigation while false permits a loading page', async () => {
  const { run, webContents } = automationFixture()
  const url = 'https://example.test/next'
  webContents.emit('did-start-navigation', { url, isMainFrame: true })
  assert.equal((await run('wait_for', { loaded: false })).output.loading, true)
  assert.match((await run('wait_for', { loaded: true, timeoutMs: 5 })).error, /Timed out/)
  const loading = run('wait_for', { loaded: true, timeoutMs: 500 })
  webContents.emit('did-navigate', {}, url)
  webContents.emit('did-stop-loading')
  assert.equal((await loading).output.loading, false)
  webContents.emit('did-fail-load', {}, -102, 'ERR_CONNECTION_REFUSED', url, true)
  assert.match((await run('wait_for', { loaded: true })).error, /failed to load/)
  assert.equal((await run('wait_for', { loaded: false })).output.loadError, 'loadFailed')
})
