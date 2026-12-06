const assert = require('node:assert/strict')
const { createServer } = require('node:http')
const { app, BrowserWindow, WebContentsView, session } = require('electron')
const { createBrowserHost, createBrowserSession } = require('./browser.cjs')
const { startBrowserBridge } = require('./browser-bridge.cjs')

async function smoke() {
  await app.whenReady()
  const fixture = createServer((_req, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.end('<title>Browser Fixture</title><input aria-label="Name"><input type="email" aria-label="Email" value="old@example.test"><input type="number" aria-label="Amount" value="12"><button onclick="document.querySelector(\'p\').textContent=\'Clicked\'">Save</button><p>Ready</p>')
  })
  await new Promise(resolve => fixture.listen(0, '127.0.0.1', resolve))
  const url = 'http://127.0.0.1:' + fixture.address().port
  const window = new BrowserWindow({ show: false })
  const getProtectedOrigins = () => [bridge.origin]
  const bridge = await startBrowserBridge(() => host)
  const host = createBrowserHost(window, { session: createBrowserSession(session, getProtectedOrigins), WebContentsView, getProtectedOrigins })
  async function command(command, params = {}, sessionId = 'smoke-a') {
    const response = await fetch(bridge.origin + '/automation', {
      method: 'POST',
      headers: { authorization: 'Bearer ' + bridge.config.token, 'content-type': 'application/json' },
      body: JSON.stringify({ command, params, sessionId }),
    })
    return await response.json()
  }
  async function run(...args) {
    const result = await command(...args)
    assert.equal(result.error, undefined, JSON.stringify(result))
    return result
  }
  try {
    await run('open', { url, show: false })
    await run('wait_for', { text: 'Ready', selector: 'input', loaded: true })
    const screenshot = await run('snapshot', { screenshot: true })
    assert.equal(screenshot.output.title, 'Browser Fixture')
    assert.match(screenshot.imageUrl, /^data:image\/jpeg;base64,/)
    const [input, , , button] = screenshot.output.elements
    assert.equal(input.name, 'Name')
    await run('type', { ref: input.ref, text: 'SlimeBot' })
    await run('press', { ref: input.ref, key: 'End' })
    await run('press', { ref: input.ref, key: '!' })
    assert.equal((await run('evaluate', { expression: "document.querySelector('input').value" })).output.value, 'SlimeBot!')
    await run('type', { selector: 'input[type=email]', text: 'new@example.test' })
    await run('type', { selector: 'input[type=number]', text: '34' })
    assert.equal((await run('evaluate', { expression: "document.querySelector('input[type=email]').value" })).output.value, 'new@example.test')
    assert.equal((await run('evaluate', { expression: "document.querySelector('input[type=number]').value" })).output.value, '34')
    await run('click', { ref: button.ref })
    await run('wait_for', { text: 'Clicked' })
    const blocked = await run('evaluate', { expression: `fetch(${JSON.stringify(bridge.origin)}).then(() => false, () => true)` })
    assert.equal(blocked.output.value, true)
    await run('snapshot')
    assert.match((await command('click', { ref: button.ref })).error, /stale/)
    await run('open', { url: url + '/other', show: false }, 'smoke-b')
    assert.equal((await run('status')).output.url, url + '/')
    assert.equal((await run('status', {}, 'smoke-b')).output.url, url + '/other')
    host.action('smoke-a', 'navigate', url + '/manual')
    await run('wait_for', { url: '/manual', loaded: true })
    assert.equal((await run('status')).output.url, url + '/manual')
    const started = command('wait_for', { text: 'Never appears', timeoutMs: 5000 })
    await new Promise(resolve => setTimeout(resolve, 200))
    host.close('smoke-a')
    assert.match((await started).error, /canceled/)
    assert.equal((await run('status')).output.tabId, null)
    console.log('Electron WebContentsView browser automation smoke passed')
  } finally {
    host.dispose()
    window.destroy()
    bridge.close()
    fixture.close()
  }
}

smoke().then(() => app.exit(0), error => {
  console.error(error)
  app.exit(1)
})
