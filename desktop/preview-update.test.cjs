const assert = require('node:assert/strict')
const { EventEmitter, once } = require('node:events')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const { test } = require('node:test')
const { runInNewContext } = require('node:vm')

const apiUrl = 'https://api.github.com/repos/natsuz0ra/SlimeBot/releases/latest'
const webUrl = 'https://github.com/natsuz0ra/SlimeBot/releases/latest'
const tagPath = '/natsuz0ra/SlimeBot/releases/tag/'
const ttl = 10 * 60 * 1000
const mainSource = readFileSync(join(__dirname, 'main.cjs'), 'utf8')
const preloadSource = readFileSync(join(__dirname, 'preload.cjs'), 'utf8')

function setupDesktop(t, {
  version = '2.0.9',
  env = {},
  signed = false,
  autoUpdate = false,
  isPackaged = true,
  singleInstance = false,
  platform = 'win32',
  backendConnection,
  macUpdater,
  reconnectRenderer,
  updateResources = {},
  preferences = {},
} = {}) {
  let now = Date.parse('2026-12-05T00:00:00Z')
  const origin = 'http://127.0.0.1:1234'
  const ipcEvents = new EventEmitter()
  const sender = {
    mainFrame: { url: `${origin}/` },
    isDestroyed: () => false,
    send: (channel, ...args) => ipcEvents.emit(channel, {}, ...args),
  }
  const handlers = new Map()
  const autoUpdater = new EventEmitter()
  autoUpdater.checkForUpdates = t.mock.fn(async () => null)
  autoUpdater.downloadUpdate = t.mock.fn(async () => [])
  autoUpdater.quitAndInstall = t.mock.fn()
  const showMessageBox = t.mock.fn(async () => ({ response: 1 }))
  const scheduleTimeout = t.mock.fn()
  const hideWindow = t.mock.fn()
  const loadURL = t.mock.fn()
  const appQuit = t.mock.fn()
  const exit = t.mock.fn()
  const installMacUpdate = t.mock.fn(async () => {})
  const createMacUpdater = t.mock.fn(() => macUpdater)
  const cliStatus = t.mock.fn(() => ({ supported: platform === 'darwin', status: 'not_installed' }))
  const installCLI = t.mock.fn(() => ({ supported: true, status: 'installed' }))
  const uninstallCLI = t.mock.fn(() => ({ supported: true, status: 'not_installed' }))
  let desktop
  const processEvents = new EventEmitter()
  const electron = {
    app: Object.assign(new EventEmitter(), {
      isPackaged, getVersion: () => version, getPath: name => `/test/${name}`,
      requestSingleInstanceLock: () => singleInstance,
      whenReady: () => new Promise(() => {}), quit: appQuit, exit,
    }),
    dialog: { showMessageBox },
    ipcMain: { handle: (channel, handler) => handlers.set(channel, handler) },
    ipcRenderer: {
      invoke: (channel, ...args) => handlers.get(channel)({ sender, senderFrame: sender.mainFrame }, ...args),
      on: ipcEvents.on.bind(ipcEvents),
      removeListener: ipcEvents.removeListener.bind(ipcEvents),
    },
    contextBridge: { exposeInMainWorld: (_name, value) => { desktop = value } },
  }
  const fetch = t.mock.fn()
  const context = {
    require: name => {
      if (name === 'node:fs') return {
        ...require(name),
        mkdirSync() {},
        readFileSync: () => JSON.stringify(preferences),
        writeFileSync: (_, data) => Object.assign(preferences, JSON.parse(data)),
      }
      if (name === 'electron') return electron
      if (name === 'electron-updater') return { autoUpdater }
      if (name === './package.json') return { slimebotSigned: signed, slimebotAutoUpdate: autoUpdate }
      if (name === './mac-updater.cjs') return { createMacUpdater, installAndRestart: installMacUpdate }
      if (name === './mac-cli.cjs') return {
        inspectMacCLI: cliStatus, installMacCLI: installCLI, uninstallMacCLI: uninstallCLI, readMacLoginPath: async () => '/bin',
      }
      return require(name)
    },
    process: Object.assign(processEvents, { env, platform, pid: 123, execPath: '/Applications/SlimeBot.app/Contents/MacOS/SlimeBot' }),
    Date: class extends Date { static now() { return now } },
    AbortSignal, URL, fetch, origin, sender, backendConnection, hideWindow, loadURL, reconnectRenderer, updateResources,
    setTimeout: scheduleTimeout,
  }
  const quit = runInNewContext(`${mainSource}
    window = { webContents: sender, hide: hideWindow, loadURL }
    backend = backendConnection
    backendOrigin = rendererOrigin = origin
    browserHost = updateResources.browserHost
    browserBridge = updateResources.browserBridge
    speech = updateResources.speech
    if (reconnectRenderer) startRenderer = async () => {
      rendererOrigin = backendOrigin = await reconnectRenderer()
      return rendererOrigin
    }
    registerUpdates()
    registerPanelWidths()
    registerMacCLI()
    requestQuit
  `, context, { filename: 'main.cjs' })
  runInNewContext(preloadSource, context, { filename: 'preload.cjs' })
  return {
    desktop,
    check: desktop.updateCheck,
    job: desktop.updateJob,
    apply: desktop.updateApply,
    quit, appQuit, appEvents: electron.app, processEvents,
    onAppClosing: desktop.onAppClosing,
    onAppClosingCancelled: desktop.onAppClosingCancelled,
    autoUpdater, createMacUpdater, installMacUpdate, showMessageBox, scheduleTimeout, hideWindow, loadURL, exit,
    cli: desktop.cli, handlers, cliStatus, installCLI, uninstallCLI,
    fetch,
    now: () => now,
    advance: ms => { now += ms },
    urls: () => fetch.mock.calls.map(({ arguments: [url] }) => url),
    headers: index => ({ ...fetch.mock.calls[index].arguments[1].headers }),
  }
}

function apiRelease(tag, headers = {}) {
  return Response.json({
    tag_name: tag,
    name: 'SlimeBot release',
    body: 'Release notes',
    html_url: `https://github.com${tagPath}${tag}`,
    published_at: '2026-12-05T00:00:00Z',
  }, { headers })
}

function webRelease(tag) {
  return new Response(null, { status: 302, headers: { Location: tagPath + tag } })
}

test('desktop restores each panel width after restart and resets only the requested panel', async t => {
  const preferences = { closeBehavior: 'tray' }
  const first = setupDesktop(t, { preferences }).desktop
  const keys = ['slimebot:sidebar-width', 'slimebot:rail-width', 'slimebot:inspector-width']
  for (const [index, key] of keys.entries()) await first.setPanelWidth(key, 240 + index)
  const restored = setupDesktop(t, { preferences }).desktop
  assert.deepEqual(await Promise.all(keys.map(key => restored.getPanelWidth(key))), [240, 241, 242])
  await restored.setPanelWidth(keys[1], null)
  assert.deepEqual(await Promise.all(keys.map(key => restored.getPanelWidth(key))), [240, null, 242])
  assert.equal(preferences.closeBehavior, 'tray')
  await assert.rejects(async () => restored.setPanelWidth('closeBehavior', 300), /Invalid panel/)
  await assert.rejects(async () => restored.setPanelWidth(keys[0], -1), /Invalid panel/)
})

test('preview check caches API releases, honors force, and refreshes the TTL on 304', async t => {
  const app = setupDesktop(t, { env: { SLIMEBOT_GITHUB_TOKEN: ' dedicated ', GITHUB_TOKEN: 'generic' } })
  app.fetch.mock.mockImplementationOnce(() => apiRelease('v2.1.0', { ETag: '"release-1"' }))
  const first = await app.check()
  assert.equal(first.releaseNotes, 'Release notes')
  assert.equal(first.updateAvailable, true)
  assert.deepEqual(app.headers(0), {
    Accept: 'application/vnd.github+json',
    'User-Agent': 'SlimeBot-Desktop',
    Authorization: 'Bearer dedicated',
  })

  app.advance(ttl - 1)
  assert.deepEqual(await app.check(), first)
  assert.deepEqual(app.urls(), [apiUrl])

  app.fetch.mock.mockImplementationOnce(() => new Response(null, { status: 304, headers: { ETag: '"release-2"' } }))
  const refreshed = await Promise.all([app.check(true), app.check(true)])
  assert.deepEqual(refreshed, [first, first])
  assert.deepEqual(app.urls(), [apiUrl, apiUrl])
  assert.equal(app.headers(1)['If-None-Match'], '"release-1"')
  app.advance(ttl - 1)
  assert.deepEqual(await app.check(), first)
  assert.deepEqual(app.urls(), [apiUrl, apiUrl])

  app.advance(1)
  app.fetch.mock.mockImplementationOnce(() => new Response(null, { status: 304 }))
  assert.deepEqual(await app.check(), first)
  assert.equal(app.headers(2)['If-None-Match'], '"release-2"')
})

test('API rate limiting resolves the web release and skips the API until reset', async t => {
  const app = setupDesktop(t, { env: { GH_TOKEN: 'gh-token' } })
  app.fetch.mock.mockImplementationOnce(() => new Response('Forbidden', {
    status: 403,
    headers: { 'X-RateLimit-Remaining': '0', 'X-RateLimit-Reset': String(app.now() / 1000 + 120), 'Retry-After': '30' },
  }))
  app.fetch.mock.mockImplementationOnce(() => webRelease('%762.1.0'), 1)
  assert.deepEqual({ ...await app.check(true) }, {
    current: 'v2.0.9',
    latest: 'v2.1.0',
    updateAvailable: true,
    canApply: false,
    reason: 'In-app updates are unavailable on this platform; download the installer from Releases',
    releaseName: 'v2.1.0',
    releaseNotes: '',
    releaseUrl: `https://github.com${tagPath}%762.1.0`,
    publishedAt: '',
    assetName: '',
    manualHint: 'In-app updates are unavailable on this platform; download the installer from Releases',
  })
  assert.equal(app.headers(0).Authorization, 'Bearer gh-token')
  assert.deepEqual(app.headers(1), { 'User-Agent': 'SlimeBot-Desktop' })
  assert.equal(app.fetch.mock.calls[1].arguments[1].redirect, 'manual')

  app.advance(119_999)
  app.fetch.mock.mockImplementationOnce(() => webRelease('v2.1.1'), 2)
  assert.equal((await app.check(true)).latest, 'v2.1.1')
  assert.deepEqual(app.urls(), [apiUrl, webUrl, webUrl])

  app.advance(1)
  app.fetch.mock.mockImplementationOnce(() => apiRelease('v2.1.1'), 3)
  assert.equal((await app.check(true)).releaseNotes, 'Release notes')
  assert.deepEqual(app.urls(), [apiUrl, webUrl, webUrl, apiUrl])
})

test('a secondary rate limit uses Retry-After and serves the cached release if the web request fails', async t => {
  const app = setupDesktop(t)
  app.fetch.mock.mockImplementationOnce(() => apiRelease('v2.1.0', { ETag: '"api-release"' }))
  const cached = await app.check()
  app.fetch.mock.mockImplementationOnce(() => new Response('Secondary rate limit', {
    status: 429, headers: { 'Retry-After': new Date(app.now() + 5000).toUTCString() },
  }), 1)
  app.fetch.mock.mockImplementationOnce(() => new Response(null, { status: 503 }), 2)
  assert.deepEqual(await app.check(true), cached)

  app.advance(4999)
  app.fetch.mock.mockImplementationOnce(() => webRelease('v2.1.1'), 3)
  assert.equal((await app.check(true)).latest, 'v2.1.1')
  app.advance(1)
  app.fetch.mock.mockImplementationOnce(() => apiRelease('v2.1.1'), 4)
  await app.check(true)
  assert.equal(app.headers(4)['If-None-Match'], '"api-release"')
  assert.deepEqual(app.urls(), [apiUrl, apiUrl, webUrl, webUrl, apiUrl])
})

test('an invalid fallback redirect yields a clear error and the default cooldown', async t => {
  const app = setupDesktop(t)
  app.fetch.mock.mockImplementationOnce(() => new Response('API rate limit exceeded', { status: 403 }))
  app.fetch.mock.mockImplementationOnce(() => new Response(null, {
    status: 302, headers: { Location: `https://example.com${tagPath}v2.1.0` },
  }), 1)
  await assert.rejects(app.check(), /GitHub is rate limiting update checks/)

  app.advance(ttl - 1)
  app.fetch.mock.mockImplementationOnce(() => webRelease('v2.1.0'), 2)
  assert.equal((await app.check()).latest, 'v2.1.0')
  app.advance(1)
  app.fetch.mock.mockImplementationOnce(() => apiRelease('v2.1.0'), 3)
  assert.equal((await app.check(true)).latest, 'v2.1.0')
  assert.deepEqual(app.urls(), [apiUrl, webUrl, webUrl, apiUrl])
})

test('preview check compares stable version components numerically', async t => {
  const app = setupDesktop(t)
  const cases = [
    ['v3.0.0', true],
    ['v2.1.0', true],
    ['v2.0.10', true],
    ['v2.0.9', false],
    ['v2.0.8', false],
    ['v1.99.99', false],
  ]
  for (const [tag, hasUpdate] of cases) {
    app.fetch.mock.mockImplementation(() => apiRelease(tag))
    assert.equal((await app.check(true)).updateAvailable, hasUpdate, tag)
  }
})

test('Windows check errors leave the job untouched and download failures mark it failed', async t => {
  const app = setupDesktop(t, { version: '2.2.0', autoUpdate: true, signed: false })
  app.autoUpdater.checkForUpdates.mock.mockImplementationOnce(async () => {
    const error = new Error('Check unavailable')
    app.autoUpdater.emit('error', error)
    throw error
  })
  await assert.rejects(app.check(true), /Check unavailable/)
  assert.equal((await app.job()).phase, 'idle')

  app.autoUpdater.emit('update-available', { version: '2.2.1' })
  app.autoUpdater.downloadUpdate.mock.mockImplementationOnce(async () => {
    const error = new Error('Download interrupted')
    app.autoUpdater.emit('error', error)
    throw error
  })
  await app.apply()
  await new Promise(resolve => setImmediate(resolve))
  assert.equal((await app.job()).phase, 'failed')
  assert.equal((await app.job()).error, 'Download interrupted')
})

test('unsigned Windows desktop shows installer progress only after confirming the staged version', async t => {
  const events = []
  let finishShutdown
  const backendConnection = {
    detach: t.mock.fn(async () => { events.push('detach') }),
    shutdown: t.mock.fn(() => new Promise(resolve => {
      events.push('shutdown')
      finishShutdown = resolve
    })),
  }
  let finishDownload
  const app = setupDesktop(t, { version: '2.2.0', autoUpdate: true, signed: false, backendConnection })
  t.after(app.onAppClosing(() => { events.push('closing') }))
  app.autoUpdater.checkForUpdates.mock.mockImplementationOnce(async () => {
    const info = {
      version: '2.2.1',
      releaseDate: '2026-12-06T08:00:00Z',
      releaseNotes: '<ul><li><strong>Fix</strong>: enable updates</li></ul><hr><ul><li><strong>修复</strong>：启用更新</li></ul>',
    }
    app.autoUpdater.emit('update-available', info)
    return { updateInfo: info }
  })
  app.fetch.mock.mockImplementationOnce(() => apiRelease('v2.2.1'))
  const checked = await app.check(true)
  assert.equal(checked.canApply, true)
  assert.equal(checked.updateAvailable, true)
  assert.equal(checked.latest, 'v2.2.1')
  assert.equal(checked.releaseNotes, 'Release notes')

  app.autoUpdater.downloadUpdate.mock.mockImplementationOnce(() => new Promise(resolve => { finishDownload = resolve }))
  const started = await app.apply()
  assert.equal(started.phase, 'downloading')
  assert.equal(started.target, 'v2.2.1')
  assert.equal(app.autoUpdater.downloadUpdate.mock.callCount(), 1)
  assert.equal((await app.apply()).phase, 'downloading')
  assert.equal(app.autoUpdater.downloadUpdate.mock.callCount(), 1)

  app.autoUpdater.emit('download-progress', { transferred: 50, total: 100, percent: 50.9 })
  assert.equal((await app.job()).progressPercent, 50)

  finishDownload([])
  app.autoUpdater.emit('update-downloaded')
  assert.equal((await app.job()).phase, 'ready')

  assert.equal((await app.apply()).phase, 'ready')
  assert.equal((await app.apply('v2.2.2')).phase, 'ready')
  assert.deepEqual(events, [])
  const applying = app.apply('v2.2.1')
  await new Promise(resolve => setImmediate(resolve))
  assert.equal((await app.apply('v2.2.1')).phase, 'installing')
  assert.equal(app.showMessageBox.mock.callCount(), 0)
  assert.deepEqual(events, ['closing', 'detach', 'shutdown'])
  assert.equal(app.autoUpdater.quitAndInstall.mock.callCount(), 0)

  finishShutdown()
  assert.equal((await applying).phase, 'installing')
  assert.deepEqual(app.autoUpdater.quitAndInstall.mock.calls.map(call => [...call.arguments]), [[false, true]])
  assert.equal(app.autoUpdater.autoRunAppAfterInstall, true)
})

test('quit signals the renderer before detaching from the service', async t => {
  const events = []
  const app = setupDesktop(t, { backendConnection: { detach: async () => events.push('detach') } })
  t.after(app.onAppClosing(() => { events.push('closing') }))
  app.showMessageBox.mock.mockImplementationOnce(async () => ({ response: 0 }))
  await app.quit()
  assert.deepEqual(events, [])
  await app.quit()
  assert.deepEqual(events, ['closing', 'detach'])
})

test('the packaged macOS app cleans up on the CLI update signal without waiting for a quit prompt', async t => {
  const events = []
  const app = setupDesktop(t, {
    platform: 'darwin', singleInstance: true,
    backendConnection: { detach: async () => events.push('detach') },
    updateResources: {
      browserBridge: { close: () => events.push('close bridge') },
      speech: { close: () => events.push('close speech') },
    },
  })
  const preventDefault = t.mock.fn()
  t.after(app.onAppClosing(() => events.push('closing')))
  let finishConfirmation
  app.showMessageBox.mock.mockImplementationOnce(() => new Promise(resolve => { finishConfirmation = resolve }))
  app.appEvents.emit('before-quit', { preventDefault })
  assert.equal(preventDefault.mock.callCount(), 1)
  assert.equal(app.showMessageBox.mock.callCount(), 1)
  assert.deepEqual(events, [])

  app.processEvents.emit('SIGTERM')
  app.processEvents.emit('SIGTERM')
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(events, ['closing', 'detach', 'close bridge', 'close speech'])
  assert.equal(app.showMessageBox.mock.callCount(), 1)
  assert.equal(app.appQuit.mock.callCount(), 1)
  finishConfirmation({ response: 1 })
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(app.appQuit.mock.callCount(), 1)
})

test('only the packaged macOS primary instance handles the CLI update signal', t => {
  for (const options of [
    { platform: 'darwin', isPackaged: false, singleInstance: true },
    { platform: 'darwin' },
    { platform: 'win32', singleInstance: true },
  ]) {
    const app = setupDesktop(t, options)
    assert.equal(app.processEvents.listenerCount('SIGTERM'), 0)
  }
})

test('Windows updater failure restores the service and the ready job', async t => {
  const events = []
  const app = setupDesktop(t, {
    autoUpdate: true,
    reconnectRenderer: async () => {
      events.push('recovered')
      return 'http://127.0.0.1:1234'
    },
  })
  t.after(app.onAppClosing(() => { events.push('closing') }))
  t.after(app.onAppClosingCancelled(() => { events.push('resumed') }))
  app.autoUpdater.emit('update-available', { version: '2.2.3' })
  await app.apply()
  app.autoUpdater.emit('update-downloaded')
  app.autoUpdater.quitAndInstall.mock.mockImplementationOnce(() => {
    app.autoUpdater.emit('error', new Error('Could not start installer'))
  })
  const result = await app.apply('v2.2.3')
  assert.equal(result.phase, 'ready')
  assert.equal(result.error, 'Could not start installer')
  assert.deepEqual(events, ['closing', 'recovered', 'resumed'])
  assert.equal((await app.apply('v2.2.3')).phase, 'installing')
})

test('auto-update falls back to formatted updater HTML notes when GitHub API fails', async t => {
  const app = setupDesktop(t, { version: '2.2.0', autoUpdate: true, signed: false })
  app.autoUpdater.checkForUpdates.mock.mockImplementationOnce(async () => {
    const info = {
      version: '2.2.1',
      releaseNotes: '<ul><li><strong>Fix</strong>: <code>updater</code></li></ul><hr><ul><li><strong>修复</strong>：自动更新</li></ul>',
    }
    app.autoUpdater.emit('update-available', info)
    return { updateInfo: info }
  })
  app.fetch.mock.mockImplementationOnce(() => new Response('Unavailable', { status: 503 }))
  const checked = await app.check(true)
  assert.equal(checked.canApply, true)
  assert.match(checked.releaseNotes, /- \*\*Fix\*\*: `updater`/)
  assert.match(checked.releaseNotes, /------/)
  assert.match(checked.releaseNotes, /- \*\*修复\*\*：自动更新/)
})

test('development mode and older unsigned macOS builds keep the manual fallback', async t => {
  const devApp = setupDesktop(t, { version: '2.2.0', autoUpdate: true, signed: true, platform: 'darwin', isPackaged: false })
  devApp.fetch.mock.mockImplementationOnce(() => apiRelease('v2.2.1'))
  const devCheck = await devApp.check(true)
  assert.equal(devCheck.canApply, false)
  assert.match(devCheck.reason, /development mode/)

  const macApp = setupDesktop(t, { version: '2.2.0', platform: 'darwin' })
  macApp.fetch.mock.mockImplementationOnce(() => apiRelease('v2.2.1'))
  const macCheck = await macApp.check(true)
  assert.equal(macCheck.canApply, false)
  assert.match(macCheck.reason, /unavailable on this platform/)
  for (const app of [devApp, macApp]) {
    assert.equal(app.createMacUpdater.mock.callCount(), 0)
    assert.equal(app.autoUpdater.checkForUpdates.mock.callCount(), 0)
  }
})

test('signed macOS uses electron-updater', async t => {
  const app = setupDesktop(t, { version: '2.2.0', signed: true, platform: 'darwin' })
  app.autoUpdater.checkForUpdates.mock.mockImplementationOnce(async () => {
    const info = { version: '2.2.1' }
    app.autoUpdater.emit('update-available', info)
    return { updateInfo: info }
  })
  app.fetch.mock.mockImplementationOnce(() => apiRelease('v2.2.1'))
  assert.equal((await app.check()).canApply, true)
  assert.equal(app.createMacUpdater.mock.callCount(), 0)
  assert.equal((await app.apply()).phase, 'downloading')
  assert.equal(app.autoUpdater.downloadUpdate.mock.callCount(), 1)
})

test('unsigned macOS downloads and installs through the self-updater', async t => {
  const events = []
  const staged = { appPath: '/Applications/SlimeBot.app', stagingDir: '/test/temp/stage', stagedAppPath: '/test/temp/stage/extracted/SlimeBot.app' }
  const macUpdater = {
    check: t.mock.fn(async () => ({ latest: 'v2.2.1', canApply: true })),
    download: t.mock.fn(onProgress => new Promise(resolve => {
      onProgress({ transferred: 12, total: 25, percent: 48 })
      finishDownload = () => resolve(staged)
    })),
  }
  let finishDownload
  const app = setupDesktop(t, {
    version: '2.2.0', autoUpdate: true, platform: 'darwin', macUpdater,
    backendConnection: { detach: async () => { events.push('detach') }, shutdown: async () => { events.push('shutdown') } },
    updateResources: {
      browserHost: { dispose: () => { events.push('dispose') } }, browserBridge: { close: () => { events.push('close bridge') } },
      speech: { close: async () => { events.push('close speech') } },
    },
  })
  app.installMacUpdate.mock.mockImplementationOnce(async () => { events.push('launch helper') })
  assert.equal((await app.check()).latest, 'v2.2.1')
  const [{ releaseNotes }] = app.createMacUpdater.mock.calls[0].arguments
  app.fetch.mock.mockImplementationOnce(() => apiRelease('v2.2.1'))
  assert.equal(await releaseNotes('v2.2.1'), 'Release notes')
  assert.equal((await app.apply()).phase, 'downloading')
  assert.equal((await app.job()).progressPercent, 48)
  assert.equal((await app.apply()).phase, 'downloading')
  assert.equal(macUpdater.download.mock.callCount(), 1)
  assert.equal(app.autoUpdater.checkForUpdates.mock.callCount(), 0)
  assert.equal(app.autoUpdater.downloadUpdate.mock.callCount(), 0)
  finishDownload()
  await new Promise(resolve => setImmediate(resolve))
  assert.equal((await app.job()).phase, 'ready')
  assert.equal((await app.apply()).phase, 'ready')
  assert.equal((await app.apply('v2.2.1')).phase, 'installing')
  assert.equal(app.showMessageBox.mock.callCount(), 0)
  assert.deepEqual(events, ['detach', 'shutdown', 'dispose', 'close bridge', 'close speech', 'launch helper'])
  assert.deepEqual({ ...app.installMacUpdate.mock.calls[0].arguments[0] }, { ...staged, pid: 123 })
  assert.equal(app.exit.mock.callCount(), 0)
  app.scheduleTimeout.mock.calls[0].arguments[0]()
  assert.deepEqual([...app.exit.mock.calls[0].arguments], [0])
  assert.equal(app.autoUpdater.quitAndInstall.mock.callCount(), 0)
})

test('macOS update recovery reconnects after backend or elevation failures and allows retrying the same staged app', async t => {
  const reconnectRenderer = t.mock.fn(async () => 'http://127.0.0.1:1234')
  const shutdown = t.mock.fn(async () => { throw new Error('backend shutdown failed') })
  const macUpdater = { check: async () => ({ latest: 'v2.2.1', canApply: true }), download: t.mock.fn(async () => ({})) }
  const app = setupDesktop(t, {
    autoUpdate: true, platform: 'darwin', macUpdater, reconnectRenderer,
    backendConnection: { detach: async () => {}, shutdown },
  })
  const closingCancelled = t.mock.fn()
  t.after(app.onAppClosingCancelled(closingCancelled))
  await app.check()
  await app.apply()
  await new Promise(resolve => setImmediate(resolve))
  const backendFailure = await app.apply('v2.2.1')
  assert.equal(backendFailure.phase, 'ready')
  assert.equal(backendFailure.error, 'backend shutdown failed')
  assert.equal(app.installMacUpdate.mock.callCount(), 0)
  app.installMacUpdate.mock.mockImplementationOnce(async () => { throw new Error('Administrator authorization was canceled') })
  const elevationFailure = await app.apply('v2.2.1')
  assert.equal(elevationFailure.phase, 'ready')
  assert.match(elevationFailure.error, /canceled/)
  assert.equal(reconnectRenderer.mock.callCount(), 2)
  assert.equal(app.scheduleTimeout.mock.callCount(), 0)
  assert.deepEqual(closingCancelled.mock.calls.map(call => call.arguments[0]), [
    'backend shutdown failed', 'Administrator authorization was canceled',
  ])
  assert.equal(app.showMessageBox.mock.callCount(), 0)
  assert.equal((await app.apply('v2.2.1')).phase, 'installing')
  assert.equal(macUpdater.download.mock.callCount(), 1)
})

test('macOS CLI preload methods use verified desktop IPC handlers', async t => {
  const app = setupDesktop(t, { platform: 'darwin' })
  assert.equal(Object.isFrozen(app.cli), true)
  for (const [action, spy] of [['status', app.cliStatus], ['install', app.installCLI], ['uninstall', app.uninstallCLI]]) {
    await assert.rejects(app.handlers.get(`desktop:cli-${action}`)({ sender: {} }), /Untrusted desktop request/)
    assert.equal(spy.mock.callCount(), 0)
    await app.cli[action]()
    assert.equal(spy.mock.callCount(), 1)
    assert.equal(spy.mock.calls[0].arguments[0].loginPath, '/bin')
  }
})
