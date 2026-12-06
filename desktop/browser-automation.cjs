const { setTimeout: delay } = require('node:timers/promises')

class BrowserCommandError extends Error {}

// Runs in a dedicated Chromium world with web APIs only.
function pageOperation(command, params) {
  const fail = error => ({ error })
  const visible = element => element.getClientRects().length > 0 &&
    getComputedStyle(element).visibility === 'visible'
  if (command === 'snapshot') {
    const selector = 'a[href],button,input:not([type=hidden]),select,textarea,summary,[role=button],[role=link],[contenteditable=true],[tabindex]'
    const elements = []
    const targets = new Map()
    globalThis.slimebotSnapshotTargets = targets
    for (const element of document.querySelectorAll(selector)) {
      if (!visible(element)) continue
      const ref = params.generation + '-' + (elements.length + 1)
      targets.set(ref, element)
      const name = element.getAttribute('aria-label') || element.labels?.[0]?.innerText ||
        element.getAttribute('alt') || element.getAttribute('placeholder') || element.innerText || element.getAttribute('title') || ''
      elements.push({
        ref,
        tag: element.localName,
        role: element.getAttribute('role')?.slice(0, 60),
        name: name.trim().replace(/\s+/g, ' ').slice(0, 160),
        type: element.getAttribute('type')?.slice(0, 32),
        disabled: element.matches(':disabled,[aria-disabled=true]'),
      })
      if (elements.length === 100) break
    }
    return { text: (document.body?.innerText || '').slice(0, 10000).trim(), elements }
  }

  let element
  if (params.ref) {
    element = globalThis.slimebotSnapshotTargets?.get(params.ref)
    if (!element?.isConnected) return fail('The element ref is stale. Take a new browser snapshot and retry.')
  } else if (params.selector) {
    try {
      element = document.querySelector(params.selector)
    } catch {
      return fail('The CSS selector is invalid.')
    }
  }
  if (command === 'wait_for') {
    return { matched: (!params.selector || Boolean(element && visible(element))) &&
      (!params.text || Boolean(document.body?.innerText.includes(params.text))) }
  }
  if (command === 'scroll') {
    if (params.selector && !element) return fail('No element matches the selector.')
    const scroller = element || window
    scroller.scrollBy({ left: params.x ?? 0, top: params.y ?? 600, behavior: 'instant' })
    return {}
  }
  if (command === 'press' && !params.ref && !params.selector) return {}
  if (!element || !visible(element)) return fail('No visible element matches the target.')
  if (element.matches(':disabled,[aria-disabled=true]')) return fail('The target element is disabled.')
  element.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' })
  if (command === 'click') {
    const rect = element.getBoundingClientRect()
    const x = (Math.max(rect.left, 0) + Math.min(rect.right, innerWidth)) / 2
    const y = (Math.max(rect.top, 0) + Math.min(rect.bottom, innerHeight)) / 2
    if (!element.contains(document.elementFromPoint(x, y))) return fail('The target is obscured or outside the viewport.')
    return { x, y }
  }
  element.focus()
  if (command === 'type') {
    const textInput = element.matches('textarea,input:not([type]),input[type=text],input[type=search],input[type=password],input[type=email],input[type=tel],input[type=url],input[type=number]')
    if ((!textInput && !element.isContentEditable) || element.readOnly) return fail('The target does not accept text.')
  }
  return {}
}

const keys = {
  Enter: 13, Tab: 9, Escape: 27, Backspace: 8, Delete: 46, Space: 32,
  ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40,
  Home: 36, End: 35, PageUp: 33, PageDown: 34,
}

async function runPageCommand(page, command, params, signal, getStatus) {
  function check() {
    if (signal.aborted) throw new BrowserCommandError('The browser operation was canceled.')
    if (!page.view || page.view.webContents.isDestroyed()) throw new BrowserCommandError('The browser page was closed.')
  }
  const contents = page.view.webContents
  const cdp = contents.debugger

  function attach() {
    check()
    if (!cdp.isAttached()) {
      cdp.attach('1.3')
      page.automationContext = undefined
    }
  }

  async function send(method, args) {
    check()
    try {
      const result = await cdp.sendCommand(method, args)
      check()
      return result
    } catch (error) {
      if (/context.*(?:destroyed|not found)|cannot find (?:execution )?context|not attached/i.test(error.message)) {
        page.automationContext = undefined
      }
      throw error
    }
  }

  function checkDocument(version) {
    if (page.documentVersion !== version) throw new BrowserCommandError('The page navigated. Retry on the new page.')
  }

  async function isolatedWorld(worldName) {
    attach()
    const { frameTree } = await send('Page.getFrameTree')
    const { executionContextId } = await send('Page.createIsolatedWorld', { frameId: frameTree.frame.id, worldName })
    return executionContextId
  }

  function serialize(value, maximum) {
    const json = JSON.stringify(value === undefined ? null : value)
    if (json === undefined || new TextEncoder().encode(json).length > maximum) {
      return { error: 'Browser result is not JSON serializable or exceeds the size limit.' }
    }
    return { json }
  }

  function readJSON(result, exceptionDetails, maximum) {
    if (exceptionDetails) throw new BrowserCommandError('The browser could not evaluate the expression in this page.')
    const json = result.value?.json
    if (typeof json !== 'string') throw new BrowserCommandError(result.value?.error || 'The page returned no JSON result.')
    if (Buffer.byteLength(json) > maximum) throw new BrowserCommandError('Browser result exceeds the size limit.')
    return JSON.parse(json)
  }

  async function evaluate(expression) {
    const maximum = 16 * 1024
    const version = page.documentVersion
    const contextId = await isolatedWorld('SlimeBot browser evaluation')
    checkDocument(version)
    const objectGroup = 'slimebot-browser-evaluation'
    try {
      const { result, exceptionDetails } = await send('Runtime.evaluate', {
        contextId, objectGroup,
        expression: `Promise.race([(async () => [await (${expression}\n)])(),
          new Promise((_, reject) => setTimeout(() => reject(new Error('Expression timed out')), 2000))])`,
        returnByValue: false, awaitPromise: true, timeout: 1500,
      })
      checkDocument(version)
      if (exceptionDetails || !result.objectId) {
        throw new BrowserCommandError('The browser could not evaluate the expression in this page.')
      }
      const response = await send('Runtime.callFunctionOn', {
        objectId: result.objectId,
        functionDeclaration: `function () { return (${serialize.toString()})(this[0], ${maximum}) }`,
        returnByValue: true,
      })
      checkDocument(version)
      return readJSON(response.result, response.exceptionDetails, maximum)
    } finally {
      if (cdp.isAttached() && !signal.aborted) await send('Runtime.releaseObjectGroup', { objectGroup }).catch(() => {})
    }
  }

  async function operate(operation, input) {
    const maximum = 144 * 1024
    const version = page.documentVersion
    attach()
    if (!page.automationContext) {
      const contextId = await isolatedWorld('SlimeBot browser automation')
      checkDocument(version)
      page.automationContext = contextId
    }
    const response = await send('Runtime.evaluate', {
      contextId: page.automationContext,
      expression: `(${serialize.toString()})((${pageOperation.toString()})(${JSON.stringify(operation)}, ${JSON.stringify(input)}), ${maximum})`,
      returnByValue: true, timeout: 1500,
    })
    checkDocument(version)
    const result = readJSON(response.result, response.exceptionDetails, maximum)
    if (result.error) throw new BrowserCommandError(result.error)
    return result
  }

  async function captureViewport() {
    for (let attempt = 0; attempt < 3; attempt++) {
      check()
      let timeout
      try {
        const image = await Promise.race([
          contents.capturePage(),
          new Promise((_, reject) => { timeout = setTimeout(() => reject(new Error('capture timeout')), 1000) }),
        ])
        check()
        if (!image.isEmpty()) {
          const { width, height } = image.getSize()
          const scale = Math.min(1, 1280 / width, 960 / height)
          const scaled = scale < 1 ? image.resize({ width: Math.round(width * scale), height: Math.round(height * scale) }) : image
          return scaled.toJPEG(75).toString('base64')
        }
      } catch {
        check()
      } finally {
        clearTimeout(timeout)
      }
      await delay(120, undefined, { signal })
    }
    throw new BrowserCommandError('The browser screenshot could not capture a painted viewport.')
  }

  if (command === 'snapshot') {
    page.snapshotGeneration = params.generation
    const version = page.documentVersion
    const snapshot = await operate(command, params)
    const result = { output: { ...getStatus(), ...snapshot, untrustedPageData: true } }
    if (params.screenshot) {
      const data = await captureViewport()
      if (page.documentVersion !== version) throw new BrowserCommandError('The page navigated. Take another snapshot.')
      if (!data || data.length > 1400000) throw new BrowserCommandError('The browser screenshot exceeds the size limit or the viewport is not ready.')
      result.imageUrl = 'data:image/jpeg;base64,' + data
    }
    return result
  }

  if (command === 'evaluate') {
    const value = await evaluate(params.expression)
    return { output: { ...getStatus(), value, untrustedPageData: true } }
  }

  if (command === 'wait_for') {
    const deadline = Date.now() + (params.timeoutMs ?? 10000)
    do {
      check()
      const status = getStatus()
      if (status.loadError && params.loaded && !status.loading) return { error: 'The browser page failed to load.' }
      if ((!params.url || status.url.includes(params.url)) && (!params.loaded || !status.loading)) {
        if (!params.text && !params.selector) return { output: { ...status, matched: true } }
        try {
          if (!status.loading && !status.loadError && (await operate(command, params)).matched) return { output: { ...getStatus(), matched: true } }
        } catch (error) {
          // Context loss during a redirect is expected. CSS errors require a new selector.
          if (error instanceof BrowserCommandError && error.message.includes('selector')) throw error
        }
      }
      await delay(Math.max(0, Math.min(100, deadline - Date.now())), undefined, { signal })
    } while (Date.now() < deadline)
    return { error: 'Timed out waiting for the browser condition.' }
  }

  if (params.ref && !params.ref.startsWith(page.snapshotGeneration + '-')) {
    throw new BrowserCommandError('The element ref is stale. Take a new browser snapshot and retry.')
  }
  attach()
  try {
    await send('Emulation.setFocusEmulationEnabled', { enabled: true })
    const version = page.documentVersion
    const target = await operate(command, params)
    function checkTarget() {
      if (page.documentVersion !== version) throw new BrowserCommandError('The page navigated. Take a new snapshot and retry.')
    }
    checkTarget()
    if (command === 'click') {
      await send('Input.dispatchMouseEvent', { type: 'mousePressed', ...target, button: 'left', clickCount: 1 })
      checkTarget()
      await send('Input.dispatchMouseEvent', { type: 'mouseReleased', ...target, button: 'left', clickCount: 1 })
    } else if (command === 'type') {
      if (params.replace !== false) {
        const modifiers = process.platform === 'darwin' ? 4 : 2
        const commands = process.platform === 'darwin' ? ['selectAll'] : undefined
        await send('Input.dispatchKeyEvent', {
          type: 'keyDown', key: 'a', code: 'KeyA', modifiers, windowsVirtualKeyCode: 65, commands,
        })
        await send('Input.dispatchKeyEvent', { type: 'keyUp', key: 'a', code: 'KeyA', modifiers, windowsVirtualKeyCode: 65 })
      }
      if (params.text) await send('Input.insertText', { text: params.text })
      else if (params.replace !== false) {
        await send('Input.dispatchKeyEvent', { type: 'rawKeyDown', key: 'Backspace', windowsVirtualKeyCode: 8 })
        await send('Input.dispatchKeyEvent', { type: 'keyUp', key: 'Backspace', windowsVirtualKeyCode: 8 })
      }
    } else if (command === 'press') {
      const key = params.key === 'Space' ? ' ' : params.key
      const printable = [...key].length === 1
      if (!printable && !Object.hasOwn(keys, params.key)) throw new BrowserCommandError('Unsupported browser key.')
      const windowsVirtualKeyCode = keys[params.key] ?? key.toUpperCase().charCodeAt(0)
      await send('Input.dispatchKeyEvent', { type: 'keyDown', key, windowsVirtualKeyCode, text: printable ? key : key === 'Enter' ? '\r' : undefined })
      await send('Input.dispatchKeyEvent', { type: 'keyUp', key, windowsVirtualKeyCode })
    }
    return { output: getStatus() }
  } finally {
    if (cdp.isAttached() && !signal.aborted) {
      await send('Emulation.setFocusEmulationEnabled', { enabled: false }).catch(() => {})
    }
  }
}

module.exports = { BrowserCommandError, runPageCommand }
