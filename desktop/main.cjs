const { app, BrowserWindow, WebContentsView, Tray, Menu, dialog, ipcMain, nativeImage, nativeTheme, shell, session, screen, clipboard, Notification } = require('electron')
const { autoUpdater } = require('electron-updater')
const { createBrowserHost, createBrowserSession } = require('./browser.cjs')
const { startBrowserBridge, isSessionId } = require('./browser-bridge.cjs')
const { registerSpeech } = require('./speech.cjs')
const { connectLocalHost } = require('./host-client.cjs')
const { createBackendDiagnostics, backendFailureDetail } = require('./backend-diagnostics.cjs')
const { inspectMacCLI, installMacCLI, readMacLoginPath, uninstallMacCLI, runMacCLIStartup } = require('./mac-cli.cjs')
const { createMacUpdater, installAndRestart } = require('./mac-updater.cjs')
const { spawn } = require('node:child_process')
const path = require('node:path')
const { existsSync, mkdirSync, readFileSync, writeFileSync } = require('node:fs')
const { realpath, stat } = require('node:fs/promises')

if (!app.isPackaged && process.env.SLIMEBOT_DESKTOP_USER_DATA_DIR) {
  mkdirSync(process.env.SLIMEBOT_DESKTOP_USER_DATA_DIR, { recursive: true })
  app.setPath('userData', process.env.SLIMEBOT_DESKTOP_USER_DATA_DIR)
}
app.commandLine?.appendSwitch('force-webrtc-ip-handling-policy', 'disable_non_proxied_udp')
const desktopPackage = require('./package.json')
const signedBuild = Boolean(desktopPackage.slimebotSigned)
const autoUpdateBuild = Boolean(desktopPackage.slimebotAutoUpdate) || signedBuild
const PREVIEW_RELEASE_API = 'https://api.github.com/repos/natsuz0ra/SlimeBot/releases/latest'
const PREVIEW_RELEASE_WEB = 'https://github.com/natsuz0ra/SlimeBot/releases/latest'
const PREVIEW_RELEASE_TAG_PATH = '/natsuz0ra/SlimeBot/releases/tag/'
const PREVIEW_RELEASE_TTL = 10 * 60 * 1000
const PREVIEW_USER_AGENT = 'SlimeBot-Desktop'
const previewReleaseCache = { release: null, api: null, checkedAt: 0, rateLimitedUntil: 0, pending: null }

let window
let unreadNotifications = 0
let browserHost
let browserBridge
let speech
let tray
let backend
let backendStartup
let backendToken = ''
let backendOrigin = ''
let rendererOrigin = ''
let devServer
let quitting = false
let quitPending = false
let updateInfo = null
let updateAvailable = false
let updateError = ''
let updateDownload = null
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

function registerPanelWidths() {
  const keys = new Set(['slimebot:sidebar-width', 'slimebot:rail-width', 'slimebot:inspector-width'])
  ipcMain.handle('desktop:get-panel-width', (event, key) => {
    verifyRendererSender(event)
    if (!keys.has(key)) throw new Error('Invalid panel')
    return readPreferences().panelWidths?.[key] ?? null
  })
  ipcMain.handle('desktop:set-panel-width', (event, key, width) => {
    verifyRendererSender(event)
    if (!keys.has(key) || (width !== null && (!Number.isSafeInteger(width) || width <= 0))) {
      throw new Error('Invalid panel width')
    }
    const panelWidths = { ...readPreferences().panelWidths }
    if (width === null) delete panelWidths[key]
    else panelWidths[key] = width
    writePreferences({ panelWidths })
  })
  ipcMain.handle('desktop:get-collapsed-sidebar-groups', event => {
    verifyRendererSender(event)
    const raw = readPreferences().collapsedSidebarGroups
    return Array.isArray(raw) ? raw.filter(item => typeof item === 'string' && item.length <= 4096) : []
  })
  ipcMain.handle('desktop:set-collapsed-sidebar-groups', (event, groups) => {
    verifyRendererSender(event)
    if (!Array.isArray(groups) || groups.length > 500 || groups.some(item => typeof item !== 'string' || item.length > 4096)) {
      throw new Error('Invalid collapsed sidebar groups')
    }
    writePreferences({ collapsedSidebarGroups: [...new Set(groups)] })
  })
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

async function startBackend() {
  const startup = new AbortController()
  backendStartup = startup
  const rendererPath = app.isPackaged
    ? path.join(process.resourcesPath, 'renderer')
    : path.resolve(__dirname, '../web/dist')
  const executable = backendExecutable()
  const diagnostics = process.platform === 'win32' ? createBackendDiagnostics({
    executable, version: app.getVersion(), logPath: path.join(app.getPath('userData'), 'backend-diagnostics.log'),
  }) : undefined
  try {
    const connection = await connectLocalHost({
      executable,
      diagnostics,
      browser: browserBridge.config,
      rendererPath: app.isPackaged || existsSync(path.join(rendererPath, 'index.html')) ? rendererPath : undefined,
      userHome: app.getPath('home'),
      cwd: app.getPath('userData'),
      signal: startup.signal,
      async onLost(error) {
        if (backend !== connection || quitting) return
        await stopBackend('connection-lost')
        void recover(error)
      },
    })
    if (startup.signal.aborted) {
      await connection.detach('startup-cancelled')
      throw startup.signal.reason
    }
    backend = connection
    backendToken = connection.token
    backendOrigin = connection.origin
    return backendOrigin
  } finally {
    if (backendStartup === startup) backendStartup = undefined
  }
}

async function stopBackend(reason = 'desktop-quit') {
  backendStartup?.abort()
  const connection = backend
  backend = undefined
  backendOrigin = ''
  backendToken = ''
  await connection?.detach(reason)
  if (reason === 'update') await connection?.shutdown()
}

async function recover(error) {
  if (quitting) return
  window?.hide()
  const result = await dialog.showMessageBox({
    type: 'error', title: 'SlimeBot', message: label('桌面服务已停止', 'Desktop service stopped'),
    detail: backendFailureDetail(error, label),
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

let checkedStartupFolders = false
async function checkStartupFolders() {
  if (checkedStartupFolders || process.platform !== 'darwin' || !backendOrigin || !backendToken) return
  checkedStartupFolders = true
  const response = await fetch(new URL('/api/desktop/folder-access', backendOrigin), {
    method: 'POST', headers: { Authorization: `Bearer ${backendToken}` }, redirect: 'error',
  })
  if (!response.ok) throw new Error(`Folder access check failed (HTTP ${response.status})`)
  const blocked = await response.json()
  if (!blocked.length || quitting || !window || window.isDestroyed()) return
  const names = { Desktop: '桌面', Documents: '文稿', Downloads: '下载' }
  const folders = blocked.map(name => chinese ? names[name] || name : name).join(chinese ? '、' : ', ')
  const { response: choice } = await dialog.showMessageBox(window, {
    type: 'warning',
    message: label(`无法访问${folders}`, `Cannot access ${folders}`),
    detail: label('消息平台任务可能无法读取这些目录。请在系统设置的“文件与文件夹”中允许访问。', 'Messaging tasks may fail to read these folders. Allow access in System Settings under Files and Folders.'),
    buttons: [label('打开系统设置', 'Open System Settings'), label('稍后', 'Later')],
    cancelId: 1,
  })
  if (choice === 0) await shell.openExternal('x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders')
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
    void checkStartupFolders().catch(error => console.warn('Startup folder access check failed', error))
  })
  hostWindow.on('focus', () => {
    unreadNotifications = 0
    if (process.platform === 'darwin') app.dock?.setBadge('')
    else hostWindow.flashFrame(false)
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
  // Chat visuals are self-contained srcdoc frames. Keep their navigations off the network.
  window.webContents.on('will-frame-navigate', (event) => {
    if (!event.isMainFrame && event.url !== 'about:srcdoc' && event.url !== 'about:blank') {
      event.preventDefault()
    }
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
      await stopBackend('renderer-failed')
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
  // This runs on every focus. macOS PATH entries may point into protected folders.
  if (hasVSCodeProtocolHandler()) return true
  if (process.platform !== 'darwin') return Boolean(findVSCodeExecutable())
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
      detail: label('桌面将断开与本地服务的连接。其他客户端可以继续使用。', 'Desktop will disconnect from the local host. Other clients can keep using it.'),
      buttons: [label('取消', 'Cancel'), label('退出', 'Quit')],
      defaultId: 1, cancelId: 0,
    })
    if (result.response !== 1) {
      quitPending = false
      return
    }
  }
  await finishQuit()
}

async function finishQuit() {
  if (quitting) return
  quitting = true
  sendAppLifecycle('desktop:app-closing')
  await stopBackend()
  browserBridge?.close()
  speech?.close()
  await devServer?.close()
  app.quit()
}

function sendAppLifecycle(channel, ...args) {
  const contents = window?.webContents
  if (contents && !contents.isDestroyed()) contents.send(channel, ...args)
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
  ipcMain.handle('desktop:open-file', async (event, value) => {
    verifySender(event)
    const error = await shell.openPath(await checkedFile(value))
    if (error) throw new Error(error)
  })
  ipcMain.handle('desktop:reveal-file', async (event, value) => {
    verifySender(event)
    shell.showItemInFolder(await checkedFile(value))
  })
  ipcMain.handle('desktop:notify', (event, payload) => {
    verifySender(event)
    const target = window
    if (!target || (target.isFocused() && target.isVisible() && !target.isMinimized())) return false

    if (process.platform === 'darwin') {
      unreadNotifications++
      app.dock?.setBadge(String(unreadNotifications))
      app.dock?.bounce('informational')
    } else {
      target.flashFrame(true)
    }
    if (!Notification.isSupported()) return false
    const body = typeof payload === 'string' ? payload : payload?.body
    const title = typeof payload?.title === 'string' && payload.title.trim() ? payload.title : 'SlimeBot'
    const sessionId = typeof payload?.sessionId === 'string' ? payload.sessionId : ''
    const kind = payload?.kind === 'approval' ? 'approval' : 'completion'
    const notification = new Notification({ title: title.slice(0, 160), body: String(body ?? '').slice(0, 240), silent: true })
    notification.on('click', () => {
      showWindow()
      if (sessionId) sendAppLifecycle('desktop:focus-session', { sessionId, kind })
    })
    notification.show()
    return true
  })
  ipcMain.handle('desktop:choose-working-directory', async (event, currentPath) => {
    verifySender(event)
    const options = { properties: ['openDirectory'] }
    if (typeof currentPath === 'string' && path.isAbsolute(currentPath) && !currentPath.includes('\0')) options.defaultPath = currentPath
    const result = await dialog.showOpenDialog(window, options)
    return result.canceled ? '' : result.filePaths[0] || ''
  })
  ipcMain.handle('desktop:workspace-permission-settings', event => {
    verifySender(event)
    if (process.platform === 'darwin') {
      return shell.openExternal('x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders')
    }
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
    else return requestQuit(true)
  })
  ipcMain.handle('desktop:write-clipboard', (event, text) => {
    verifySender(event)
    clipboard.writeText(String(text ?? ''))
  })
  ipcMain.handle('desktop:paste', event => {
    verifySender(event)
    if (event.sender.focusedFrame !== event.senderFrame) throw new Error('Main frame is not focused')
    event.sender.paste()
  })
  const webSession = session.defaultSession
  webSession.setPermissionRequestHandler((contents, permission, callback, details) => {
    const trusted = Boolean(
      window && !window.isDestroyed() && contents === window.webContents && rendererOrigin &&
      details?.isMainFrame &&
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
  const rendererSubframe = (details) => window && !window.isDestroyed() &&
    details.webContentsId === window.webContents.id &&
    (details.resourceType === 'subFrame' || details.initiatorOrigin === 'null' || details.frame?.parent)

  webSession.webRequest.onBeforeRequest((details, callback) => {
    callback({ cancel: /^(?:https?|wss?):/i.test(details.url) && Boolean(rendererSubframe(details)) })
  })
  webSession.webRequest.onBeforeSendHeaders((details, callback) => {
    const contents = window && !window.isDestroyed() ? window.webContents : undefined
    if (backendOrigin && backendToken && contents && details.webContentsId === contents.id &&
      !rendererSubframe(details) &&
      ((rendererOrigin === backendOrigin && details.url.startsWith(`${backendOrigin}/`)) ||
       details.url.startsWith(`${rendererOrigin}/api/`) || details.url.startsWith(rendererOrigin.replace('http:', 'ws:') + '/ws/'))) {
      // The main process uses its own HTTP client for leases, bridge registration and shutdown.
      let requestPath = new URL(details.url).pathname
      try { requestPath = decodeURIComponent(requestPath) } catch {}
      if (!requestPath.startsWith('/api/host/') && requestPath !== '/api/desktop/browser-bridge') {
        details.requestHeaders.Authorization = `Bearer ${backendToken}`
      }
    }
    callback({ requestHeaders: details.requestHeaders })
  })
}

function canUseNativeAutoUpdater() {
  return app.isPackaged !== false && ((process.platform === 'win32' && autoUpdateBuild) ||
    (process.platform === 'darwin' && signedBuild))
}

function canUseMacSelfUpdater() {
  return app.isPackaged !== false && process.platform === 'darwin' && autoUpdateBuild && !signedBuild
}

function manualUpdateHint() {
  if (app.isPackaged === false) {
    return label(
      '开发模式不支持应用内更新，请从 Release 页面下载安装包',
      'In-app updates are unavailable in development mode; download the installer from Releases',
    )
  }
  return label(
    '当前平台暂不支持应用内自动更新，请从 Release 页面下载安装包',
    'In-app updates are unavailable on this platform; download the installer from Releases',
  )
}

function decodeHtmlEntities(value) {
  return value
    .replace(/&nbsp;/gi, ' ')
    .replace(/&quot;/gi, '"')
    .replace(/&#(?:39|x27);/gi, "'")
    .replace(/&lt;/gi, '<')
    .replace(/&gt;/gi, '>')
    .replace(/&amp;/gi, '&')
}

function formatUpdaterReleaseNotes(raw) {
  const text = Array.isArray(raw)
    ? raw.map(item => (typeof item?.note === 'string' ? item.note : '')).filter(Boolean).join('\n\n')
    : typeof raw === 'string' ? raw : ''
  const trimmed = text.trim()
  if (!trimmed) return ''
  if (!/<[a-z!/][^>]*>/i.test(trimmed)) return trimmed
  const markdown = trimmed
    .replace(/<hr\b[^>]*\/?>/gi, '\n\n------\n\n')
    .replace(/<h([1-6])\b[^>]*>([\s\S]*?)<\/h\1>/gi, (_, _level, body) => `\n\n## ${body.trim()}\n\n`)
    .replace(/<li\b[^>]*>/gi, '\n- ')
    .replace(/<\/li>/gi, '')
    .replace(/<br\s*\/?>/gi, '\n')
    .replace(/<\/(?:p|ul|ol|div)>/gi, '\n\n')
    .replace(/<(?:strong|b)\b[^>]*>/gi, '**')
    .replace(/<\/(?:strong|b)>/gi, '**')
    .replace(/<code\b[^>]*>/gi, '`')
    .replace(/<\/code>/gi, '`')
    .replace(/<[^>]+>/g, '')
  return decodeHtmlEntities(markdown)
    .replace(/\r\n/g, '\n')
    .replace(/[ \t]+\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

async function getCachedPreviewRelease(force = false) {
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
  return cache.release
}

async function resolveAutoUpdateReleaseNotes(latest, updaterNotes) {
  try {
    const release = await getCachedPreviewRelease(false)
    if (String(release?.tag_name || '').trim() === latest && typeof release?.body === 'string' && release.body.trim()) {
      return release.body.trim()
    }
  } catch {}
  return formatUpdaterReleaseNotes(updaterNotes)
}

function reportDownloadProgress(progress) {
  setJob({ phase: 'downloading', downloadedBytes: progress.transferred, totalBytes: progress.total, progressPercent: Math.trunc(progress.percent) })
}

function registerNativeUpdateEvents(restoreInstall) {
  autoUpdater.autoDownload = false
  autoUpdater.autoInstallOnAppQuit = false
  autoUpdater.autoRunAppAfterInstall = true
  autoUpdater.on('update-available', info => {
    updateInfo = info
    updateAvailable = true
    updateError = ''
  })
  autoUpdater.on('update-not-available', info => {
    updateInfo = info
    updateAvailable = false
    updateError = ''
  })
  autoUpdater.on('download-progress', reportDownloadProgress)
  autoUpdater.on('update-downloaded', () => setJob({ phase: 'ready', progressPercent: 100 }))
  autoUpdater.on('error', error => {
    if (quitting && job.phase === 'installing') {
      void restoreInstall(error)
      return
    }
    // Checks also emit error. Only the download promise can fail the download job.
    updateError = error?.message || String(error)
  })
}

async function restoreAfterUpdate(error) {
  quitting = false
  try {
    const previousOrigin = rendererOrigin
    const origin = await startRenderer()
    if (window && origin !== previousOrigin) await window.loadURL(origin)
    if (!window) makeWindow(origin)
  } catch (reconnectError) {
    void recover(reconnectError)
  }
  setJob({ phase: 'ready', error: error?.message || String(error) })
  sendAppLifecycle('desktop:app-closing-cancelled', job.error)
}

function registerUpdates() {
  const native = canUseNativeAutoUpdater()
  let restoring
  function restoreInstall(error) {
    restoring ??= restoreAfterUpdate(error).finally(() => { restoring = undefined })
    return restoring
  }
  if (native) registerNativeUpdateEvents(restoreInstall)
  const macUpdater = canUseMacSelfUpdater() ? createMacUpdater({
    currentVersion: app.getVersion(), execPath: process.execPath, tempDir: app.getPath('temp'), label,
    releaseNotes: latest => resolveAutoUpdateReleaseNotes(latest),
  }) : null
  let macCheck
  let macCheckPending
  let stagedMacUpdate
  let confirming = false

  ipcMain.handle('desktop:update-check', async (event, force = false) => {
    verifySender(event)
    if (macUpdater) {
      macCheckPending ??= macUpdater.check().then(result => { macCheck = result; return result })
        .finally(() => { macCheckPending = undefined })
      return macCheckPending
    }
    if (!native) return checkPreviewUpdate(force === true)
    updateError = ''
    const result = await autoUpdater.checkForUpdates()
    const info = result?.updateInfo || updateInfo
    const latest = info?.version ? `v${info.version}` : `v${app.getVersion()}`
    const releaseNotes = updateAvailable ? await resolveAutoUpdateReleaseNotes(latest, info?.releaseNotes) : ''
    return {
      current: `v${app.getVersion()}`, latest, updateAvailable,
      canApply: updateAvailable, reason: updateError,
      releaseName: latest,
      releaseNotes,
      releaseUrl: `https://github.com/natsuz0ra/SlimeBot/releases/tag/${latest}`,
      publishedAt: info?.releaseDate || '', assetName: '', manualHint: '',
    }
  })
  ipcMain.handle('desktop:update-job', event => { verifyRendererSender(event); return job })
  ipcMain.handle('desktop:update-apply', async (event, installTarget) => {
    verifyRendererSender(event)
    if (!native && !macUpdater) throw new Error(manualUpdateHint())
    if (confirming || restoring || quitting || quitPending || job.phase === 'installing') return job
    if (job.phase === 'ready') {
      if (typeof installTarget !== 'string' || installTarget !== job.target) return job
      confirming = true
      setJob({ phase: 'installing', error: '' })
      quitting = true
      try {
        sendAppLifecycle('desktop:app-closing')
        await stopBackend('update')
        browserHost?.dispose()
        browserBridge?.close()
        browserBridge = undefined
        await speech?.close()
        if (macUpdater) {
          await installAndRestart({ ...stagedMacUpdate, pid: process.pid }, { label })
          setTimeout(() => app.exit(0), 100)
        } else {
          autoUpdater.quitAndInstall(false, true)
          await restoring
        }
      } catch (error) {
        await restoreInstall(error)
      } finally {
        confirming = false
      }
      return job
    }
    if (installTarget !== undefined) return job
    if (updateDownload) return job
    if (macCheckPending) throw new Error(label('请等待更新检查完成', 'Wait for the update check to finish'))
    const target = macUpdater ? (macCheck?.canApply && macCheck.latest) : (updateAvailable && updateInfo?.version && `v${updateInfo.version}`)
    if (!target) throw new Error(macCheck?.reason || label('没有可安装的更新', 'No update is available'))
    updateError = ''
    setJob({ phase: 'downloading', target, downloadedBytes: 0, totalBytes: 0, progressPercent: 0, error: '' })
    const downloading = macUpdater
      ? macUpdater.download(reportDownloadProgress).then(staged => {
        stagedMacUpdate = staged
        setJob({ phase: 'ready', progressPercent: 100 })
      })
      : Promise.resolve().then(() => autoUpdater.downloadUpdate())
    updateDownload = downloading
      .catch(error => {
        const message = error?.message || String(error)
        updateError = message
        setJob({ phase: 'failed', error: message })
      })
      .finally(() => { updateDownload = null })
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
  const release = await getCachedPreviewRelease(force)
  const latest = String(release.tag_name || '')
  const current = `v${app.getVersion()}`
  const versionParts = value => /^v?(\d+)\.(\d+)\.(\d+)$/.exec(value)?.slice(1).map(Number)
  const left = versionParts(latest)
  const right = versionParts(current)
  const hasUpdate = Boolean(left && right && left.some((part, index) => part > right[index] && left.slice(0, index).every((value, i) => value === right[i])))
  const reason = manualUpdateHint()
  return {
    current, latest, updateAvailable: hasUpdate, canApply: false,
    reason: hasUpdate ? reason : '', releaseName: release.name || latest,
    releaseNotes: hasUpdate ? release.body || '' : '', releaseUrl: release.html_url || '',
    publishedAt: release.published_at || '', assetName: '', manualHint: hasUpdate ? reason : '',
  }
}

function macCLIOptions() {
  return { platform: process.platform, execPath: process.execPath, resourcesPath: process.resourcesPath, homeDir: app.getPath('home') }
}

let macLoginPath
let macCLIStartupPromise = Promise.resolve()
async function macCLIOptionsWithLoginPath() {
  const options = macCLIOptions()
  if (options.platform === 'darwin') {
    // Capture the shell PATH before the first operation changes a profile in this app session.
    macLoginPath ??= readMacLoginPath()
    options.loginPath = await macLoginPath
  }
  return options
}

function registerMacCLI() {
  for (const [action, manage] of Object.entries({ status: inspectMacCLI, install: installMacCLI, uninstall: uninstallMacCLI })) {
    ipcMain.handle(`desktop:cli-${action}`, async event => {
      verifySender(event)
      await macCLIStartupPromise
      const options = await macCLIOptionsWithLoginPath()
      try {
        return manage(options)
      } finally {
        if (action === 'uninstall') {
          macLoginPath = undefined
          try { writePreferences({ macCliAutoInstallAttempted: true }) } catch {}
        }
      }
    })
  }
}

async function installMacCLIInPath() {
  let type = 'error'
  let message = label('安装命令行工具失败', 'Failed to install CLI')
  let detail
  try {
    const cli = installMacCLI(await macCLIOptionsWithLoginPath())
    if (!cli.supported) {
      message = label('未找到 slimebot 命令行程序', 'slimebot CLI binary was not found')
      detail = cli.binaryPath
    } else if (cli.status === 'relocate_required') {
      type = 'warning'
      message = label('请先移动 SlimeBot.app', 'Move SlimeBot.app first')
      detail = label('请将 SlimeBot.app 移到“应用程序”文件夹，重新打开后再安装命令行工具。', 'Move SlimeBot.app to Applications, then reopen it to install the CLI.')
    } else if (cli.status === 'conflict') {
      message = label('已有其他 slimebot 命令', 'Another slimebot command already exists')
      detail = label(`请检查 ${cli.conflictPath} 处的文件或链接，然后重试。`, `Check the file or link at ${cli.conflictPath}, then try again.`)
    } else if (cli.status === 'installed') {
      type = 'info'
      message = label('slimebot 命令行工具已安装', 'slimebot CLI installed')
      const dir = path.dirname(cli.linkPath)
      const hint = cli.needsShellReload
        ? label(`请重新打开终端，或重新加载 ${cli.profilePath}。`, `Open a new terminal or reload ${cli.profilePath}.`)
        : cli.inPath ? label('现在可以在终端运行 slimebot。', 'You can now run slimebot in your terminal.')
          : label(`请将 ${dir} 加入 shell PATH。`, `Add ${dir} to your shell PATH.`)
      detail = `${cli.linkPath}\n\n${hint}`
    } else {
      detail = cli.linkPath
    }
  } catch (error) {
    detail = error?.message || String(error)
  }
  void dialog.showMessageBox({ type, title: 'SlimeBot', message, detail })
}

function verifyRendererSender(event) {
  if (!window || !rendererOrigin || event.sender !== window.webContents || event.senderFrame !== window.webContents.mainFrame ||
    !event.senderFrame.url.startsWith(`${rendererOrigin}/`)) {
    throw new Error('Untrusted desktop request')
  }
}

function verifySender(event) {
  verifyRendererSender(event)
  if (!backendOrigin) throw new Error('Local service is unavailable')
}

if (!app.requestSingleInstanceLock()) {
  app.quit()
} else {
  if (process.platform === 'darwin' && app.isPackaged) {
    // The bundled CLI updater sends SIGTERM to the installed app before replacing it.
    process.on('SIGTERM', () => { void finishQuit().catch(error => console.error(error)) })
  }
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
    if (process.platform === 'win32') {
      app.setAppUserModelId(app.isPackaged ? 'com.natsuzora.slimebot.desktop' : 'com.natsuzora.slimebot.desktop.dev')
    }
    registerSecurity()
    registerPanelWidths()
    registerMacCLI()
    if (process.platform === 'darwin' && app.isPackaged) {
      macCLIStartupPromise = macCLIOptionsWithLoginPath()
        .then(options => {
          const result = runMacCLIStartup(options, { readPreferences, writePreferences })
          if (result?.action === 'failed' && result.error) {
            console.warn('First-launch macOS CLI auto-install failed:', result.error)
          }
        })
        .catch(() => {})
    }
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
