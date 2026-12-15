const { randomBytes, timingSafeEqual } = require('node:crypto')
const { createServer } = require('node:http')

const address = '127.0.0.1'
const maxBody = 64 * 1024
const isSessionId = id => typeof id === 'string' && /^[a-z0-9_-]{1,256}$/i.test(id)
const isObject = value => value !== null && typeof value === 'object' && !Array.isArray(value)

const text = (max, allowEmpty = false) => value => typeof value === 'string' && value.length <= max && (allowEmpty || value.trim() !== '')
const boolean = value => typeof value === 'boolean'
const integer = (min, max) => value => Number.isInteger(value) && value >= min && value <= max
const target = { ref: text(64), selector: text(512) }
const commands = {
  open: { url: text(2048), show: boolean, size: value => ['standard', 'wide'].includes(value) },
  status: {},
  navigate: { url: text(2048), action: value => ['back', 'forward', 'reload', 'stop'].includes(value) },
  snapshot: { screenshot: boolean },
  click: target,
  type: { ...target, text: text(4000, true), replace: boolean },
  press: { ...target, key: text(32) },
  scroll: { ...target, x: integer(-10000, 10000), y: integer(-10000, 10000) },
  evaluate: { expression: text(8000) },
  wait_for: { selector: target.selector, text: text(512), url: text(2048), loaded: boolean, timeoutMs: integer(1, 20000) },
  close: {},
  discard: {},
}

function validParams(command, params) {
  if (!Object.hasOwn(commands, command) || !isObject(params)) return false
  const schema = commands[command]
  if (!Object.entries(params).every(([name, value]) => Object.hasOwn(schema, name) && schema[name](value))) return false
  if (params.ref && params.selector) return false
  if (command === 'navigate') return Boolean(params.url) !== Boolean(params.action)
  if (command === 'click' || command === 'type') {
    return Boolean(params.ref || params.selector) && (command !== 'type' || typeof params.text === 'string')
  }
  if (command === 'press') return Boolean(params.key)
  if (command === 'evaluate') return Boolean(params.expression)
  if (command === 'wait_for') return Boolean(params.text || params.selector || params.url || typeof params.loaded === 'boolean')
  return true
}

async function startBrowserBridge(getHost) {
  const token = randomBytes(32).toString('hex')
  const authorization = Buffer.from('Bearer ' + token)
  const server = createServer({ headersTimeout: 5000, requestTimeout: 5000 }, async (req, res) => {
    const send = (status, value) => {
      if (res.destroyed || res.writableEnded) return
      res.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store', Connection: 'close' })
      res.end(JSON.stringify(value))
    }
    const auth = Buffer.from(req.headers.authorization || '')
    if (req.headers.origin || auth.length !== authorization.length || !timingSafeEqual(auth, authorization)) {
      return send(403, { error: 'The browser bridge rejected the request.' })
    }
    if (req.method !== 'POST' || req.url !== '/automation' || req.headers.host !== address + ':' + port ||
        !/^application\/json(?:\s*;|$)/i.test(req.headers['content-type'] || '')) {
      return send(400, { error: 'Invalid browser bridge request.' })
    }
    if (Number(req.headers['content-length']) > maxBody) return send(413, { error: 'Browser request exceeds the size limit.' })
    const controller = new AbortController()
    res.on('close', () => controller.abort())
    const deadline = setTimeout(() => {
      controller.abort()
      send(504, { error: 'The desktop browser timed out.' })
    }, 21000)
    try {
      const chunks = []
      let size = 0
      for await (const chunk of req) {
        size += chunk.length
        if (size > maxBody) return send(413, { error: 'Browser request exceeds the size limit.' })
        chunks.push(chunk)
      }
      let request
      try {
        request = JSON.parse(Buffer.concat(chunks).toString('utf8'))
      } catch {
        return send(400, { error: 'Invalid browser request JSON.' })
      }
      if (!isObject(request) || Object.keys(request).length !== 3 || !isSessionId(request.sessionId) ||
          typeof request.command !== 'string' || !validParams(request.command, request.params)) {
        return send(400, { error: 'Invalid browser command or parameters.' })
      }
      const host = getHost()
      if (!host && request.command !== 'discard') return send(503, { error: 'The SlimeBot Desktop browser window is unavailable.' })
      const result = await host?.automate(request.sessionId, request.command, request.params, controller.signal)
      if (!controller.signal.aborted) send(200, result ?? { output: {} })
    } catch {
      if (!controller.signal.aborted) send(500, { error: 'The desktop browser could not complete the command.' })
    } finally {
      clearTimeout(deadline)
    }
  })
  await new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(0, address, resolve)
  })
  const port = server.address().port
  return {
    config: { port, token },
    origin: 'http://' + address + ':' + port,
    close() {
      server.close()
      server.closeAllConnections()
    },
  }
}

module.exports = { startBrowserBridge, isSessionId }
