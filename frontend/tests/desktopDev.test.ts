import assert from 'node:assert/strict'
import { once } from 'node:events'
import { createServer, request } from 'node:http'
import test from 'node:test'
import { startDevServer } from '../desktop-dev.mjs'

test('desktop Vite server forwards HTTP and WebSocket requests to the selected loopback host', async (context) => {
  const backend = createServer((incoming, response) => {
    response.end(JSON.stringify({ path: incoming.url, authorization: incoming.headers.authorization }))
  })
  backend.on('upgrade', (incoming, socket) => {
    const body = JSON.stringify({ path: incoming.url, origin: incoming.headers.origin, authorization: incoming.headers.authorization })
    socket.end(`HTTP/1.1 400 Bad Request\r\nContent-Length: ${Buffer.byteLength(body)}\r\nConnection: close\r\n\r\n${body}`)
  })
  backend.listen(0, '127.0.0.1')
  await once(backend, 'listening')
  context.after(() => new Promise<void>((resolve, reject) => {
    backend.close(error => error ? reject(error) : resolve())
    backend.closeAllConnections()
  }))
  const address = backend.address()
  assert.ok(address && typeof address === 'object')
  const backendOrigin = `http://127.0.0.1:${address.port}`
  const server = await startDevServer(backendOrigin)
  context.after(() => server.close())
  const local = server.resolvedUrls?.local[0]
  assert.ok(local)
  assert.equal(new URL(local).hostname, '127.0.0.1')

  const authorization = 'Bearer desktop-test'
  const response = await fetch(new URL('/api/sessions', local), { headers: { Authorization: authorization } })
  assert.deepEqual(await response.json(), { path: '/api/sessions', authorization })

  const result = await new Promise<unknown>((resolve, reject) => {
    const upgrade = request(new URL('/ws/chat', local), {
      headers: { Upgrade: 'websocket', Connection: 'Upgrade', Origin: new URL(local).origin, Authorization: authorization },
    }, response => {
      let data = ''
      response.setEncoding('utf8').on('data', chunk => { data += chunk })
      response.on('end', () => {
        try { resolve(JSON.parse(data)) } catch (error) { reject(error) }
      })
      response.on('error', reject)
    })
    upgrade.on('error', reject)
    upgrade.end()
  })
  assert.deepEqual(result, { path: '/ws/chat', origin: backendOrigin, authorization })
})
