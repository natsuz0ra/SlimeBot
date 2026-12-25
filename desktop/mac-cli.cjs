const fs = require('node:fs')
const os = require('node:os')
const { posix: path } = require('node:path')
const { randomUUID } = require('node:crypto')
const { execFile } = require('node:child_process')
const { promisify } = require('node:util')
const { resolveMacAppBundle } = require('./mac-updater.cjs')

const startMarker = '# >>> SlimeBot CLI >>>'
const endMarker = '# <<< SlimeBot CLI <<<'
const pathExport = 'export PATH="$HOME/.local/bin:$PATH"'
const managedBlock = /^# >>> SlimeBot CLI >>>\r?\n[\s\S]*?^# <<< SlimeBot CLI <<<(?:\r?\n|$)/gm

function missing(error) {
  return error.code === 'ENOENT' || error.code === 'ENOTDIR'
}

function inspectLink(state, dir) {
  const linkPath = path.join(dir, 'slimebot')
  try {
    if (!state.fs.lstatSync(linkPath).isSymbolicLink()) return { dir, linkPath, owned: false }
    const resolvedTarget = path.resolve(dir, state.fs.readlinkSync(linkPath))
    const owned = resolvedTarget === state.binaryPath || resolvedTarget.endsWith('/SlimeBot.app/Contents/Resources/bin/slimebot')
    return { dir, linkPath, resolvedTarget, owned }
  } catch (error) {
    if (!missing(error)) throw error
    return null
  }
}

function writableDirectory(state, dir) {
  try {
    if (!state.fs.statSync(dir).isDirectory()) return false
    state.fs.accessSync(dir, fs.constants.W_OK | fs.constants.X_OK)
    return true
  } catch {
    return false
  }
}

function canInstallIn(state, dir) {
  if (writableDirectory(state, dir)) return true
  if (dir === '/opt/homebrew/bin') return false
  try {
    state.fs.lstatSync(dir)
    return false
  } catch (error) {
    return missing(error) && (dir === state.localBin || writableDirectory(state, path.dirname(dir)))
  }
}

function readProfile(state, file) {
  try {
    if (!state.fs.statSync(file).isFile()) throw new Error(`Invalid shell profile: ${file}`)
    return state.fs.readFileSync(file, 'utf8')
  } catch (error) {
    if (!missing(error)) throw error
    return ''
  }
}

function hasManagedBlock(contents) {
  return contents.replace(managedBlock, '') !== contents
}

async function readMacLoginPath({ env = process.env, run = promisify(execFile) } = {}) {
  const shellName = path.basename(env.SHELL || '')
  const shell = shellName === 'bash' || shellName === 'zsh' ? env.SHELL : '/bin/zsh'
  try {
    const { stdout } = await run(shell, ['-ilc', 'builtin printf "\\0%s\\0" "$PATH"'], {
      env, cwd: os.tmpdir(), timeout: 1500, maxBuffer: 64 * 1024,
    })
    return /\0([^\0]+)\0/.exec(stdout)?.[1] || ''
  } catch {
    return ''
  }
}

function getState({
  platform = process.platform, execPath = process.execPath, resourcesPath = process.resourcesPath,
  homeDir = os.homedir(), env = process.env, loginPath = '', filesystem = fs,
} = {}) {
  const executableBundle = resolveMacAppBundle(execPath, undefined, filesystem)
  const bundle = executableBundle.appPath ? executableBundle : resolveMacAppBundle(resourcesPath, undefined, filesystem)
  const resources = bundle.appPath ? path.join(bundle.appPath, 'Contents/Resources') : resourcesPath
  const binaryPath = resources ? path.join(resources, 'bin/slimebot') : ''
  const localBin = path.join(homeDir, '.local/bin')
  return {
    fs: filesystem, binaryPath, localBin, dirs: ['/opt/homebrew/bin', '/usr/local/bin', localBin],
    profiles: ['.zshrc', '.bash_profile', '.bashrc'].map(name => path.join(homeDir, name)),
    bash: path.basename(env.SHELL || '') === 'bash',
    pathDirs: new Set([env.PATH, loginPath].filter(Boolean).flatMap(value => value.split(':'))
      .filter(dir => path.isAbsolute(dir)).map(dir => path.resolve(dir))),
    supported: platform === 'darwin' && Boolean(binaryPath) && filesystem.existsSync(binaryPath),
    relocate: bundle.relocateRequired,
  }
}

function getStatus(state) {
  const [zshrc, bashProfile, bashrc] = state.profiles
  const profilePath = state.bash
    ? (state.supported && hasManagedBlock(readProfile(state, bashrc)) ? bashrc : bashProfile)
    : zshrc
  const result = {
    supported: state.supported, status: 'not_installed', binaryPath: state.binaryPath,
    linkPath: '', resolvedTarget: '', inPath: false, profileUpdated: false,
    profilePath, needsShellReload: false, conflictPath: '',
  }
  if (!state.supported) return result
  const links = state.dirs.map(dir => inspectLink(state, dir))
  const owned = links.filter(link => link?.owned)
  const installed = owned.find(link => link.resolvedTarget === state.binaryPath)
  const linksByDir = new Map(owned.map(link => [link.dir, link]))
  const activeDir = [...state.pathDirs].find(dir => linksByDir.has(dir))
  const link = linksByDir.get(activeDir) || installed || owned[0]
  const conflict = links.find(Boolean)
  const profileUpdated = hasManagedBlock(readProfile(state, profilePath))
  const status = state.relocate ? 'relocate_required'
    : link ? (link.resolvedTarget === state.binaryPath ? 'installed' : 'stale')
    : conflict && !state.dirs.some((dir, i) => !links[i] && canInstallIn(state, dir)) ? 'conflict' : 'not_installed'
  const detected = link || (status === 'conflict' ? conflict : null)
  const inPath = state.pathDirs.has(detected?.dir)
  return {
    ...result, status, linkPath: detected?.linkPath || '', resolvedTarget: detected?.resolvedTarget || '',
    inPath, profileUpdated,
    needsShellReload: status === 'installed' && link.dir === state.localBin && profileUpdated && !inPath,
    conflictPath: status === 'conflict' ? conflict.linkPath : '',
  }
}

function replaceLink(state, dir) {
  const link = inspectLink(state, dir)
  const linkPath = path.join(dir, 'slimebot')
  if (!link) {
    state.fs.symlinkSync(state.binaryPath, linkPath)
    return
  }
  if (!link.owned || link.resolvedTarget === state.binaryPath) return
  const temporary = path.join(dir, `.slimebot-${randomUUID()}`)
  state.fs.symlinkSync(state.binaryPath, temporary)
  try {
    if (inspectLink(state, dir)?.owned) state.fs.renameSync(temporary, linkPath)
  } finally {
    try { state.fs.unlinkSync(temporary) } catch (error) { if (!missing(error)) throw error }
  }
}

function inspectMacCLI(options) {
  return getStatus(getState(options))
}

function installMacCLI(options) {
  const state = getState(options)
  const before = getStatus(state)
  if (!state.supported || state.relocate) return before
  const owned = state.dirs.filter(dir => inspectLink(state, dir)?.owned && writableDirectory(state, dir))
  const dir = owned.find(dir => path.dirname(before.linkPath) === dir) || owned[0] ||
    state.dirs.find(dir => !inspectLink(state, dir) && canInstallIn(state, dir))
  if (!dir) {
    if (before.status === 'conflict') return before
    throw new Error('No writable directory for the slimebot CLI')
  }
  state.fs.mkdirSync(dir, { recursive: true })
  replaceLink(state, dir)
  // Repair other writable copies so an older link cannot shadow the installed command.
  for (const other of owned) {
    if (other !== dir) replaceLink(state, other)
  }
  if (dir === state.localBin && !state.pathDirs.has(dir)) {
    const contents = readProfile(state, before.profilePath)
    if (!hasManagedBlock(contents)) {
      const newline = contents.includes('\r\n') ? '\r\n' : '\n'
      const separator = contents && !contents.endsWith('\n') ? newline : ''
      state.fs.appendFileSync(before.profilePath, separator + [startMarker, pathExport, endMarker, ''].join(newline))
    }
  }
  return getStatus(state)
}

function uninstallMacCLI(options) {
  const state = getState(options)
  if (!state.supported) return getStatus(state)
  let failure
  for (const dir of state.dirs) {
    try {
      const link = inspectLink(state, dir)
      if (link?.owned) state.fs.unlinkSync(link.linkPath)
    } catch (error) {
      failure ??= error
    }
  }
  for (const file of state.profiles) {
    try {
      const contents = readProfile(state, file)
      const cleaned = contents.replace(managedBlock, '')
      if (cleaned !== contents) state.fs.writeFileSync(file, cleaned)
    } catch (error) {
      failure ??= error
    }
  }
  if (failure) throw failure
  return getStatus(state)
}

function repairStaleMacCLI(options) {
  try {
    const state = getState(options)
    if (!state.supported || state.relocate) return
    for (const dir of state.dirs) {
      try {
        if (inspectLink(state, dir)?.owned && writableDirectory(state, dir)) replaceLink(state, dir)
      } catch {}
    }
  } catch {}
}

function runMacCLIStartup(options, { readPreferences, writePreferences } = {}) {
  try {
    const prefs = readPreferences?.() || {}
    if (prefs.macCliAutoInstallAttempted) {
      repairStaleMacCLI(options)
      return { action: 'repaired' }
    }
    const current = inspectMacCLI(options)
    if (!current.supported || current.status === 'relocate_required') {
      return { action: 'deferred', cli: current }
    }
    try {
      const cli = current.status === 'not_installed' || current.status === 'stale'
        ? installMacCLI(options)
        : current
      writePreferences?.({ macCliAutoInstallAttempted: true })
      const action = current.status === 'not_installed' ? 'installed' : current.status === 'stale' ? 'repaired' : 'skipped'
      return { action, cli }
    } catch (error) {
      try { writePreferences?.({ macCliAutoInstallAttempted: true }) } catch {}
      return { action: 'failed', error }
    }
  } catch (error) {
    return { action: 'failed', error }
  }
}

module.exports = { inspectMacCLI, installMacCLI, readMacLoginPath, uninstallMacCLI, repairStaleMacCLI, runMacCLIStartup }
