const { isIP } = require('node:net')
const { BrowserCommandError, runPageCommand } = require('./browser-automation.cjs')

const downloadGuards = new WeakSet()
const webProtocols = new Set(['http:', 'https:'])

function parseWebUrl(value) {
  try {
    const url = new URL(value)
    if (webProtocols.has(url.protocol) && !url.username && !url.password) return url
  } catch {
    return undefined
  }
}

function isLoopback(hostname) {
  const host = hostname.replace(/\.$/, '')
  return host === 'localhost' || host.endsWith('.localhost') || host === '[::1]' ||
    host === '0.0.0.0' || host === '[::]' || /^\[::ffff:0:0\]$/.test(host) || /^\[::ffff:7f[\da-f]{2}:/.test(host) ||
    (isIP(host) === 4 && host.startsWith('127.'))
}

function parseAddress(input) {
  if (typeof input !== 'string') return undefined
  const address = input.trim()
  if (!address || /[\x00-\x20\\]/.test(address)) return undefined
  if (/^https?:\/\//i.test(address)) return parseWebUrl(address)
  const hostPort = /^(?:\[[\da-f:.]+\]|[\w.-]+):\d+(?=[/?#]|$)/i.test(address)
  if (!hostPort && (/^[a-z][a-z\d+.-]*:/i.test(address) || address.startsWith('/'))) return undefined
  const url = parseWebUrl(`https://${address}`)
  if (url && (hostPort || isLoopback(url.hostname))) return parseWebUrl(`http://${address}`)
  return url
}

function isProtectedUrl(value, getProtectedOrigins) {
  let url
  try { url = new URL(value) } catch { return false }
  const port = target => target.port || (target.protocol === 'https:' || target.protocol === 'wss:' ? '443' : '80')
  return getProtectedOrigins().some(origin => {
    const target = parseWebUrl(origin)
    return target && port(url) === port(target) &&
      (url.hostname === target.hostname || (isLoopback(url.hostname) && isLoopback(target.hostname)))
  })
}

function computeZoomFactor(viewWidth) {
  return Math.round(Math.max(0.5, Math.min(1, viewWidth / 960)) * 1000) / 1000
}

function createBrowserHost(window, { session, WebContentsView, getProtectedOrigins }) {
  const pages = new Map()
  const deleted = new Set()
  let nextPageId = 0
  let nextSnapshotId = 0
  let selectedId
  let viewport

  function createPage(id) {
    const page = { id, tabId: String(++nextPageId), url: '', loading: false, error: '', documentVersion: 0 }
    pages.set(id, page)
    return page
  }

  function state(page) {
    const history = pageContents(page)?.navigationHistory
    return {
      url: page?.url ?? '', loading: page?.loading ?? false, error: page?.error ?? '',
      canGoBack: history?.canGoBack() ?? false, canGoForward: history?.canGoForward() ?? false,
    }
  }

  function pageContents(page) {
    const contents = page?.view?.webContents
    return contents && !contents.isDestroyed() ? contents : undefined
  }

  function invalidateDocument(page, isSameDocument = false) {
    page.documentVersion++
    page.snapshotGeneration = undefined
    if (!isSameDocument) page.automationContext = undefined
  }

  function status(id) {
    const page = pages.get(id)
    const next = state(page)
    return {
      available: true,
      sessionId: id,
      tabId: page?.tabId ?? null,
      title: (pageContents(page)?.getTitle() || '').slice(0, 512),
      visible: Boolean(page?.visible && (window.isVisible?.() ?? true)),
      url: next.url.slice(0, 4096),
      loading: next.loading,
      loadError: next.error || null,
      canGoBack: next.canGoBack,
      canGoForward: next.canGoForward,
    }
  }

  function applyZoom(page, force = false) {
    if (!page.visible) return
    const contents = pageContents(page)
    const factor = computeZoomFactor(page.view.getBounds().width)
    if (contents && (force || Math.abs(contents.getZoomFactor() - factor) > 0.001)) {
      contents.setZoomFactor(factor)
    }
  }

  function layout(page, forceZoom = false) {
    if (!page?.view || window.isDestroyed() || window.webContents.isDestroyed()) return
    page.visible = false
    if (selectedId !== page.id || !viewport || !page.url || page.error) {
      page.view.setVisible(false)
      return
    }
    const zoom = window.webContents.getZoomFactor()
    const { width, height } = window.getContentBounds()
    const x = Math.max(0, Math.ceil(viewport.x * zoom))
    const y = Math.max(0, Math.ceil(viewport.y * zoom))
    const right = Math.min(width, Math.floor((viewport.x + viewport.width) * zoom))
    const bottom = Math.min(height, Math.floor((viewport.y + viewport.height) * zoom))
    if (right <= x || bottom <= y) {
      page.view.setVisible(false)
      return
    }
    page.view.setBounds({ x, y, width: right - x, height: bottom - y })
    page.view.setVisible(true)
    page.visible = true
    applyZoom(page, forceZoom)
  }

  function publish(page, forceZoom = false) {
    if (pages.get(page.id) !== page) return
    layout(page, forceZoom)
    sendState(page.id, state(page))
  }

  function sendState(id, next) {
    if (!window.isDestroyed() && !window.webContents.isDestroyed()) {
      window.webContents.send('desktop:browser-state', id, next)
    }
  }

  function createView(page) {
    if (window.isDestroyed() || window.webContents.isDestroyed()) return
    const view = new WebContentsView({
      webPreferences: {
        session, sandbox: true, contextIsolation: true, nodeIntegration: false,
        nodeIntegrationInSubFrames: false, webviewTag: false,
        navigateOnDragDrop: false, disableDialogs: true,
        backgroundThrottling: false,
      },
    })
    page.view = view
    view.setVisible(false)
    view.setBounds({ x: 0, y: 0, width: 900, height: 650 })
    window.contentView.addChildView(view)
    const contents = view.webContents
    contents.setWindowOpenHandler(details => {
      if (details && details.disposition !== 'save-to-disk') {
        const target = parseWebUrl(details.url)
        if (target && !isProtectedUrl(target.href, getProtectedOrigins)) {
          navigate(page, target, details.postBody)
        }
      }
      return { action: 'deny' }
    })
    contents.on('will-prevent-unload', event => event.preventDefault())
    contents.debugger?.on('detach', () => { page.automationContext = undefined })

    function guardNavigation(event) {
      const { url, isMainFrame } = event
      if (!isMainFrame && (url === 'about:blank' || url === 'about:srcdoc')) return
      const target = parseWebUrl(url)
      const blocked = target && isProtectedUrl(target.href, getProtectedOrigins)
      if (target && !blocked) return
      event.preventDefault()
      if (!isMainFrame) return
      page.loading = false
      page.error = blocked ? 'blockedAddress' : 'invalidAddress'
      publish(page)
    }
    contents.on('will-frame-navigate', guardNavigation)
    contents.on('will-redirect', (event, url, _isInPlace, isMainFrame) => {
      guardNavigation({ preventDefault: () => event.preventDefault(), url, isMainFrame })
    })

    function startNavigation({ url, isMainFrame, isSameDocument }) {
      if (!isMainFrame || isSameDocument || !parseWebUrl(url)) return
      invalidateDocument(page)
      page.url = url
      page.loading = true
      page.error = ''
      publish(page)
    }
    contents.on('did-start-navigation', startNavigation)
    contents.on('did-redirect-navigation', startNavigation)
    function commitNavigation(url) {
      if (!parseWebUrl(url)) return
      page.url = url
      page.error = ''
      publish(page, true)
    }
    // Chromium can reset frame zoom on commit even when getZoomFactor still reports the target.
    contents.on('dom-ready', () => applyZoom(page, true))
    contents.on('did-finish-load', () => applyZoom(page, true))
    contents.on('did-navigate', (_event, url) => commitNavigation(url))
    contents.on('did-navigate-in-page', (_event, url, isMainFrame) => {
      if (isMainFrame) {
        invalidateDocument(page, true)
        commitNavigation(url)
      }
    })
    contents.on('did-stop-loading', () => {
      page.loading = false
      publish(page, true)
    })
    contents.on('did-fail-load', (_event, code, _description, url, isMainFrame) => {
      if (!isMainFrame || code === -3 || (url && url !== page.url)) return
      page.loading = false
      page.error ||= 'loadFailed'
      publish(page)
    })
    contents.on('render-process-gone', () => {
      invalidateDocument(page)
      page.pending?.abort()
      page.loading = false
      page.error = 'loadFailed'
      publish(page)
    })
    contents.once('destroyed', () => {
      page.pending?.abort()
      if (pages.get(page.id) === page) {
        if (!window.isDestroyed()) window.contentView.removeChildView(view)
        page.view = undefined
        page.visible = false
        page.error = 'loadFailed'
        page.loading = false
        publish(page)
      }
    })
    return contents
  }

  function navigate(page, url, postBody) {
    invalidateDocument(page)
    if (!url || isProtectedUrl(url.href, getProtectedOrigins)) {
      pageContents(page)?.stop()
      page.loading = false
      page.error = url ? 'blockedAddress' : 'invalidAddress'
      publish(page)
      return
    }
    const contents = pageContents(page) ?? createView(page)
    if (!contents) return
    page.url = url.href
    page.loading = true
    page.error = ''
    publish(page)
    // Main-frame load events report failures, including history and reload requests.
    const options = postBody ? {
      postData: postBody.data,
      extraHeaders: 'content-type: ' + postBody.contentType + (postBody.boundary ? '; boundary=' + postBody.boundary : ''),
    } : undefined
    void contents.loadURL(url.href, options).catch(() => {})
  }

  function close(id) {
    const page = pages.get(id)
    pages.delete(id)
    if (selectedId === id) {
      selectedId = undefined
      viewport = undefined
    }
    if (!page) return
    page.pending?.abort()
    if (page.view) {
      if (!window.isDestroyed()) window.contentView.removeChildView(page.view)
      const contents = page.view.webContents
      if (contents && !contents.isDestroyed()) contents.close()
    }
    sendState(id, state())
  }

  function action(id, command, value) {
    if (deleted.has(id)) return
    if (command === 'navigate') {
      navigate(pages.get(id) ?? createPage(id), parseAddress(value))
      return
    }
    const page = pages.get(id)
    const contents = pageContents(page)
    if (!contents) return
    const history = contents.navigationHistory
    if (command === 'back' && history.canGoBack()) {
      invalidateDocument(page)
      history.goBack()
    }
    if (command === 'forward' && history.canGoForward()) {
      invalidateDocument(page)
      history.goForward()
    }
    if (command === 'reload') {
      if (page.error) navigate(page, parseWebUrl(page.url))
      else {
        invalidateDocument(page)
        contents.reload()
      }
    }
    if (command === 'stop') contents.stop()
  }

  async function automate(id, command, params, signal) {
    if (command === 'discard') {
      deleted.add(id)
      close(id)
      return { output: status(id) }
    }
    if (deleted.has(id)) return { error: 'This browser session was deleted.' }
    if (window.isDestroyed() || window.webContents.isDestroyed()) return { error: 'The Desktop browser window is unavailable.' }
    if (signal.aborted) return { error: 'The browser operation was canceled.' }
    const output = () => ({ output: status(id) })
    if (command === 'close') {
      close(id)
      return output()
    }
    if (command === 'status') return output()
    let page = pages.get(id)
    if (command === 'navigate' && params.action === 'stop') {
      action(id, 'stop')
      return output()
    }
    if (page?.pending) return { error: 'The browser is busy in this session. Retry after the current operation completes.' }
    if (command === 'open') {
      page ??= createPage(id)
      if (params.show === true) window.webContents.send('desktop:browser-reveal', id, params.size ?? 'standard')
      if (params.url) action(id, 'navigate', params.url)
      return output()
    }
    if (command === 'navigate') {
      action(id, params.action || 'navigate', params.url)
      return output()
    }
    if (!pageContents(page) || !page.url) return { error: 'Open or navigate to a web page first.' }
    if (page.loading && command !== 'wait_for') return { error: 'The browser is loading. Use browser__wait_for before retrying.' }
    if (page.error && command !== 'wait_for') return { error: 'The web page failed to load. Navigate to a valid address first.' }
    if (isProtectedUrl(page.url, getProtectedOrigins)) return { error: 'The browser cannot access a protected desktop address.' }

    const operation = new AbortController()
    page.pending = operation
    const combined = AbortSignal.any([signal, operation.signal])
    let onAbort
    const canceled = new Promise(resolve => {
      onAbort = () => {
        const cdp = pageContents(page)?.debugger
        page.automationContext = undefined
        try {
          if (cdp?.isAttached()) cdp.detach()
        } catch {
          // The renderer may already be gone.
        }
        resolve({ error: 'The browser operation was canceled because the request or page closed.' })
      }
      if (combined.aborted) onAbort()
      else combined.addEventListener('abort', onAbort, { once: true })
    })
    const running = runPageCommand(page, command,
      command === 'snapshot' ? { ...params, generation: String(++nextSnapshotId) } : params,
      combined, () => status(id))
      .catch(error => ({
        error: error instanceof BrowserCommandError ? error.message :
          'The browser page changed or could not complete the command. Check its state and retry.',
      }))
      .finally(() => {
        combined.removeEventListener('abort', onAbort)
        page.pending = undefined
      })
    return Promise.race([running, canceled])
  }

  const layoutEvents = ['resize', 'maximize', 'unmaximize', 'enter-full-screen', 'leave-full-screen']
  const relayout = () => layout(pages.get(selectedId))
  for (const event of layoutEvents) window.on(event, relayout)

  return {
    state: id => state(pages.get(id)),
    automate,
    adoptDraft(id) {
      const draftId = 'new_chat'
      const page = pages.get(draftId)
      if (!page || id === draftId || pages.has(id) || deleted.has(id)) return
      pages.delete(draftId)
      page.id = id
      pages.set(id, page)
      if (selectedId === draftId) selectedId = id
      publish(page)
    },
    setBounds(id, bounds) {
      if (!bounds) {
        if (selectedId === id) {
          viewport = undefined
          layout(pages.get(id))
        }
        return
      }
      if (!['x', 'y', 'width', 'height'].every(key => Number.isFinite(bounds[key]))) return
      const previous = selectedId
      selectedId = id
      viewport = bounds
      if (previous !== id) layout(pages.get(previous))
      layout(pages.get(id))
    },
    action,
    close,
    dispose() {
      for (const event of layoutEvents) window.off(event, relayout)
      for (const id of pages.keys()) close(id)
      selectedId = undefined
      viewport = undefined
    },
  }
}

function createBrowserSession(session, getProtectedOrigins) {
  const browserSession = session.fromPartition('slimebot-browser')
  browserSession.setPermissionCheckHandler(() => false)
  browserSession.setPermissionRequestHandler((_contents, _permission, callback) => callback(false))
  if (!downloadGuards.has(browserSession)) {
    browserSession.on('will-download', event => event.preventDefault())
    downloadGuards.add(browserSession)
  }
  browserSession.webRequest.onBeforeRequest(({ url }, callback) => {
    callback({ cancel: isProtectedUrl(url, getProtectedOrigins) })
  })
  return browserSession
}

module.exports = { createBrowserHost, createBrowserSession }
