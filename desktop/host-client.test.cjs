const assert = require('node:assert/strict')
const { EventEmitter } = require('node:events')
const { mkdtemp, readFile, rm, unlink, writeFile } = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { test } = require('node:test')
const { setTimeout: delay } = require('node:timers/promises')
const { connectLocalHost, discoverLocalHost } = require('./host-client.cjs')
const { createBackendDiagnostics } = require('./backend-diagnostics.cjs')

const browser = { port: 32123, token: 'ab'.repeat(32) }

async function fixture(t, managed) {
  const home = await mkdtemp(path.join(os.tmpdir(), 'slimebot-host-'))
  t.after(() => rm(home, { recursive: true, force: true }))
  const requests = []
  let registration
  const state = {
    managed, pid: process.pid, dbPath: path.join(home, 'data.db'),
    token: 'ac'.repeat(32), desktopToken: 'de'.repeat(32),
  }
  const server = http.createServer(async (req, res) => {
    let raw = ''
    for await (const chunk of req) raw += chunk
    const body = raw ? JSON.parse(raw) : undefined
    requests.push({ method: req.method, url: req.url, headers: req.headers, body })
    if (req.url === '/api/daemon/status' && req.headers['x-cli-token'] === state.token) {
      res.end(JSON.stringify({ status: 'ok', pid: state.pid, dbPath: state.dbPath, version: 'v2.4.3' }))
      return
    }
    if (req.headers.authorization !== `Bearer ${state.desktopToken}`) {
      res.writeHead(401).end()
      return
    }
    if (req.method === 'POST' && req.url === '/api/host/clients') {
      res.end(JSON.stringify({ ok: true, browserRegistered: body.clientId === registration }))
    } else if (req.method === 'PUT' && req.url === '/api/desktop/browser-bridge') {
      registration = body.clientId
      res.writeHead(204).end()
    } else if (req.method === 'DELETE') {
      if (req.url === `/api/desktop/browser-bridge?clientId=${registration}`) registration = undefined
      res.writeHead(204).end()
    } else {
      res.writeHead(404).end()
    }
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => new Promise(resolve => server.close(resolve)))
  state.address = `127.0.0.1:${server.address().port}`
  const publish = (file = managed ? 'host.json' : 'daemon.json', overrides = {}) =>
    writeFile(path.join(home, file), JSON.stringify({ ...state, ...overrides }))
  return { home, state, requests, publish }
}

test('discovery prefers the explicit daemon and checks contact details and identity', async t => {
  const f = await fixture(t, true)
  assert.equal(await discoverLocalHost(f.home), undefined)
  await f.publish()
  await f.publish('daemon.json', { managed: false })
  const daemon = await discoverLocalHost(f.home)
  assert.equal(daemon.managed, false)
  assert.equal(daemon.origin, `http://${f.state.address}`)
  assert.equal(f.requests.length, 1)
  assert.equal(f.requests[0].headers['x-cli-token'], f.state.token)
  assert.equal(f.requests[0].headers.authorization, undefined)

  await f.publish('daemon.json', { pid: process.pid + 1 })
  const managed = await discoverLocalHost(f.home)
  assert.equal(managed.managed, true)
  assert.equal(f.requests.length, 3)
  await f.publish('daemon.json', { address: '192.0.2.1:12345' })
  assert.equal((await discoverLocalHost(f.home)).managed, true)
  assert.equal(f.requests.length, 4)
  assert.equal(await discoverLocalHost(f.home, { dbPath: path.join(f.home, 'other.db') }), undefined)
  assert.equal(f.requests.length, 4)
})

test('Desktop attaches to a running managed host, renews its lease and detaches', async t => {
  const f = await fixture(t, true)
  await f.publish()
  const rendererPath = path.join(f.home, 'renderer')
  const connection = await connectLocalHost({
    executable: 'unused', env: { SLIMEBOT_HOME: f.home }, browser, rendererPath, heartbeatMs: 15,
    spawnProcess: () => assert.fail('spawned a host when a managed host was already ready'),
  })
  t.after(() => connection.detach())
  assert.equal(connection.origin, `http://${f.state.address}`)
  assert.equal(connection.token, f.state.desktopToken)
  const [probe, lease, bridge] = f.requests
  assert.equal(probe.url, '/api/daemon/status')
  assert.equal(lease.method, 'POST')
  assert.equal(lease.url, '/api/host/clients')
  assert.equal(lease.body.kind, 'desktop')
  assert.equal(lease.body.pid, process.pid)
  assert.equal(bridge.method, 'PUT')
  assert.equal(bridge.url, '/api/desktop/browser-bridge')
  assert.deepEqual(bridge.body, { ...browser, clientId: lease.body.clientId, rendererPath })
  assert.equal(bridge.headers.authorization, `Bearer ${f.state.desktopToken}`)
  assert.equal(bridge.headers['x-cli-token'], undefined)
  for (let i = 0; i < 40 && f.requests.length < 4; i++) await delay(10)
  assert.deepEqual(f.requests[3].body, lease.body)

  await connection.detach()
  assert.deepEqual(f.requests.slice(-2).map(req => [req.method, req.url]), [
    ['DELETE', `/api/desktop/browser-bridge?clientId=${lease.body.clientId}`],
    ['DELETE', `/api/host/clients/${lease.body.clientId}`],
  ])
  assert.equal(f.requests.some(req => req.url === '/api/host/shutdown'), false)
})

test('a detached startup loser discovers the winning host', async t => {
  const f = await fixture(t, true)
  let spawns = 0
  const connection = await connectLocalHost({
    executable: 'slimebot', cwd: f.home, env: { SLIMEBOT_HOME: f.home }, browser, startupMs: 1500,
    spawnProcess(executable, args, options) {
      spawns++
      assert.equal(executable, 'slimebot')
      assert.deepEqual(args, ['local-host'])
      assert.equal(options.detached, true)
      assert.equal(options.windowsHide, true)
      assert.equal(options.stdio, 'ignore')
      const child = new EventEmitter()
      child.unref = () => {}
      setImmediate(() => child.emit('exit', 1))
      void f.publish()
      return child
    },
  })
  await connection.detach()
  assert.equal(spawns, 1)
  assert.equal(connection.origin, `http://${f.state.address}`)
})

test('a safe backend cwd preserves shared data and permission errors stop startup retries', async t => {
  const userHome = await mkdtemp(path.join(os.tmpdir(), 'slimebot-user-'))
  t.after(() => rm(userHome, { recursive: true, force: true }))
  const cwd = path.join(userHome, 'Application Support', 'SlimeBot')
  for (const code of ['EPERM', 'EACCES']) {
    let spawns = 0
    await assert.rejects(connectLocalHost({
      executable: 'slimebot', userHome, cwd, env: { DB_PATH: '~/custom.db', SLIMEBOT_CONFIG: 'config.json' },
      spawnProcess(_, args, options) {
        spawns++
        assert.equal(options.cwd, cwd)
        assert.equal(options.env.SLIMEBOT_HOME, path.join(userHome, '.slimebot'))
        assert.equal(options.env.DB_PATH, path.join(userHome, 'custom.db'))
        assert.equal(options.env.SLIMEBOT_CONFIG, path.join(userHome, 'config.json'))
        const child = new EventEmitter()
        child.unref = () => {}
        setImmediate(() => child.emit('error', Object.assign(new Error('access denied'), { code })))
        return child
      },
    }), { code })
    assert.equal(spawns, 1)
  }
})

test('Desktop update leaves an explicit daemon running', async t => {
  const f = await fixture(t, false)
  await f.publish()
  const connection = await connectLocalHost({ env: { SLIMEBOT_HOME: f.home }, browser })
  await connection.detach()
  await connection.shutdown()
  assert.equal(f.requests.some(req => req.url === '/api/host/shutdown'), false)
  assert.equal((await discoverLocalHost(f.home)).pid, process.pid)
})

test('Windows diagnostics report a missing backend before attempting to spawn', async t => {
  const f = await fixture(t, true)
  const executable = path.join(f.home, 'slimebot.exe')
  const logPath = path.join(f.home, 'backend-diagnostics.log')
  const diagnostics = createBackendDiagnostics({ executable, logPath, version: '2.4.3' })
  await assert.rejects(connectLocalHost({
    executable, diagnostics, env: { SLIMEBOT_HOME: f.home }, browser,
    spawnProcess: () => assert.fail('spawned a missing backend'),
  }), { backendFailure: 'missing', message: /quarantine records/ })
  const entries = (await readFile(logPath, 'utf8')).trim().split('\n').map(line => JSON.parse(line))
  assert.deepEqual(entries.map(entry => [entry.event, entry.executable, entry.version]), [
    ['starting', 'missing', '2.4.3'],
    ['startup-failed', 'missing', '2.4.3'],
  ])
  assert.ok(entries.every(entry => Number.isFinite(Date.parse(entry.time))))
})

test('Windows diagnostics distinguish a failed listen from permission denial and keep paths out of logs', async t => {
  const f = await fixture(t, true)
  const executable = path.join(f.home, 'slimebot.exe')
  const logPath = path.join(f.home, 'backend-diagnostics.log')
  const diagnostics = createBackendDiagnostics({ executable, logPath, version: '2.4.3' })
  await writeFile(executable, 'fixture')
  for (const [kind, event, args] of [
    ['listen', 'exit', [73, null]],
    ['permission', 'error', [Object.assign(new Error(executable), { code: 'EACCES' })]],
  ]) {
    await assert.rejects(connectLocalHost({
      executable, diagnostics, env: { SLIMEBOT_HOME: f.home }, browser, startupMs: 400,
      spawnProcess() {
        const child = new EventEmitter()
        child.unref = () => {}
        setImmediate(() => child.emit(event, ...args))
        return child
      },
    }), { backendFailure: kind })
  }
  const log = await readFile(logPath, 'utf8')
  assert.match(log, /"exitCode":73/)
  assert.match(log, /"reason":"permission"/)
  assert.equal(log.includes('slimebot.exe'), false)
})

test('Windows diagnostics identify a disappeared backend after an unexpected exit and mark update shutdown as expected', async t => {
  for (const reason of ['unexpected', 'update']) {
    const f = await fixture(t, true)
    const executable = path.join(f.home, 'slimebot.exe')
    const logPath = path.join(f.home, 'backend-diagnostics.log')
    const diagnostics = createBackendDiagnostics({ executable, logPath, version: '2.4.3' })
    await writeFile(executable, 'fixture')
    const child = new EventEmitter()
    child.pid = f.state.pid
    child.unref = () => {}
    const losses = []
    const connection = await connectLocalHost({
      executable, diagnostics, env: { SLIMEBOT_HOME: f.home }, browser, onLost: error => losses.push(error),
      spawnProcess() {
        void f.publish()
        return child
      },
    })
    t.after(() => connection.detach())
    if (reason === 'update') await connection.detach('update')
    await unlink(executable)
    child.emit('exit', reason === 'update' ? 0 : 42, null)
    const entries = (await readFile(logPath, 'utf8')).trim().split('\n').map(line => JSON.parse(line))
    const exit = entries.find(entry => entry.event === 'exited')
    assert.equal(exit.executable, 'missing')
    assert.equal(exit.version, 'v2.4.3')
    assert.equal(exit.reason, reason)
    assert.equal(exit.exitCode, reason === 'update' ? 0 : 42)
    assert.deepEqual(losses.map(error => error.backendFailure), reason === 'update' ? [] : ['missing'])
  }
})
