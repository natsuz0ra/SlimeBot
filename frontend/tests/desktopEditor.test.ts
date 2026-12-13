import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const mainSource = readFileSync(new URL('../../desktop/main.cjs', import.meta.url), 'utf8')
const preloadSource = readFileSync(new URL('../../desktop/preload.cjs', import.meta.url), 'utf8')

function functionSource(name: string) {
  const source = mainSource.match(new RegExp(`(?:async )?function ${name}\\([^)]*\\) \\{[\\s\\S]*?\\r?\\n\\}`))?.[0]
  assert.ok(source, `main.cjs should define ${name}`)
  return source
}

type EditorOptions = {
  protocolHandler?: string
  spawnEvent?: 'spawn' | 'error'
  platform?: 'win32' | 'darwin' | 'linux'
}

type EditorSpawnOptions = {
  cwd: string
  detached: boolean
  stdio: string
  env: Record<string, string | undefined>
  windowsHide?: boolean
}

function editorContext(t: test.TestContext, installedPath?: string, options: EditorOptions = {}) {
  const executable = 'C:\\Users\\Test\\AppData\\Local\\Programs\\Microsoft VS Code\\Code.exe'
  const env: Record<string, string> = {
    LOCALAPPDATA: 'C:\\Users\\Test\\AppData\\Local',
    PATH: '',
    USERPROFILE: 'C:\\Users\\Test',
    ELECTRON_RUN_AS_NODE: '1',
    electron_no_attach_console: '1',
    VSCODE_IPC_HOOK_CLI: '\\\\.\\pipe\\vscode-host',
    NODE_OPTIONS: '--require=host-hook.cjs',
    node_options: '--inspect',
  }
  const existsSync = t.mock.fn((candidate: string) => candidate === installedPath || candidate === executable && installedPath === 'standard')
  const unref = t.mock.fn(() => {})
  const spawn = t.mock.fn((_command: string, _args: string[], _options: EditorSpawnOptions) => {
    const child = new EventEmitter() as EventEmitter & { unref: () => void }
    child.unref = unref
    queueMicrotask(() => {
      if (options.spawnEvent === 'error') child.emit('error', new Error('spawn failed'))
      else child.emit('spawn')
    })
    return child
  })
  const getApplicationNameForProtocol = t.mock.fn((_protocol: string) => options.protocolHandler || '')
  const openExternal = t.mock.fn(async (_url: string): Promise<void> => {
    throw new Error('No VS Code protocol handler')
  })
  const platform = options.platform || 'win32'
  const context = {
    path: platform === 'win32' ? path.win32 : path.posix,
    process: { platform, env },
    app: { getApplicationNameForProtocol },
    shell: { openExternal },
    existsSync,
    spawn,
    label: (zh: string) => zh,
  }
  runInNewContext([
    functionSource('findExecutableOnPath'),
    functionSource('findVSCodeExecutable'),
    functionSource('sanitizedEditorEnvironment'),
    functionSource('hasVSCodeProtocolHandler'),
    functionSource('hasVSCode'),
    functionSource('vsCodeExternalUrl'),
    functionSource('launchEditor'),
    functionSource('openInEditor'),
    functionSource('openFileInEditor'),
  ].join('\n'), context, { filename: 'main.cjs' })
  return { context, executable, existsSync, spawn, unref, openExternal, getApplicationNameForProtocol }
}

test('desktop detects VS Code and launches a visible detached window with a clean environment', async t => {
  const { context, executable, spawn, unref, openExternal } = editorContext(t, 'standard')
  assert.equal(runInNewContext('hasVSCode()', context), true)
  await runInNewContext('openInEditor("C:\\\\work\\\\project")', context)
  assert.equal(spawn.mock.calls.length, 1)
  const call = spawn.mock.calls[0]
  assert.ok(call)
  assert.equal(call.arguments[0], executable)
  assert.deepEqual([...call.arguments[1]], ['--new-window', 'C:\\work\\project'])
  const spawnOptions = call.arguments[2]
  assert.equal(spawnOptions.cwd, 'C:\\work\\project')
  assert.equal(spawnOptions.detached, true)
  assert.equal(spawnOptions.stdio, 'ignore')
  assert.equal('windowsHide' in spawnOptions, false)
  assert.equal(spawnOptions.env.ELECTRON_RUN_AS_NODE, undefined)
  assert.equal(spawnOptions.env.electron_no_attach_console, undefined)
  assert.equal(spawnOptions.env.VSCODE_IPC_HOOK_CLI, undefined)
  assert.equal(spawnOptions.env.NODE_OPTIONS, undefined)
  assert.equal(spawnOptions.env.node_options, undefined)
  assert.equal(spawnOptions.env.PATH, '')
  assert.equal(spawnOptions.env.USERPROFILE, 'C:\\Users\\Test')
  assert.equal(unref.mock.calls.length, 1)
  assert.equal(openExternal.mock.calls.length, 0)
})

test('desktop derives Code.exe from a PATH launcher and disables an unavailable editor', async t => {
  const launcher = 'C:\\Tools\\VSCode\\bin\\code.cmd'
  const executable = 'C:\\Tools\\VSCode\\Code.exe'
  const { context } = editorContext(t, launcher)
  context.process.env.PATH = 'C:\\Tools\\VSCode\\bin'
  context.existsSync.mock.mockImplementation((candidate: string) => candidate === launcher || candidate === executable)
  assert.equal(runInNewContext('findVSCodeExecutable()', context), executable)

  const missing = editorContext(t)
  assert.equal(runInNewContext('hasVSCode()', missing.context), false)
  await assert.rejects(runInNewContext('openInEditor("C:\\\\work")', missing.context), /VS Code/)
  assert.equal(missing.spawn.mock.calls.length, 0)
  assert.equal(missing.openExternal.mock.calls.length, 1)
})

test('desktop detects a protocol-handler-only installation and rejects an empty system', t => {
  const protocolOnly = editorContext(t, undefined, { protocolHandler: 'Visual Studio Code' })
  assert.equal(runInNewContext('hasVSCode()', protocolOnly.context), true)
  assert.equal(protocolOnly.getApplicationNameForProtocol.mock.calls.length, 1)
  assert.equal(protocolOnly.getApplicationNameForProtocol.mock.calls[0]?.arguments[0], 'vscode://')

  const missing = editorContext(t)
  assert.equal(runInNewContext('hasVSCode()', missing.context), false)
})

test('desktop falls back to a vscode file URL when spawning fails', async t => {
  const { context, spawn, openExternal } = editorContext(t, 'standard', { spawnEvent: 'error' })
  openExternal.mock.mockImplementation(async () => {})
  await runInNewContext('openInEditor("C:\\\\work\\\\my project#1")', context)
  assert.equal(spawn.mock.calls.length, 1)
  assert.equal(openExternal.mock.calls.length, 1)
  assert.equal(openExternal.mock.calls[0]?.arguments[0], 'vscode://file/C:/work/my%20project%231/')
})

test('desktop reports a VS Code launch error when spawning and protocol fallback both fail', async t => {
  const { context, spawn, openExternal } = editorContext(t, 'standard', { spawnEvent: 'error' })
  await assert.rejects(runInNewContext('openInEditor("C:\\\\work")', context), /VS Code/)
  assert.equal(spawn.mock.calls.length, 1)
  assert.equal(openExternal.mock.calls.length, 1)
})

test('macOS editor discovery on focus does not probe arbitrary PATH entries', t => {
  const { context, existsSync } = editorContext(t, undefined, { platform: 'darwin' })
  context.process.env.PATH = '/Users/test/Downloads/bin:/Volumes/external/bin'
  assert.equal(runInNewContext('hasVSCode()', context), false)
  assert.deepEqual(existsSync.mock.calls.map(call => call.arguments[0]), ['/Applications/Visual Studio Code.app'])
})

test('desktop opens a new VS Code window through the macOS bundle', async t => {
  const { context, spawn } = editorContext(t, '/Applications/Visual Studio Code.app', { platform: 'darwin' })
  assert.equal(runInNewContext('hasVSCode()', context), true)
  await runInNewContext('openInEditor("/work/project")', context)
  const call = spawn.mock.calls[0]
  assert.ok(call)
  assert.equal(call.arguments[0], '/usr/bin/open')
  assert.deepEqual([...call.arguments[1]], ['-b', 'com.microsoft.VSCode', '--args', '--new-window', '/work/project'])
  assert.equal(call.arguments[2].detached, true)
  assert.equal('windowsHide' in call.arguments[2], false)
})

test('desktop exposes editor availability to the renderer', () => {
  assert.match(mainSource, /ipcMain\.handle\('desktop:editor-available'/)
  assert.match(preloadSource, /isEditorAvailable:\s*\(\)\s*=>\s*ipcRenderer\.invoke\('desktop:editor-available'\)/)
})

test('desktop opens a file in VS Code at the requested line with a clean environment', async t => {
  const { context, executable, spawn, unref, openExternal } = editorContext(t, 'standard')
  await runInNewContext('openFileInEditor("C:\\\\work\\\\project\\\\a.md", 12)', context)
  const call = spawn.mock.calls[0]
  assert.ok(call)
  assert.equal(call.arguments[0], executable)
  assert.deepEqual([...call.arguments[1]], ['--goto', 'C:\\work\\project\\a.md:12'])
  assert.equal(call.arguments[2].cwd, 'C:\\work\\project')
  assert.equal(call.arguments[2].detached, true)
  assert.equal(call.arguments[2].stdio, 'ignore')
  assert.equal('windowsHide' in call.arguments[2], false)
  assert.equal(call.arguments[2].env.ELECTRON_RUN_AS_NODE, undefined)
  assert.equal(call.arguments[2].env.VSCODE_IPC_HOOK_CLI, undefined)
  assert.equal(call.arguments[2].env.NODE_OPTIONS, undefined)
  assert.equal(call.arguments[2].env.USERPROFILE, 'C:\\Users\\Test')
  assert.equal(unref.mock.calls.length, 1)
  assert.equal(openExternal.mock.calls.length, 0)

  const withoutLine = editorContext(t, 'standard')
  await runInNewContext('openFileInEditor("C:\\\\work\\\\project\\\\a.md")', withoutLine.context)
  assert.deepEqual([...withoutLine.spawn.mock.calls[0]!.arguments[1]], ['--goto', 'C:\\work\\project\\a.md'])
})

test('desktop file launch falls back to a line-specific VS Code URL without a trailing slash', async t => {
  const { context, spawn, openExternal } = editorContext(t, 'standard', { spawnEvent: 'error' })
  openExternal.mock.mockImplementation(async () => {})
  await runInNewContext('openFileInEditor("C:\\\\work\\\\my project\\\\a #1.md", 12)', context)
  assert.equal(spawn.mock.calls.length, 1)
  assert.equal(openExternal.mock.calls[0]?.arguments[0], 'vscode://file/C:/work/my%20project/a%20%231.md:12')
})

test('desktop opens a file through the macOS VS Code bundle with goto arguments', async t => {
  const { context, spawn } = editorContext(t, '/Applications/Visual Studio Code.app', { platform: 'darwin' })
  await runInNewContext('openFileInEditor("/work/project/a.md", 7)', context)
  const call = spawn.mock.calls[0]
  assert.ok(call)
  assert.equal(call.arguments[0], '/usr/bin/open')
  assert.deepEqual([...call.arguments[1]], ['-b', 'com.microsoft.VSCode', '--args', '--goto', '/work/project/a.md:7'])
  assert.equal(call.arguments[2].cwd, '/work/project')
  assert.equal('windowsHide' in call.arguments[2], false)
})

test('desktop validates file editor and reveal IPC and exposes both preload methods', () => {
  assert.match(mainSource, /async function checkedFile\(value\)/)
  assert.match(mainSource, /path\.isAbsolute\(value\)/)
  assert.match(mainSource, /\(await stat\(filePath\)\)\.isFile\(\)/)
  assert.match(mainSource, /ipcMain\.handle\('desktop:open-file-in-editor'/)
  assert.match(mainSource, /ipcMain\.handle\('desktop:reveal-file'/)
  assert.match(mainSource, /shell\.showItemInFolder\(await checkedFile\(value\)\)/)
  assert.match(mainSource, /Number\.isInteger\(line\).*line <= 0/)
  assert.match(preloadSource, /openFileInEditor:\s*\(filePath, line\)\s*=>\s*ipcRenderer\.invoke\('desktop:open-file-in-editor', filePath, line\)/)
  assert.match(preloadSource, /revealFile:\s*filePath\s*=>\s*ipcRenderer\.invoke\('desktop:reveal-file', filePath\)/)
})
