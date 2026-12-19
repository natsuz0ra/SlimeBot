const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { test } = require('node:test')
const config = require('./electron-builder.config.cjs')

test('signs nested Mach-O files and bundles before sealing and verifying the macOS app', t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'slimebot signing-'))
  t.after(() => fs.rmSync(root, { recursive: true, force: true }))
  const app = path.join(root, 'SlimeBot.app')
  const contents = path.join(app, 'Contents')
  const helper = 'Frameworks/SlimeBot Helper.app'
  const binaries = [
    'Resources/bin/slimebot', 'Resources/bin/vendor/ripgrep/darwin-arm64/rg',
    'Resources/app.asar.unpacked/module.node',
    'Frameworks/Electron.framework/Versions/A/Electron Framework',
    'Frameworks/Electron.framework/Versions/A/Helpers/chrome_crashpad_handler',
    'Frameworks/Electron.framework/Versions/A/Libraries/libffmpeg.dylib',
    helper + '/Contents/MacOS/SlimeBot Helper',
  ]
  for (const file of binaries) {
    const target = path.join(contents, file)
    fs.mkdirSync(path.dirname(target), { recursive: true })
    fs.writeFileSync(target, Buffer.from(file.endsWith('slimebot') ? 'cafebabe' : 'cffaedfe', 'hex'))
  }
  const rootExecutable = path.join(contents, 'MacOS/SlimeBot')
  fs.mkdirSync(path.dirname(rootExecutable), { recursive: true })
  fs.writeFileSync(rootExecutable, Buffer.from('cffaedfe', 'hex'))
  fs.writeFileSync(path.join(contents, 'Resources/bin/slimebot-cli'), '#!/bin/sh')
  const calls = []
  config.afterSign.signBundle(app, config.appId, (command, args) => {
    assert.equal(command, '/usr/bin/codesign')
    calls.push(args)
  })
  assert.deepEqual(calls.pop(), ['--verify', '--deep', '--strict', app])
  const outer = calls.pop()
  assert.equal(outer.at(-1), app)
  assert.equal(outer[outer.indexOf('--identifier') + 1], 'com.natsuzora.slimebot.desktop')
  assert.equal(outer[outer.indexOf('--requirements') + 1], '=designated => identifier "com.natsuzora.slimebot.desktop"')
  assert.equal(outer[outer.indexOf('--entitlements') + 1], path.resolve(__dirname, config.mac.entitlements))
  const targets = calls.map(args => path.relative(contents, args.at(-1)).replaceAll('\\', '/'))
  assert.deepEqual(targets.slice().sort(), [...binaries, helper, 'Frameworks/Electron.framework'].sort())
  assert.ok(targets.indexOf('Frameworks/Electron.framework/Versions/A/Electron Framework') >
    targets.indexOf('Frameworks/Electron.framework/Versions/A/Helpers/chrome_crashpad_handler'))
  assert.ok(targets.indexOf('Frameworks/Electron.framework/Versions/A/Electron Framework') >
    targets.indexOf('Frameworks/Electron.framework/Versions/A/Libraries/libffmpeg.dylib'))
  assert.ok(targets.indexOf(helper) > targets.indexOf(binaries.at(-1)))
  assert.ok(calls[targets.indexOf(helper)].includes('--entitlements'))
})

test('Developer ID builds and other platforms never use the ad hoc signer', async () => {
  await config.afterSign({ electronPlatformName: 'win32' })
  const old = process.env.CSC_LINK
  try {
    process.env.CSC_LINK = 'fixture'
    await config.afterSign({ electronPlatformName: 'darwin' })
  } finally {
    if (old === undefined) delete process.env.CSC_LINK
    else process.env.CSC_LINK = old
  }
})

test('backend and native open panel avoid probing the home and selected directories', () => {
  const main = fs.readFileSync(path.join(__dirname, 'main.cjs'), 'utf8')
  assert.match(main, /connectLocalHost\(\{[^}]*cwd: app\.getPath\('userData'\)/)
  assert.doesNotMatch(main, /existsSync\(currentPath\)/)
  assert.match(main, /path\.isAbsolute\(currentPath\).*options.defaultPath = currentPath/)
})

test('workspace permission help opens the fixed macOS Files and Folders pane from trusted desktop IPC', () => {
  const main = fs.readFileSync(path.join(__dirname, 'main.cjs'), 'utf8')
  const preload = fs.readFileSync(path.join(__dirname, 'preload.cjs'), 'utf8')
  assert.match(preload, /openWorkspacePermissionSettings: \(\) => ipcRenderer\.invoke\('desktop:workspace-permission-settings'\)/)
  assert.match(main, /ipcMain\.handle\('desktop:workspace-permission-settings', event => \{\s+verifySender\(event\)\s+if \(process\.platform === 'darwin'\) \{\s+return shell\.openExternal\('x-apple\.systempreferences:com\.apple\.preference\.security\?Privacy_FilesAndFolders'\)/)
})
