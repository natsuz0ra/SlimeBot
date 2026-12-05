const assert = require('node:assert/strict')
const { EventEmitter } = require('node:events')
const { test } = require('node:test')
const { createBrowserHost, createBrowserSession } = require('./browser.cjs')
const { startBrowserBridge } = require('./browser-bridge.cjs')

const renderer = 'http://127.0.0.1:7391'
const backend = 'http://127.0.0.1:55231'
const getProtectedOrigins = () => [renderer, backend]

function fixture() {
  const views = new Set()
  const messages = []
  const session = {}
  const window = {
    webContents: { getZoomFactor: () => 1.25, isDestroyed: () => false, send: (...args) => messages.push(args) },
    getContentBounds: () => ({ width: 1000, height: 800 }),
    isDestroyed: () => false,
    contentView: { addChildView: view => views.add(view), removeChildView: view => views.delete(view) },
  }
  class View {
    constructor(options) {
      this.options = options
      let history = []
      let index = -1
      const commit = url => this.webContents.emit('did-navigate', {}, url)
      this.webContents = Object.assign(new EventEmitter(), {
        navigationHistory: {
          canGoBack: () => index > 0,
          canGoForward: () => index + 1 < history.length,
          goBack: () => commit(history[--index]),
          goForward: () => commit(history[++index]),
        },
        setWindowOpenHandler: handler => { this.openPopup = handler },
        async loadURL(url) {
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
        stop() { this.emit('did-stop-loading') },
        isDestroyed: () => false,
        close() { this.closed = true },
      })
    }
    setVisible(visible) { this.visible = visible }
    setBounds(bounds) { this.bounds = bounds }
  }
  const host = createBrowserHost(window, { session, WebContentsView: View, getProtectedOrigins })
  return { host, views, session, messages }
}

test('automation opens and observes the same page as manual actions and respects session disposal', async () => {
  const { host, views, messages } = fixture()
  const run = (id, command, params = {}) => host.automate(id, command, params, new AbortController().signal)
  assert.deepEqual((await run('a', 'status')).output.tabId, null)
  assert.equal((await run('a', 'open', { url: 'localhost:5173/first' })).output.title, 'Fixture')
  assert.deepEqual(messages.find(x => x[0] === 'desktop:browser-reveal'), ['desktop:browser-reveal', 'a'])
  await run('b', 'open', { url: 'example.test/other', show: false })
  assert.equal(messages.filter(x => x[0] === 'desktop:browser-reveal').length, 1)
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
    [{ ...body, command: 'evaluate', params: { expression: '0', sessionId: 'another' } }, {}, 400],
    [{ ...body, params: { tooLarge: 'x'.repeat(65536) } }, {}, 413],
  ]) {
    assert.equal((await request(input, headers)).status, status)
  }
  assert.equal(calls.length, 0)
  assert.deepEqual(await (await request(body)).json(), { output: { available: true } })
  assert.deepEqual(calls[0].slice(0, 3), ['session-a', 'status', {}])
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
  assert.equal(createBrowserSession({ fromPartition(partition) {
    assert.equal(partition, 'slimebot-browser')
    return browserSession
  } }, getProtectedOrigins), browserSession)
  assert.equal(browserSession.check({}, 'media'), false)
  browserSession.request({}, 'media', allowed => assert.equal(allowed, false))
  for (const url of [`${backend}/api/sessions`, 'ws://localhost:7391/ws/chat', 'http://[::ffff:127.0.0.1]:55231/']) {
    browserSession.webRequest.handle({ url }, result => assert.equal(result.cancel, true))
  }
  browserSession.webRequest.handle({ url: 'http://localhost:5173/' }, result => assert.equal(result.cancel, false))

  host.action('a', 'navigate', '127.1:55231/api/sessions')
  assert.equal(host.state('a').error, 'blockedAddress')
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
