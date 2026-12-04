const assert = require('node:assert/strict')
const { EventEmitter, once } = require('node:events')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const { test } = require('node:test')
const { runInNewContext } = require('node:vm')

const apiUrl = 'https://api.github.com/repos/natsuz0ra/SlimeBot/releases/latest'
const webUrl = 'https://github.com/natsuz0ra/SlimeBot/releases/latest'
const tagPath = '/natsuz0ra/SlimeBot/releases/tag/'
const ttl = 15 * 60 * 1000
const mainSource = readFileSync(join(__dirname, 'main.cjs'), 'utf8')
const preloadSource = readFileSync(join(__dirname, 'preload.cjs'), 'utf8')

function setupDesktop(t, { version = '2.0.9', env = {}, signed = false, backendProcess } = {}) {
  let now = Date.parse('2026-12-05T00:00:00Z')
  const origin = 'http://127.0.0.1:1234'
  const sender = { mainFrame: { url: `${origin}/` } }
  const handlers = new Map()
  const autoUpdater = new EventEmitter()
  autoUpdater.quitAndInstall = t.mock.fn()
  const showMessageBox = t.mock.fn(async () => ({ response: 1 }))
  const scheduleTimeout = t.mock.fn()
  let desktop
  const electron = {
    app: { getVersion: () => version, requestSingleInstanceLock: () => false, quit() {} },
    dialog: { showMessageBox },
    ipcMain: { handle: (channel, handler) => handlers.set(channel, handler) },
    ipcRenderer: { invoke: (channel, ...args) => handlers.get(channel)({ sender, senderFrame: sender.mainFrame }, ...args) },
    contextBridge: { exposeInMainWorld: (_name, value) => { desktop = value } },
  }
  const fetch = t.mock.fn()
  const context = {
    require: name => {
      if (name === 'electron') return electron
      if (name === 'electron-updater') return { autoUpdater }
      if (name === './package.json') return { slimebotSigned: signed }
      return require(name)
    },
    process: { env, platform: 'win32' },
    Date: class extends Date { static now() { return now } },
    AbortSignal, URL, fetch, origin, sender, backendProcess, setTimeout: scheduleTimeout,
  }
  runInNewContext(`${mainSource}
    window = { webContents: sender }
    backend = backendProcess
    backendOrigin = rendererOrigin = origin
    registerUpdates()
  `, context, { filename: 'main.cjs' })
  runInNewContext(preloadSource, context, { filename: 'preload.cjs' })
  return {
    check: desktop.updateCheck,
    apply: desktop.updateApply,
    autoUpdater, showMessageBox, scheduleTimeout,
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
    reason: 'Unsigned preview: download the installer from Releases',
    releaseName: 'v2.1.0',
    releaseNotes: '',
    releaseUrl: `https://github.com${tagPath}%762.1.0`,
    publishedAt: '',
    assetName: '',
    manualHint: 'Unsigned preview: download the installer from Releases',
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

test('signed desktop confirms a ready update and stops the backend before silent install and restart', async t => {
  const child = new EventEmitter()
  child.exitCode = null
  child.stdin = { end: t.mock.fn(() => child.emit('stopping')) }
  const app = setupDesktop(t, { signed: true, backendProcess: child })
  app.autoUpdater.emit('update-downloaded')

  const stopping = once(child, 'stopping')
  const applying = app.apply()
  await stopping
  assert.equal(app.showMessageBox.mock.callCount(), 1)
  assert.equal(app.showMessageBox.mock.calls[0].arguments[1].message, 'Install update and restart?')
  assert.equal(child.stdin.end.mock.callCount(), 1)
  assert.deepEqual(app.scheduleTimeout.mock.calls.map(call => call.arguments[1]), [6000])
  assert.equal(app.autoUpdater.quitAndInstall.mock.callCount(), 0)

  child.exitCode = 0
  child.emit('exit', 0)
  assert.equal((await applying).phase, 'installing')
  assert.deepEqual(app.scheduleTimeout.mock.calls.map(call => call.arguments[1]), [6000, 100])
  assert.equal(app.autoUpdater.quitAndInstall.mock.callCount(), 0)

  const [install] = app.scheduleTimeout.mock.calls[1].arguments
  install()
  assert.deepEqual(app.autoUpdater.quitAndInstall.mock.calls.map(call => [...call.arguments]), [[true, true]])
})
