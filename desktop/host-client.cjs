const { spawn } = require('node:child_process')
const { randomUUID } = require('node:crypto')
const { readFile } = require('node:fs/promises')
const http = require('node:http')
const net = require('node:net')
const os = require('node:os')
const path = require('node:path')
const { setTimeout: delay } = require('node:timers/promises')

const clientsPath = '/api/host/clients'
const browserPath = '/api/desktop/browser-bridge'
const discoveryFiles = ['daemon.json', 'host.json']
const accessDenied = error => error.code === 'EACCES' || error.code === 'EPERM'

function expandHome(value, home) {
  if (value === '~') return home
  return /^~[/\\]/.test(value) ? path.join(home, value.slice(2)) : value
}

function localOrigin(address) {
  if (typeof address !== 'string' || !/^(?:127(?:\.\d{1,3}){3}|\[[\da-f:]+\]):\d{1,5}$/i.test(address)) return
  try {
    const url = new URL(`http://${address}`)
    const host = address.slice(0, address.lastIndexOf(':'))
    if ((net.isIPv4(host) || url.hostname === '[::1]') && Number(address.split(':').at(-1)) > 0) {
      return url.origin
    }
  } catch {}
}

function request(origin, route, { method = 'GET', headers = {}, body, signal } = {}) {
  const deadline = AbortSignal.timeout(1500)
  signal = signal ? AbortSignal.any([signal, deadline]) : deadline
  const payload = body === undefined ? undefined : JSON.stringify(body)
  return new Promise((resolve, reject) => {
    const req = http.request(origin + route, {
      method, signal,
      headers: payload === undefined ? headers : {
        ...headers, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(payload),
      },
    }, res => {
      res.on('error', reject)
      if (res.statusCode < 200 || res.statusCode >= 300) {
        res.resume()
        reject(new Error(`Local host ${method} ${route} returned HTTP ${res.statusCode}`))
        return
      }
      let data = ''
      res.setEncoding('utf8')
      res.on('data', chunk => {
        data += chunk
        if (data.length > 16 * 1024) req.destroy(new Error('Invalid local host response'))
      })
      res.on('end', () => {
        try {
          resolve(data ? JSON.parse(data) : undefined)
        } catch (error) {
          reject(error)
        }
      })
    })
    req.on('error', reject)
    req.end(payload)
  })
}

async function discoverLocalHost(homeDir, { dbPath, signal } = {}) {
  for (const file of discoveryFiles) {
    try {
      const state = JSON.parse(await readFile(path.join(homeDir, file), { signal, encoding: 'utf8' }))
      const origin = localOrigin(state.address)
      const sameDB = !dbPath || state.dbPath === dbPath ||
        (process.platform === 'win32' && state.dbPath?.toLowerCase() === dbPath.toLowerCase())
      if (!origin || !sameDB || !Number.isSafeInteger(state.pid) || state.pid <= 0 || !path.isAbsolute(state.dbPath) ||
          !/^[a-f0-9]{64}$/i.test(state.token) || !/^[a-f0-9]{64}$/i.test(state.desktopToken) ||
          state.token.toLowerCase() === state.desktopToken.toLowerCase()) continue
      const status = await request(origin, '/api/daemon/status', { headers: { 'X-CLI-Token': state.token }, signal })
      if (status?.status === 'ok' && status.pid === state.pid && status.dbPath === state.dbPath) {
        return { ...state, origin, version: status.version, managed: file === 'host.json' && state.managed === true }
      }
    } catch (error) {
      if (signal?.aborted || accessDenied(error)) throw error
    }
  }
}

function isProcessAlive(pid) {
  try {
    process.kill(pid, 0)
    return true
  } catch (error) {
    return error.code === 'EPERM'
  }
}

async function attachLocalHost(state, { browser, rendererPath, signal, onLost, heartbeatMs }) {
  const { origin, desktopToken } = state
  const headers = { Authorization: `Bearer ${desktopToken}` }
  const lease = { clientId: randomUUID(), kind: 'desktop', pid: process.pid }
  const send = (method, route, body, requestSignal) => request(origin, route, { method, headers, body, signal: requestSignal })
  const release = async () => {
    await send('DELETE', `${browserPath}?clientId=${lease.clientId}`).catch(() => {})
    await send('DELETE', `${clientsPath}/${lease.clientId}`).catch(() => {})
  }
  const renew = async signal => {
    const status = await send('POST', clientsPath, lease, signal)
    if (status?.ok !== true) throw new Error('Invalid Desktop lease response')
    if (!status.browserRegistered) {
      await send('PUT', browserPath, { ...browser, clientId: lease.clientId, rendererPath }, signal)
    }
  }
  try {
    await renew(signal)
  } catch (error) {
    await release()
    throw error
  }

  let pending
  let failures = 0
  const timer = setInterval(() => {
    if (pending) return
    pending = renew().then(() => { failures = 0 }, error => {
      if (++failures === 2) onLost?.(error)
    }).finally(() => { pending = undefined })
  }, heartbeatMs)
  timer.unref()

  return {
    origin, token: desktopToken,
    async detach() {
      clearInterval(timer)
      await pending
      await release()
    },
    async shutdown() {
      if (!state.managed || !isProcessAlive(state.pid)) return
      await send('POST', '/api/host/shutdown')
      const deadline = Date.now() + 15_000
      while (isProcessAlive(state.pid)) {
        if (Date.now() >= deadline) throw new Error('Timed out waiting for the local host to exit')
        await delay(100)
      }
    },
  }
}

async function connectLocalHost({
  executable, browser, rendererPath, onLost,
  userHome = os.homedir(), cwd = userHome, env = process.env, startupMs = 30_000,
  heartbeatMs = 5_000, signal, spawnProcess = spawn, diagnostics,
}) {
  // The desktop used to spawn in the user's home. Keep relative settings and
  // discovery shared with the CLI even when the process starts in userData.
  const configuredHome = env.SLIMEBOT_HOME?.trim()
  const homeDir = configuredHome ? path.resolve(expandHome(configuredHome, userHome)) : path.join(userHome, '.slimebot')
  const childEnv = { ...env, SLIMEBOT_HOME: homeDir }
  for (const key of ['DB_PATH', 'SLIMEBOT_CONFIG', 'SKILLS_ROOT', 'CHAT_UPLOAD_ROOT']) {
    const value = env[key]?.trim()
    if (value) childEnv[key] = path.resolve(userHome, expandHome(value, userHome))
  }
  const dbPath = childEnv.DB_PATH?.trim()
  delete childEnv.JWT_SECRET
  const deadline = AbortSignal.timeout(startupMs)
  const startup = signal ? AbortSignal.any([signal, deadline]) : deadline
  let child
  let lastError
  let nextSpawnAt = 0
  let startupExitCode
  let attachedExitCode
  let attachedPID
  let detachReason
  let lost = false
  const reportLost = error => {
    if (lost || detachReason) return
    lost = true
    const state = diagnostics?.record('connection-lost', { exitCode: attachedExitCode })
    onLost?.(diagnostics?.failure({ state, exitCode: attachedExitCode, code: 'connection-lost' }) ?? error)
  }
  diagnostics?.record('starting')
  try {
    while (!startup.aborted) {
      if (lastError && accessDenied(lastError)) throw diagnostics?.failure(lastError) ?? lastError
      const state = await discoverLocalHost(homeDir, { dbPath, signal: startup })
      if (state) {
        try {
          const connection = await attachLocalHost(state, { browser, rendererPath, signal: startup, onLost: reportLost, heartbeatMs })
          attachedPID = state.pid
          diagnostics?.record('attached', { backendVersion: state.version })
          return {
            ...connection,
            detach(reason = 'desktop-quit') {
              if (!detachReason) diagnostics?.record('detached', { reason })
              detachReason = reason
              return connection.detach()
            },
          }
        } catch (error) {
          lastError = error
        }
      } else if (!child && Date.now() >= nextSpawnAt && !startup.aborted) {
        const state = diagnostics?.fileState()
        if (state === 'missing' || state === 'invalid' || state === 'permission') {
          diagnostics.record('startup-failed', { reason: state })
          throw diagnostics.failure({ state })
        }
        nextSpawnAt = Date.now() + 1000
        const processHandle = spawnProcess(executable, ['local-host'], { cwd, env: childEnv, detached: true, windowsHide: true, stdio: 'ignore' })
        child = processHandle
        child.once('error', error => {
          diagnostics?.record('spawn-failed', { reason: accessDenied(error) ? 'permission' : 'spawn' })
          if (child === processHandle) {
            lastError = error
            child = undefined
          }
        })
        child.once('exit', (code, signal) => {
          if (child === processHandle) {
            startupExitCode = code
            if (code) lastError = new Error(`Local host exited with status ${code}`)
            child = undefined
          }
          diagnostics?.record('exited', { reason: detachReason ?? 'unexpected', exitCode: code, signal })
          if (diagnostics && attachedPID && attachedPID === processHandle.pid) {
            attachedExitCode = code
            reportLost()
          }
        })
        child.unref()
      }
      await delay(150, undefined, { signal: startup })
    }
  } catch (error) {
    if (signal?.aborted) throw error
    if (!deadline.aborted) {
      if (!diagnostics || error.backendFailure) throw error
      diagnostics.record('startup-failed', { reason: accessDenied(error) ? 'permission' : 'startup' })
      throw diagnostics.failure(error)
    }
  }
  if (diagnostics) {
    diagnostics.record('startup-failed', { reason: 'timeout', exitCode: startupExitCode })
    throw diagnostics.failure({ exitCode: startupExitCode })
  }
  throw new Error(`Local host startup timed out${lastError ? `: ${lastError.message}` : ''}`)
}

module.exports = { connectLocalHost, discoverLocalHost }
