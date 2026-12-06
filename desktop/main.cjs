const { app, BrowserWindow, WebContentsView, Tray, Menu, dialog, ipcMain, nativeImage, nativeTheme, shell, session, screen, clipboard, Notification } = require('electron')
const { autoUpdater } = require('electron-updater')
const { createBrowserHost, createBrowserSession } = require('./browser.cjs')
const { startBrowserBridge, isSessionId } = require('./browser-bridge.cjs')
const { registerSpeech } = require('./speech.cjs')
const { spawn } = require('node:child_process')
const { randomBytes } = require('node:crypto')
const path = require('node:path')
const { existsSync, mkdirSync, readFileSync, symlinkSync, unlinkSync, writeFileSync } = require('node:fs')
const { realpath, stat } = require('node:fs/promises')

if (!app.isPackaged && process.env.SLIMEBOT_DESKTOP_USER_DATA_DIR) {
  mkdirSync(process.env.SLIMEBOT_DESKTOP_USER_DATA_DIR, { recursive: true })
  app.setPath('userData', process.env.SLIMEBOT_DESKTOP_USER_DATA_DIR)
}
const signedBuild = Boolean(require('./package.json').slimebotSigned)
const PREVIEW_RELEASE_API = 'https://api.github.com/repos/natsuz0ra/SlimeBot/releases/latest'
const PREVIEW_RELEASE_WEB = 'https://github.com/natsuz0ra/SlimeBot/releases/latest'
const PREVIEW_RELEASE_TAG_PATH = '/natsuz0ra/SlimeBot/releases/tag/'
const PREVIEW_RELEASE_TTL = 15 * 60 * 1000
const PREVIEW_USER_AGENT = 'SlimeBot-Desktop'
const previewReleaseCache = { release: null, api: null, checkedAt: 0, rateLimitedUntil: 0, pending: null }

let window
let browserHost
let browserBridge
let speech
let tray
let backend
let backendToken = ''
let backendOrigin = ''
let rendererOrigin = ''
let devServer
let quitting = false
let quitPending = false
let stoppingBackend = false
let updateInfo = null
let updateAvailable = false
let updateError = ''
let job = emptyJob()

const VALID_CLOSE_BEHAVIORS = new Set(['ask', 'tray', 'quit'])
const DEFAULT_WINDOW_BOUNDS = { width: 1280, height: 850, maximized: false }
const MIN_WINDOW_WIDTH = 900
const MIN_WINDOW_HEIGHT = 620
let saveWindowBoundsTimer = null

function preferencesPath() {
  return path.join(app.getPath('userData'), 'desktop-preferences.json')
}

function readPreferences() {
  try {
    return JSON.parse(readFileSync(preferencesPath(), 'utf8')) || {}
  } catch {
    return {}
  }
}

function writePreferences(patch) {
  const next = { ...readPreferences(), ...patch }
  mkdirSync(app.getPath('userData'), { recursive: true })
  writeFileSync(preferencesPath(), JSON.stringify(next, null, 2))
  return next
}

function readCloseBehavior() {
  const raw = readPreferences()
  return VALID_CLOSE_BEHAVIORS.has(raw?.closeBehavior) ? raw.closeBehavior : 'ask'
}

function writeCloseBehavior(value) {
  if (!VALID_CLOSE_BEHAVIORS.has(value)) throw new Error('Invalid close behavior')
  writePreferences({ closeBehavior: value })
  return value
}

function isRectVisibleOnAnyDisplay(rect) {
  const displays = screen.getAllDisplays()
  if (!displays.length) return true
  return displays.some(({ workArea }) => {
    const overlapX = Math.min(rect.x + rect.width, workArea.x + workArea.width) - Math.max(rect.x, workArea.x)
    const overlapY = Math.min(rect.y + rect.height, workArea.y + workArea.height) - Math.max(rect.y, workArea.y)
    return overlapX >= 80 && overlapY >= 80
  })
}

function readWindowBounds() {
  const saved = readPreferences()?.windowBounds
  if (!saved || typeof saved !== 'object') return { ...DEFAULT_WINDOW_BOUNDS }
  const width = Number.isFinite(saved.width) ? Math.max(MIN_WINDOW_WIDTH, Math.round(saved.width)) : DEFAULT_WINDOW_BOUNDS.width
  const height = Number.isFinite(saved.height) ? Math.max(MIN_WINDOW_HEIGHT, Math.round(saved.height)) : DEFAULT_WINDOW_BOUNDS.height
  const maximized = Boolean(saved.maximized)
  if (Number.isFinite(saved.x) && Number.isFinite(saved.y)) {
    const rect = { x: Math.round(saved.x), y: Math.round(saved.y), width, height }
    if (isRectVisibleOnAnyDisplay(rect)) {
      return { ...rect, maximized }
    }
  }
  return { width, height, maximized }
}

function persistWindowBoundsNow() {
  if (saveWindowBoundsTimer) {
    clearTimeout(saveWindowBoundsTimer)
    saveWindowBoundsTimer = null
  }
  if (!window || window.isDestroyed() || window.isMinimized()) return
  const maximized = window.isMaximized()
  const bounds = window.getNormalBounds()
  if (!bounds || bounds.width < MIN_WINDOW_WIDTH || bounds.height < MIN_WINDOW_HEIGHT) return
  try {
    writePreferences({
      windowBounds: {
        x: Math.round(bounds.x),
        y: Math.round(bounds.y),
        width: Math.round(bounds.width),
        height: Math.round(bounds.height),
        maximized,
      },
    })
  } catch {
    // Ignore transient preference write failures.
  }
}

function schedulePersistWindowBounds() {
  if (saveWindowBoundsTimer) clearTimeout(saveWindowBoundsTimer)
  saveWindowBoundsTimer = setTimeout(persistWindowBoundsNow, 250)
}

let chinese = false
const label = (zh, en) => chinese ? zh : en

function emptyJob() {
  return {
    phase: 'idle', current: `v${app.getVersion()}`, target: '', message: '', error: '',
    manualHint: '', downloadedBytes: 0, totalBytes: 0, progressPercent: 0,
    updatedAt: new Date().toISOString(),
  }
}

function setJob(values) {
  job = { ...job, ...values, updatedAt: new Date().toISOString() }
}

function backendExecutable() {
  if (process.env.SLIMEBOT_DESKTOP_BINARY && !app.isPackaged) return process.env.SLIMEBOT_DESKTOP_BINARY
  return app.isPackaged
    ? path.join(process.resourcesPath, 'bin', process.platform === 'win32' ? 'slimebot.exe' : 'slimebot')
    : path.join(__dirname, 'build', process.platform === 'win32' ? 'slimebot.exe' : 'slimebot')
}

function startBackend() {
  stoppingBackend = false
  return new Promise((resolve, reject) => {
    const token = randomBytes(32).toString('hex')
    const backendEnv = { ...process.env }
    delete backendEnv.JWT_SECRET
    const child = spawn(backendExecutable(), ['desktop-host'], {
      cwd: app.getPath('home'),
      env: backendEnv,
      stdio: ['pipe', 'pipe', 'pipe'],
      windowsHide: true,
    })
    backend = child
    let settled = false
    let output = ''
    let errors = ''
    const timer = setTimeout(() => fail(new Error(label('后端启动超时', 'Backend startup timed out'))), 30000)

    function fail(error) {
      if (settled) return
      settled = true
      clearTimeout(timer)
      child.kill()
      reject(new Error(`${error.message}${errors ? `\n${errors.slice(-2000)}` : ''}`))
    }

    child.once('error', fail)
    child.stdin.on('error', fail)
    child.on('exit', (code, signal) => {
      if (!settled) {
        fail(new Error(`Backend exited before ready (${code ?? signal})`))
      } else if (backend === child && !stoppingBackend && !quitting) {
        backend = null
        backendOrigin = ''
        void recover(new Error(`Backend exited (${code ?? signal})`))
      }
    })
    child.stderr.on('data', chunk => { errors = (errors + chunk.toString()).slice(-8000) })
    child.stdout.on('data', chunk => {
      if (settled) return
      output += chunk.toString()
      if (output.length > 8192) return fail(new Error('Invalid backend ready message'))
      const newline = output.indexOf('\n')
      if (newline < 0) return
      try {
        const ready = JSON.parse(output.slice(0, newline))
        if (ready.version !== '1' || !/^127\.0\.0\.1:\d+$/.test(ready.address)) {
          throw new Error('Invalid backend address or protocol')
        }
        backendToken = token
        backendOrigin = `http://${ready.address}`
        settled = true
        clearTimeout(timer)
        resolve(backendOrigin)
      } catch (error) {
        fail(error)
      }
    })
    child.stdin.write(`${JSON.stringify({ token, browser: browserBridge.config })}\n`)
  })
}

async function stopBackend() {
  const child = backend
  if (!child || child.exitCode !== null) return
  stoppingBackend = true
  child.stdin.end()
  await Promise.race([
    new Promise(resolve => child.once('exit', resolve)),
    new Promise(resolve => setTimeout(resolve, 6000)),
  ])
  if (child.exitCode === null) child.kill()
  backend = null
  backendOrigin = ''
  backendToken = ''
}

async function recover(error) {
  if (quitting) return
  window?.hide()
  const result = await dialog.showMessageBox({
    type: 'error', title: 'SlimeBot', message: label('桌面服务已停止', 'Desktop service stopped'),
    detail: error.message,
    buttons: [label('重试', 'Retry'), label('退出', 'Quit')],
    defaultId: 0, cancelId: 1,
  })
  if (result.response !== 0) return requestQuit(true)
  try {
    const origin = await startRenderer()
    if (window) {
      await window.loadURL(origin)
      showWindow()
    } else {
      makeWindow(origin)
    }
  } catch (retryError) {
    await recover(retryError)
  }
}

function showWindow() {
  if (!window) return
  if (window.isMinimized()) window.restore()
  window.show()
  window.focus()
}

function hideWindowToTray() {
  browserHost?.dispose()
  window?.hide()
}

function openExternalWebUrl(url) {
  try {
    const target = new URL(url)
    if (target.protocol !== 'http:' && target.protocol !== 'https:') return false
    void shell.openExternal(target.href)
    return true
  } catch {
    return false
  }
}

function protectedBrowserOrigins() {
  return [backendOrigin, rendererOrigin, browserBridge?.origin]
}

function makeWindow(origin) {
  const dark = nativeTheme.shouldUseDarkColors
  const savedBounds = readWindowBounds()
  window = new BrowserWindow({
    width: savedBounds.width,
    height: savedBounds.height,
    ...(typeof savedBounds.x === 'number' && typeof savedBounds.y === 'number' ? { x: savedBounds.x, y: savedBounds.y } : {}),
    minWidth: MIN_WINDOW_WIDTH,
    minHeight: MIN_WINDOW_HEIGHT,
    title: 'SlimeBot',
    icon: path.join(__dirname, 'resources', 'icon.png'),
    backgroundColor: windowBackground(dark),
    ...(process.platform === 'win32' && { titleBarStyle: 'hidden', titleBarOverlay: titleBarOverlay(dark) }),
    ...(process.platform === 'darwin' && { titleBarStyle: 'hiddenInset', trafficLightPosition: { x: 12, y: 12 } }),
    show: false,
    webPreferences: {
      preload: path.join(__dirname, 'preload.cjs'),
      nodeIntegration: false,
      contextIsolation: true,
      sandbox: true,
    },
  })
  const hostWindow = window
  const host = createBrowserHost(hostWindow, {
    session: createBrowserSession(session, protectedBrowserOrigins),
    WebContentsView,
    getProtectedOrigins: protectedBrowserOrigins,
  })
  browserHost = host
  hostWindow.webContents.on('did-start-navigation', ({ isMainFrame, isSameDocument }) => {
    if (isMainFrame && !isSameDocument) {
      host.dispose()
      speech?.cancel()
    }
  })
  hostWindow.webContents.on('render-process-gone', () => {
    host.dispose()
    speech?.cancel()
  })
  hostWindow.once('closed', () => {
    host.dispose()
    speech?.cancel()
    if (window === hostWindow) {
      window = undefined
      browserHost = undefined
    }
  })
  window.once('ready-to-show', () => {
    if (savedBounds.maximized) window.maximize()
    showWindow()
  })
  window.on('resize', schedulePersistWindowBounds)
  window.on('move', schedulePersistWindowBounds)
  window.on('maximize', schedulePersistWindowBounds)
  window.on('unmaximize', schedulePersistWindowBounds)
  window.on('close', event => {
    persistWindowBoundsNow()
    if (quitting) return
    event.preventDefault()
    const behavior = readCloseBehavior()
    if (behavior === 'tray') {
      hideWindowToTray()
      return
    }
    if (behavior === 'quit') {
      void requestQuit(true)
      return
    }
    if (!window.webContents || window.webContents.isDestroyed() || window.webContents.isLoadingMainFrame()) {
      void requestQuit(true)
      return
    }
    showWindow()
    window.webContents.send('desktop:close-requested')
  })
  window.webContents.on('will-navigate', (event, url) => {
    if (url.startsWith(`${rendererOrigin}/`)) return
    event.preventDefault()
    openExternalWebUrl(url)
  })
  window.webContents.setWindowOpenHandler(({ url }) => {
    openExternalWebUrl(url)
    return { action: 'deny' }
  })
  void window.loadURL(origin)
}

function windowBackground(dark) {
  return dark ? '#0f0f11' : '#f5f5f7'
}

function titleBarOverlay(dark) {
  return { color: '#00000000', symbolColor: dark ? '#e4e4e7' : '#111827', height: 40 }
}

async function startRenderer() {
  browserBridge ??= await startBrowserBridge(() => browserHost)
  const origin = await startBackend()
  if (!app.isPackaged && process.argv.includes('--vite')) {
    try {
      await devServer?.close()
      const { startDevServer } = await import('../frontend/desktop-dev.mjs')
      devServer = await startDevServer(origin)
      rendererOrigin = devServer.resolvedUrls.local[0].replace(/\/$/, '')
      return rendererOrigin
    } catch (error) {
      await stopBackend()
      throw error
    }
  }
  rendererOrigin = origin
  return rendererOrigin
}

async function checkedDirectory(value) {
  if (typeof value !== 'string' || !path.isAbsolute(value)) throw new Error('Expected an absolute directory')
  const directory = await realpath(value)
  if (!(await stat(directory)).isDirectory()) throw new Error('Expected an existing directory')
  return directory
}

function findExecutableOnPath(names) {
  for (const directory of (process.env.PATH || '').split(path.delimiter)) {
    if (!directory) continue
    for (const name of names) {
      const candidate = path.join(directory, name)
      if (existsSync(candidate)) return candidate
    }
  }
}

function findVSCodeExecutable() {
  if (process.platform === 'win32') {
    const windowsRoots = [process.env.LOCALAPPDATA && path.join(process.env.LOCALAPPDATA, 'Programs'), process.env.ProgramFiles, process.env['ProgramFiles(x86)']]
    const installed = windowsRoots.filter(Boolean).map(root => path.join(root, 'Microsoft VS Code', 'Code.exe')).find(existsSync)
    if (installed) return installed
    const launcher = findExecutableOnPath(['Code.exe', 'code.exe', 'code.cmd', 'code'])
    if (!launcher) return
    if (path.basename(launcher).toLowerCase() === 'code.exe') return launcher
    const executable = path.resolve(path.dirname(launcher), '..', 'Code.exe')
    return existsSync(executable) ? executable : undefined
  }
  return findExecutableOnPath(['code'])
}

function sanitizedEditorEnvironment() {
  const env = { ...process.env }
  for (const name of Object.keys(env)) {
    if (/^(?:ELECTRON_|VSCODE_)/i.test(name) || name.toUpperCase() === 'NODE_OPTIONS') delete env[name]
  }
  return env
}

function hasVSCodeProtocolHandler() {
  try {
    return Boolean(app.getApplicationNameForProtocol('vscode://'))
  } catch {
    return false
  }
}

function hasVSCode() {
  if (findVSCodeExecutable() || hasVSCodeProtocolHandler()) return true
  if (process.platform !== 'darwin') return false
  return [
    '/Applications/Visual Studio Code.app',
    ...(process.env.HOME ? [path.join(process.env.HOME, 'Applications', 'Visual Studio Code.app')] : []),
  ].some(existsSync)
}

async function checkedFile(value) {
  if (typeof value !== 'string' || !path.isAbsolute(value)) throw new Error('Expected an absolute file')
  const filePath = await realpath(value)
  if (!(await stat(filePath)).isFile()) throw new Error('Expected an existing file')
  return filePath
}

function vsCodeExternalUrl(targetPath, isDirectory = true, line) {
  const normalized = targetPath.replace(/\\/g, '/')
  const encoded = normalized.split('/').map(segment => encodeURIComponent(segment).replace(/%3A/gi, ':')).join('/')
  const suffix = isDirectory && !normalized.endsWith('/') ? '/' : ''
  return `vscode://file/${encoded}${suffix}${line ? `:${line}` : ''}`
}

function launchEditor(command, args, cwd) {
  return new Promise(resolve => {
    let child
    try {
      child = spawn(command, args, {
        cwd,
        detached: true,
        stdio: 'ignore',
        env: sanitizedEditorEnvironment(),
      })
    } catch {
      resolve(false)
      return
    }
    child.once('error', () => resolve(false))
    child.once('spawn', () => {
      try {
        child.unref()
      } catch {
        resolve(false)
        return
      }
      resolve(true)
    })
  })
}

async function openInEditor(directory) {
  const executable = findVSCodeExecutable()
  if (executable && await launchEditor(executable, ['--new-window', directory], directory)) return
  if (process.platform === 'darwin' && hasVSCode() && await launchEditor('/usr/bin/open', [
    '-b', 'com.microsoft.VSCode', '--args', '--new-window', directory,
  ], directory)) return
  try {
    await shell.openExternal(vsCodeExternalUrl(directory))
    return
  } catch {
    throw new Error(label('无法启动 VS Code', 'Could not launch VS Code'))
  }
}

async function openFileInEditor(filePath, line) {
  const target = line ? `${filePath}:${line}` : filePath
  const cwd = path.dirname(filePath)
  const executable = findVSCodeExecutable()
  if (executable && await launchEditor(executable, ['--goto', target], cwd)) return
  if (process.platform === 'darwin' && hasVSCode() && await launchEditor('/usr/bin/open', [
    '-b', 'com.microsoft.VSCode', '--args', '--goto', target,
  ], cwd)) return
  try {
    await shell.openExternal(vsCodeExternalUrl(filePath, false, line))
    return
  } catch {
    throw new Error(label('无法启动 VS Code', 'Could not launch VS Code'))
  }
}

function trayMenuIcon(kind) {
  const dark = nativeTheme.shouldUseDarkColors
  const suffix = process.platform === 'darwin' ? 'dark' : (dark ? 'light' : 'dark')
  const icon = nativeImage.createFromPath(path.join(__dirname, 'resources', `tray-${kind}-${suffix}.png`)).resize({ width: 14, height: 14 })
  if (process.platform === 'darwin') icon.setTemplateImage(true)
  return icon
}

function updateTrayMenu() {
  if (!tray) return
  tray.setContextMenu(Menu.buildFromTemplate([
    { label: label('打开', 'Open'), icon: trayMenuIcon('open'), click: showWindow },
    { label: label('退出', 'Quit'), icon: trayMenuIcon('quit'), click: () => { void requestQuit(true) } },
  ]))
}

function makeTray() {
  const trayImage = nativeImage.createFromPath(path.join(__dirname, 'resources', process.platform === 'darwin' ? 'trayTemplate.png' : 'tray.png'))
  if (process.platform === 'darwin') trayImage.setTemplateImage(true)
  tray = new Tray(trayImage)
  tray.setToolTip('SlimeBot')
  updateTrayMenu()
  nativeTheme.on('updated', updateTrayMenu)
  tray.on('click', showWindow)
}

async function requestQuit(force = false) {
  if (quitPending || quitting) return
  quitPending = true
  if (!force && backend) {
    const result = await dialog.showMessageBox({
      type: 'question', title: 'SlimeBot',
      message: label('退出 SlimeBot？', 'Quit SlimeBot?'),
      detail: label('消息平台和后台任务会停止。关闭窗口可让它们继续运行。', 'Message platforms and background tasks will stop. Close the window to keep them running.'),
      buttons: [label('取消', 'Cancel'), label('退出', 'Quit')],
      defaultId: 1, cancelId: 0,
    })
    if (result.response !== 1) {
      quitPending = false
      return
    }
  }
  quitting = true
  browserBridge?.close()
  speech?.close()
  await stopBackend()
  await devServer?.close()
  app.quit()
}

function registerSecurity() {
  function withBrowser(handler) {
    return (event, id, ...args) => {
      verifySender(event)
      if (!isSessionId(id) || !browserHost) throw new Error('Desktop browser unavailable or invalid session')
      return handler(browserHost, id, ...args)
    }
  }
  ipcMain.handle('desktop:browser-state', withBrowser((host, id) => host.state(id)))
  ipcMain.handle('desktop:browser-bounds', withBrowser((host, id, bounds) => host.setBounds(id, bounds)))
  ipcMain.handle('desktop:browser-action', withBrowser((host, id, action, value) => host.action(id, action, value)))
  ipcMain.handle('desktop:browser-close', withBrowser((host, id) => host.close(id)))
  ipcMain.handle('desktop:browser-adopt-draft', withBrowser((host, id) => host.adoptDraft(id)))
  ipcMain.handle('desktop:set-titlebar-theme', (event, theme) => {
    verifySender(event)
    if (theme !== 'dark' && theme !== 'light') throw new Error('Invalid desktop theme')
    const dark = theme === 'dark'
    window.setBackgroundColor(windowBackground(dark))
    if (process.platform === 'win32') window.setTitleBarOverlay(titleBarOverlay(dark))
  })
  ipcMain.handle('desktop:open-path', async (event, value) => {
    verifySender(event)
    const error = await shell.openPath(await checkedDirectory(value))
    if (error) throw new Error(error)
  })
  ipcMain.handle('desktop:editor-available', event => {
    verifySender(event)
    return hasVSCode()
  })
  ipcMain.handle('desktop:open-in-editor', async (event, value) => {
    verifySender(event)
    await openInEditor(await checkedDirectory(value))
  })
  ipcMain.handle('desktop:open-file-in-editor', async (event, value, line) => {
    verifySender(event)
    if (line !== undefined && (!Number.isInteger(line) || line <= 0)) throw new Error('Expected a positive line number')
    await openFileInEditor(await checkedFile(value), line)
  })
  ipcMain.handle('desktop:reveal-file', async (event, value) => {
    verifySender(event)
    shell.showItemInFolder(await checkedFile(value))
  })
  ipcMain.handle('desktop:notify', (event, payload) => {
    verifySender(event)
    if (!Notification.isSupported() || window?.isFocused()) return false
    const notification = new Notification({ title: 'SlimeBot', body: String(payload?.body || '').slice(0, 240) })
    notification.on('click', () => { window?.show(); window?.focus() })
    notification.show()
    return true
  })
  ipcMain.handle('desktop:choose-working-directory', async (event, currentPath) => {
    verifySender(event)
    const options = { properties: ['openDirectory'] }
    if (typeof currentPath === 'string' && path.isAbsolute(currentPath) && existsSync(currentPath)) options.defaultPath = currentPath
    const result = await dialog.showOpenDialog(window, options)
    return result.canceled ? '' : result.filePaths[0] || ''
  })
  ipcMain.handle('desktop:get-close-behavior', event => {
    verifySender(event)
    return readCloseBehavior()
  })
  ipcMain.handle('desktop:set-close-behavior', (event, value) => {
    verifySender(event)
    return writeCloseBehavior(value)
  })
  ipcMain.handle('desktop:respond-close', (event, payload) => {
    verifySender(event)
    const action = payload?.action
    if (action !== 'tray' && action !== 'quit') throw new Error('Invalid close action')
    if (payload?.remember) writeCloseBehavior(action)
    if (action === 'tray') hideWindowToTray()
    else void requestQuit(true)
  })
  ipcMain.handle('desktop:write-clipboard', (event, text) => {
    verifySender(event)
    clipboard.writeText(String(text ?? ''))
  })
  const webSession = session.defaultSession
  webSession.setPermissionRequestHandler((contents, permission, callback, details) => {
    const trusted = Boolean(
      window && !window.isDestroyed() && contents === window.webContents && rendererOrigin &&
      (details?.requestingUrl?.startsWith(`${rendererOrigin}/`) || contents.getURL().startsWith(`${rendererOrigin}/`)),
    )
    if (trusted && (permission === 'clipboard-sanitized-write' || permission === 'clipboard-write')) {
      callback(true)
      return
    }
    if (permission === 'media') {
      const requestingUrl = details?.requestingUrl || contents?.getURL()
      const audioOnly = !Array.isArray(details?.mediaTypes) ||
        (details.mediaTypes.length > 0 && details.mediaTypes.every(type => type === 'audio'))
      callback(Boolean(trusted && requestingUrl?.startsWith(`${rendererOrigin}/`) && audioOnly))
      return
    }
    callback(false)
  })
  webSession.webRequest.onBeforeSendHeaders((details, callback) => {
    const contents = window && !window.isDestroyed() ? window.webContents : undefined
    if (backendOrigin && backendToken && contents && details.webContentsId === contents.id &&
      (details.url.startsWith(`${rendererOrigin}/api/`) || details.url.startsWith(rendererOrigin.replace('http:', 'ws:') + '/ws/'))) {
      details.requestHeaders.Authorization = `Bearer ${backendToken}`
    }
    callback({ requestHeaders: details.requestHeaders })
  })
}

function registerUpdates() {
  autoUpdater.autoDownload = false
  autoUpdater.autoInstallOnAppQuit = false
  autoUpdater.on('update-available', info => {
    updateInfo = info
    updateAvailable = true
  })
  autoUpdater.on('update-not-available', info => {
    updateInfo = info
    updateAvailable = false
  })
  autoUpdater.on('download-progress', progress => {
    setJob({ phase: 'downloading', downloadedBytes: progress.transferred, totalBytes: progress.total, progressPercent: Math.trunc(progress.percent) })
  })
  autoUpdater.on('update-downloaded', () => setJob({ phase: 'ready' }))
  autoUpdater.on('error', error => {
    updateError = error.message
    setJob({ phase: 'failed', error: error.message })
  })

  ipcMain.handle('desktop:update-check', async (event, force = false) => {
    verifySender(event)
    if (!signedBuild) return checkPreviewUpdate(force === true)
    updateError = ''
    const result = await autoUpdater.checkForUpdates()
    const info = result?.updateInfo || updateInfo
    const latest = info?.version ? `v${info.version}` : `v${app.getVersion()}`
    return {
      current: `v${app.getVersion()}`, latest, updateAvailable,
      canApply: updateAvailable, reason: updateError,
      releaseName: latest,
      releaseNotes: typeof info?.releaseNotes === 'string' ? info.releaseNotes : '',
      releaseUrl: `https://github.com/natsuz0ra/SlimeBot/releases/tag/${latest}`,
      publishedAt: info?.releaseDate || '', assetName: '', manualHint: '',
    }
  })
  ipcMain.handle('desktop:update-job', event => { verifySender(event); return job })
  ipcMain.handle('desktop:update-apply', async event => {
    verifySender(event)
    if (!signedBuild) throw new Error(label('预览版请从 Release 页面下载安装包', 'Download the preview installer from Releases'))
    if (job.phase === 'ready') {
      const result = await dialog.showMessageBox(window, {
        type: 'question', title: 'SlimeBot',
        message: label('安装更新并重启？', 'Install update and restart?'),
        detail: label('消息平台和后台任务会在重启期间中断。', 'Message platforms and background tasks will pause during restart.'),
        buttons: [label('取消', 'Cancel'), label('安装并重启', 'Install and Restart')],
        defaultId: 1, cancelId: 0,
      })
      if (result.response === 1) {
        setJob({ phase: 'installing' })
        quitting = true
        browserHost?.dispose()
        browserBridge?.close()
        await Promise.all([speech?.close(), stopBackend()])
        setTimeout(() => autoUpdater.quitAndInstall(true, true), 100)
      }
      return job
    }
    if (!updateAvailable) throw new Error(label('没有可安装的更新', 'No update is available'))
    setJob({ phase: 'downloading', target: `v${updateInfo.version}`, error: '' })
    await autoUpdater.downloadUpdate()
    return job
  })
}

function previewRateLimitDeadline(headers) {
  const now = Date.now()
  const reset = Number(headers.get('X-RateLimit-Reset')) * 1000
  const retryAfter = headers.get('Retry-After') || ''
  const retry = /^\d+$/.test(retryAfter) ? now + Number(retryAfter) * 1000 : Date.parse(retryAfter)
  const retryIsFuture = Number.isFinite(retry) && retry > now
  if (Number.isFinite(reset) && reset > now && (!retryIsFuture || (
    headers.get('X-RateLimit-Remaining') === '0' && reset > retry
  ))) return reset
  return retryIsFuture ? retry : now + PREVIEW_RELEASE_TTL
}

async function fetchPreviewRelease() {
  const cache = previewReleaseCache
  const signal = AbortSignal.timeout(45_000)
  if (Date.now() >= cache.rateLimitedUntil) {
    const headers = { Accept: 'application/vnd.github+json', 'User-Agent': PREVIEW_USER_AGENT }
    const token = ['SLIMEBOT_GITHUB_TOKEN', 'GITHUB_TOKEN', 'GH_TOKEN']
      .map(name => process.env[name]?.trim()).find(Boolean)
    if (token) headers.Authorization = `Bearer ${token}`
    if (cache.api?.etag) headers['If-None-Match'] = cache.api.etag

    const response = await fetch(PREVIEW_RELEASE_API, { headers, signal })
    if (response.status === 304 && cache.api?.etag) {
      cache.api.etag = response.headers.get('ETag') || cache.api.etag
      return cache.api.release
    }
    if (response.ok) {
      const release = await response.json()
      if (typeof release?.tag_name !== 'string' || !release.tag_name.trim()) {
        throw new Error(label('GitHub 返回的发布信息缺少版本号。', 'GitHub returned release information without a version tag.'))
      }
      cache.api = { release, etag: response.headers.get('ETag') }
      return release
    }
    const rateLimited = (response.status === 403 || response.status === 429) && (
      response.headers.get('X-RateLimit-Remaining') === '0' || (await response.text()).toLowerCase().includes('rate limit')
    )
    if (!response.bodyUsed) await response.body?.cancel()
    if (!rateLimited) {
      throw new Error(label(`无法从 GitHub 检查更新（HTTP ${response.status}）。`, `Could not check for updates on GitHub (HTTP ${response.status}).`))
    }
    cache.rateLimitedUntil = previewRateLimitDeadline(response.headers)
  }

  try {
    const response = await fetch(PREVIEW_RELEASE_WEB, {
      redirect: 'manual', headers: { 'User-Agent': PREVIEW_USER_AGENT }, signal,
    })
    const location = response.headers.get('Location')
    await response.body?.cancel()
    if (response.status < 300 || response.status >= 400 || !location) {
      throw new Error('GitHub release page did not return a redirect')
    }
    const url = new URL(location, PREVIEW_RELEASE_WEB)
    if (url.origin !== 'https://github.com' || url.username || url.password ||
      !url.pathname.toLowerCase().startsWith(PREVIEW_RELEASE_TAG_PATH.toLowerCase())) {
      throw new Error('GitHub release page did not redirect to a SlimeBot release tag')
    }
    const tag = decodeURIComponent(url.pathname.slice(PREVIEW_RELEASE_TAG_PATH.length))
    if (!tag.trim()) throw new Error('GitHub release page returned an empty tag')
    return { tag_name: tag, html_url: url.href }
  } catch (error) {
    throw new Error(label(
      'GitHub 发布接口请求受限，发布页面也暂时无法访问。请稍后再检查更新。',
      'GitHub is rate limiting update checks and the release page is unavailable. Try again later.',
    ), { cause: error })
  }
}

async function checkPreviewUpdate(force = false) {
  const cache = previewReleaseCache
  if (force || !cache.release || Date.now() - cache.checkedAt >= PREVIEW_RELEASE_TTL) {
    cache.pending ??= fetchPreviewRelease()
      .then(release => {
        cache.release = release
        cache.checkedAt = Date.now()
      })
      .catch(error => {
        if (!cache.release) throw error
      })
      .finally(() => { cache.pending = null })
    await cache.pending
  }
  const release = cache.release
  const latest = String(release.tag_name || '')
  const current = `v${app.getVersion()}`
  const versionParts = value => /^v?(\d+)\.(\d+)\.(\d+)$/.exec(value)?.slice(1).map(Number)
  const left = versionParts(latest)
  const right = versionParts(current)
  const hasUpdate = Boolean(left && right && left.some((part, index) => part > right[index] && left.slice(0, index).every((value, i) => value === right[i])))
  const reason = label('未签名预览版：请从 Release 页面下载安装包', 'Unsigned preview: download the installer from Releases')
  return {
    current, latest, updateAvailable: hasUpdate, canApply: false,
    reason: hasUpdate ? reason : '', releaseName: release.name || latest,
    releaseNotes: hasUpdate ? release.body || '' : '', releaseUrl: release.html_url || '',
    publishedAt: release.published_at || '', assetName: '', manualHint: hasUpdate ? reason : '',
  }
}

function installMacCLIInPath() {
  if (process.platform !== 'darwin') return
  const target = backendExecutable()
  if (!existsSync(target)) {
    void dialog.showMessageBox({
      type: 'error',
      title: 'SlimeBot',
      message: label('未找到 slimebot 命令行程序', 'slimebot CLI binary was not found'),
      detail: target,
    })
    return
  }
  const candidates = ['/usr/local/bin', path.join(app.getPath('home'), '.local', 'bin')]
  for (const dir of candidates) {
    try {
      mkdirSync(dir, { recursive: true })
      const linkPath = path.join(dir, 'slimebot')
      try { unlinkSync(linkPath) } catch { /* ignore if missing */ }
      symlinkSync(target, linkPath)
      const inPath = (process.env.PATH || '').split(':').includes(dir)
      const hint = inPath
        ? label(`现在可以直接在终端运行 slimebot。`, 'You can now run `slimebot` in your terminal.')
        : label(`请确保 ${dir} 已加入你的 shell PATH。`, `Make sure ${dir} is included in your shell PATH.`)
      void dialog.showMessageBox({
        type: 'info',
        title: 'SlimeBot',
        message: label('slimebot 命令行工具已安装', 'slimebot CLI installed'),
        detail: `${linkPath} → ${target}\n\n${hint}`,
      })
      return
    } catch {
      // Try next writable directory.
    }
  }
  void dialog.showMessageBox({
    type: 'error',
    title: 'SlimeBot',
    message: label('安装命令行工具失败', 'Failed to install CLI'),
    detail: label(`无法创建符号链接，请手动将 ${path.dirname(target)} 加入 PATH。`, `Could not create symlink. Add ${path.dirname(target)} to your PATH manually.`),
  })
}

function verifySender(event) {
  if (!window || !backendOrigin || event.sender !== window.webContents || event.senderFrame !== window.webContents.mainFrame ||
    !event.senderFrame.url.startsWith(`${rendererOrigin}/`)) {
    throw new Error('Untrusted desktop request')
  }
}

if (!app.requestSingleInstanceLock()) {
  app.quit()
} else {
  app.on('second-instance', showWindow)
  app.on('activate', showWindow)
  app.on('window-all-closed', () => {})
  app.on('before-quit', event => {
    if (!quitting) {
      event.preventDefault()
      void requestQuit()
    }
  })
  app.whenReady().then(async () => {
    chinese = app.getLocale().toLowerCase().startsWith('zh')
    if (process.platform === 'win32') app.setAppUserModelId('com.natsuzora.slimebot.desktop')
    registerSecurity()
    speech = registerSpeech({ app, dialog, ipcMain, verifySender, currentWindow: () => window })
    registerUpdates()
    makeTray()
    Menu.setApplicationMenu(Menu.buildFromTemplate([
      { label: 'SlimeBot', submenu: [
        { label: label('打开', 'Open'), click: showWindow },
        ...(process.platform === 'darwin'
          ? [{ label: label('安装命令行工具 (slimebot)', "Install 'slimebot' CLI in PATH"), click: installMacCLIInPath }]
          : []),
        { type: 'separator' },
        { label: label('退出', 'Quit'), accelerator: 'CommandOrControl+Q', click: () => { void requestQuit(true) } },
      ] },
      { role: 'editMenu' },
    ]))
    try {
      const origin = await startRenderer()
      makeWindow(origin)
    } catch (error) {
      await recover(error)
    }
  }).catch(error => { void recover(error) })
}
