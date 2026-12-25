const assert = require('node:assert/strict')
const { posix: path } = require('node:path')
const { test } = require('node:test')
const { inspectMacCLI, installMacCLI, readMacLoginPath, uninstallMacCLI, repairStaleMacCLI, runMacCLIStartup } = require('./mac-cli.cjs')

const home = '/Users/cli tester'
const local = `${home}/.local/bin`
const brew = '/opt/homebrew/bin'
const global = '/usr/local/bin'
const binarySuffix = '/Contents/Resources/bin/slimebot'
const block = '# >>> SlimeBot CLI >>>\nexport PATH="$HOME/.local/bin:$PATH"\n# <<< SlimeBot CLI <<<\n'

function fixture({ app = '/Applications/SlimeBot.app', PATH = '/usr/bin:/bin', SHELL = '/bin/zsh' } = {}) {
  const files = new Map()
  const binaryPath = app + binarySuffix
  const error = (code, name) => Object.assign(new Error(`${code}: ${name}`), { code })
  const dir = (name, writable = true) => files.set(name, { kind: 'dir', writable })
  const file = (name, value = '') => files.set(name, { kind: 'file', value })
  const link = (name, target) => files.set(`${name}/slimebot`, { kind: 'link', value: target })
  const get = name => {
    if (!files.has(name)) throw error('ENOENT', name)
    return files.get(name)
  }
  const stats = name => {
    const { kind } = get(name)
    return { isSymbolicLink: () => kind === 'link', isDirectory: () => kind === 'dir', isFile: () => kind === 'file' }
  }
  dir('/')
  dir(home)
  file(binaryPath)
  const filesystem = {
    existsSync: name => files.has(name),
    lstatSync: stats,
    statSync: stats,
    readlinkSync: name => get(name).value,
    accessSync(name) { if (!get(name).writable) throw error('EACCES', name) },
    mkdirSync(name, options) {
      assert.deepEqual(options, { recursive: true })
      if (!files.has(name)) dir(name)
    },
    symlinkSync(target, name) {
      if (files.has(name)) throw error('EEXIST', name)
      files.set(name, { kind: 'link', value: target })
    },
    renameSync(from, to) { files.set(to, get(from)); files.delete(from) },
    unlinkSync(name) { get(name); files.delete(name) },
    readFileSync: name => get(name).value,
    appendFileSync: (name, value) => file(name, (files.get(name)?.value || '') + value),
    writeFileSync: file,
  }
  const options = { platform: 'darwin', execPath: `${app}/Contents/MacOS/SlimeBot`, homeDir: home, env: { PATH, SHELL }, filesystem }
  return { options, files, dir, file, link, binaryPath }
}

test('reports unsupported outside macOS or when the bundled CLI is missing', () => {
  const { options, files, binaryPath } = fixture()
  assert.equal(inspectMacCLI({ ...options, platform: 'win32' }).supported, false)
  assert.equal(inspectMacCLI(options).status, 'not_installed')
  files.delete(binaryPath)
  assert.equal(installMacCLI(options).supported, false)
  assert.equal(files.has(`${local}/slimebot`), false)
})

test('prefers existing writable Homebrew, then writable /usr/local or its bin directory', () => {
  const { options, dir, binaryPath } = fixture({ PATH: `${brew}:/usr/bin` })
  dir(brew)
  dir('/usr/local')
  assert.deepEqual(installMacCLI(options), {
    supported: true, status: 'installed', binaryPath, linkPath: `${brew}/slimebot`, resolvedTarget: binaryPath,
    inPath: true, profileUpdated: false, profilePath: `${home}/.zshrc`, needsShellReload: false, conflictPath: '',
  })
  uninstallMacCLI(options)
  dir(brew, false)
  assert.equal(installMacCLI(options).linkPath, `${global}/slimebot`)
})

test('installs in the user bin and manages the zsh PATH block idempotently', () => {
  const { options, files, file } = fixture()
  const profile = `${home}/.zshrc`
  const original = '# my config\nexport EDITOR=vim\n'
  file(profile, original)
  const result = installMacCLI(options)
  assert.equal(result.linkPath, `${local}/slimebot`)
  assert.equal(result.inPath, false)
  assert.equal(result.needsShellReload, true)
  assert.equal(result.profileUpdated, true)
  assert.equal(files.get(profile).value, original + block)
  assert.deepEqual(installMacCLI(options), result)
  assert.equal(files.get(profile).value, original + block)
  assert.equal(inspectMacCLI({ ...options, loginPath: `${local}/:/bin` }).needsShellReload, false)
  assert.equal(uninstallMacCLI(options).status, 'not_installed')
  assert.equal(files.get(profile).value, original)
})

test('selects the Bash login profile and omits edits when local bin is already on PATH', () => {
  const { options, files } = fixture({ SHELL: '/bin/bash', PATH: `${local}:/bin` })
  const result = installMacCLI(options)
  const profile = `${home}/.bash_profile`
  assert.equal(result.profilePath, profile)
  assert.equal(result.inPath, true)
  assert.equal(files.has(profile), false)
  uninstallMacCLI(options)
  assert.equal(installMacCLI({ ...options, env: { ...options.env, PATH: '/bin' } }).needsShellReload, true)
  assert.equal(files.get(profile).value, block)
})

test('captures the login shell PATH despite profile output and falls back on shell errors', async () => {
  const env = { SHELL: '/bin/bash' }
  const run = async (shell, args, options) => {
    assert.equal(shell, '/bin/bash')
    assert.equal(args[0], '-ilc')
    assert.equal(options.env, env)
    assert.ok(options.timeout > 0)
    assert.equal(options.cwd, require('node:os').tmpdir())
    return { stdout: `welcome\n\0${brew}:/usr/bin\0\n` }
  }
  assert.equal(await readMacLoginPath({ env, run }), `${brew}:/usr/bin`)
  assert.equal(await readMacLoginPath({ env, run: async () => { throw new Error('shell timed out') } }), '')
})

test('preserves existing regular files and foreign symlinks and uses a free fallback', () => {
  const { options, files, dir, file, link } = fixture()
  dir(brew)
  dir(global)
  file(`${brew}/slimebot`, 'other executable')
  link(global, '../other/bin/slimebot')
  assert.equal(installMacCLI(options).linkPath, `${local}/slimebot`)
  assert.equal(uninstallMacCLI(options).status, 'not_installed')
  assert.equal(files.get(`${brew}/slimebot`).value, 'other executable')
  assert.equal(files.get(`${global}/slimebot`).value, '../other/bin/slimebot')
  link(local, '../other/slimebot')
  const conflict = inspectMacCLI(options)
  assert.equal(conflict.status, 'conflict')
  assert.equal(conflict.conflictPath, `${brew}/slimebot`)
  assert.deepEqual(installMacCLI(options), conflict)
  assert.deepEqual(uninstallMacCLI(options), conflict)
  assert.equal(files.get(`${local}/slimebot`).value, '../other/slimebot')
})

test('resolves foreign symlinks and reuses a writable existing SlimeBot link', () => {
  const { options, dir, link, binaryPath } = fixture()
  dir(local)
  link(local, '../other/slimebot')
  const conflict = inspectMacCLI(options)
  assert.equal(conflict.conflictPath, `${local}/slimebot`)
  assert.equal(conflict.resolvedTarget, `${home}/.local/other/slimebot`)
  dir(brew)
  link(local, '../SlimeBot.app' + binarySuffix)
  const stale = inspectMacCLI(options)
  assert.equal(stale.status, 'stale')
  assert.equal(stale.resolvedTarget, `${home}/.local/SlimeBot.app${binarySuffix}`)
  assert.equal(installMacCLI(options).resolvedTarget, binaryPath)
  assert.equal(inspectMacCLI(options).linkPath, `${local}/slimebot`)
})

test('uninstalls owned links and cleans managed blocks after changing shells', () => {
  const { options, dir, file, link, files, binaryPath } = fixture({ SHELL: '/bin/bash' })
  for (const candidate of [brew, global, local]) dir(candidate)
  link(brew, binaryPath)
  link(global, '/Previous/SlimeBot.app' + binarySuffix)
  link(local, '/opt/foreign/slimebot')
  const profile = `${home}/.bashrc`
  file(profile, block + 'alias ll="ls -l"\n')
  file(`${home}/.zshrc`, '# user configuration\n' + block)
  assert.equal(inspectMacCLI(options).profilePath, profile)
  uninstallMacCLI(options)
  assert.equal(files.has(`${brew}/slimebot`), false)
  assert.equal(files.has(`${global}/slimebot`), false)
  assert.equal(files.get(`${local}/slimebot`).value, '/opt/foreign/slimebot')
  assert.equal(files.get(profile).value, 'alias ll="ls -l"\n')
  assert.equal(files.get(`${home}/.zshrc`).value, '# user configuration\n')
})

test('uninstall still cleans other links and profiles if one directory denies removal', () => {
  const { options, file, link, files, binaryPath } = fixture()
  link(global, binaryPath)
  link(local, binaryPath)
  file(`${home}/.zshrc`, block)
  const unlink = options.filesystem.unlinkSync
  options.filesystem.unlinkSync = name => {
    if (name.startsWith(global)) throw new Error('Access denied')
    unlink(name)
  }
  assert.throws(() => uninstallMacCLI(options), /Access denied/)
  assert.equal(files.has(`${global}/slimebot`), true)
  assert.equal(files.has(`${local}/slimebot`), false)
  assert.equal(files.get(`${home}/.zshrc`).value, '')
})

test('requires relocating the app from DMG and App Translocation paths', () => {
  for (const app of ['/Volumes/SlimeBot/SlimeBot.app', '/private/var/folders/tmp/AppTranslocation/uuid/d/SlimeBot.app']) {
    const { options, dir, link, files } = fixture({ app })
    dir(global)
    const before = '/Moved/SlimeBot.app' + binarySuffix
    link(global, before)
    assert.equal(installMacCLI(options).status, 'relocate_required')
    repairStaleMacCLI(options)
    assert.equal(files.get(`${global}/slimebot`).value, before)
    assert.equal(files.has(`${home}/.zshrc`), false)
  }
})

test('repairs stale links even if the previous app exists and skips missing or read-only links', () => {
  const { options, files, dir, file, link, binaryPath } = fixture()
  dir(brew)
  dir(global, false)
  dir(local)
  const previous = '/Previous/SlimeBot.app' + binarySuffix
  file(previous)
  link(brew, previous)
  link(global, '/Missing/SlimeBot.app' + binarySuffix)
  repairStaleMacCLI(options)
  assert.equal(files.get(`${brew}/slimebot`).value, binaryPath)
  assert.equal(files.get(`${global}/slimebot`).value, '/Missing/SlimeBot.app' + binarySuffix)
  assert.equal(files.has(`${local}/slimebot`), false)
  assert.equal(files.has(`${home}/.zshrc`), false)
  options.filesystem.renameSync = () => { throw new Error('permission error') }
  link(brew, previous)
  assert.doesNotThrow(() => repairStaleMacCLI(options))
  assert.equal(files.get(`${brew}/slimebot`).value, previous)
  assert.equal([...files.keys()].some(name => name.includes('/.slimebot-')), false)
})

test('auto-installs CLI only on first launch and respects later uninstalls', () => {
  const { options, files, dir, binaryPath } = fixture()
  dir(brew)
  let prefs = {}
  const store = {
    readPreferences: () => prefs,
    writePreferences: patch => { prefs = { ...prefs, ...patch } },
  }

  // First launch installs CLI and records one-shot flag.
  const first = runMacCLIStartup(options, store)
  assert.equal(first.action, 'installed')
  assert.equal(first.cli.status, 'installed')
  assert.equal(files.get(`${brew}/slimebot`).value, binaryPath)
  assert.equal(prefs.macCliAutoInstallAttempted, true)

  // User uninstalls CLI; second launch must NOT reinstall.
  uninstallMacCLI(options)
  assert.equal(inspectMacCLI(options).status, 'not_installed')
  const second = runMacCLIStartup(options, store)
  assert.equal(second.action, 'repaired')
  assert.equal(inspectMacCLI(options).status, 'not_installed')
})

test('defers first-launch CLI auto-install when running from DMG or App Translocation', () => {
  let prefs = {}
  const store = {
    readPreferences: () => prefs,
    writePreferences: patch => { prefs = { ...prefs, ...patch } },
  }

  const dmg = fixture({ app: '/Volumes/SlimeBot/SlimeBot.app' })
  dmg.dir(brew)
  const deferred = runMacCLIStartup(dmg.options, store)
  assert.equal(deferred.action, 'deferred')
  assert.equal(prefs.macCliAutoInstallAttempted, undefined)
  assert.equal(dmg.files.has(`${brew}/slimebot`), false)

  // Once moved to /Applications, first real launch auto-installs.
  const installed = fixture({ app: '/Applications/SlimeBot.app' })
  installed.dir(brew)
  const result = runMacCLIStartup(installed.options, store)
  assert.equal(result.action, 'installed')
  assert.equal(prefs.macCliAutoInstallAttempted, true)
  assert.equal(installed.files.get(`${brew}/slimebot`).value, installed.binaryPath)
})
