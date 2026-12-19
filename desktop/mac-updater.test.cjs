const assert = require('node:assert/strict')
const { spawnSync } = require('node:child_process')
const { createHash } = require('node:crypto')
const { EventEmitter } = require('node:events')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { test } = require('node:test')
const { runInNewContext } = require('node:vm')
const { createMacUpdater, fetchUpdateAsset, installAndRestart, parseLatestMacYml, resolveMacAppBundle, verifyInfoPlist } = require('./mac-updater.cjs')

const { promises: fsp } = fs
const archive = Buffer.from('fake ZIP archive in two parts')
const digest = createHash('sha512').update(archive).digest('base64')
const zip = 'SlimeBot-2.2.10-macos-universal.zip'
const dmg = zip.replace(/zip$/, 'dmg')
const releaseBase = 'https://github.com/natsuz0ra/SlimeBot/releases'
const manifestUrl = `${releaseBase}/latest/download/latest-mac.yml`
const zipUrl = `${releaseBase}/download/v2.2.10/${zip}`
const cdnUrl = 'https://release-assets.githubusercontent.com/download?id=123'
const bundleId = 'com.natsuzora.slimebot.desktop'
const execPath = '/Applications/SlimeBot.app/Contents/MacOS/SlimeBot'
const date = '2026-12-06T04:00:00.000Z'

function manifest({ version = '2.2.10', filename = zip, checksum = digest, size = archive.length } = {}) {
  return `version: ${version}\nfiles:\n  - url: ${dmg}\n    sha512: ${digest}\n    size: 4000\n  - url: '${filename}'\n    sha512: ${checksum}\n    size: ${size}\npath: ${dmg}\nsha512: ${digest}\nreleaseDate: '${date}'\n`
}

function plist(version = '2.2.10', id = bundleId) {
  return `<?xml version="1.0"?><plist version="1.0"><dict>
    <key>CFBundleIdentifier</key><string>${id}</string>
    <key>CFBundleShortVersionString</key><string>${version}</string>
  </dict></plist>`
}

const stopAppSource = fs.readFileSync(path.join(__dirname, '../internal/updater/stop_mac_app.js'), 'utf8')
const installedApp = '/Applications/SlimeBot Test.app'
const macURL = value => ({ isNil: () => false, URLByResolvingSymlinksInPath: { path: value } })

function runningApp(pid, bundlePath = installedApp, executablePath = `${bundlePath}/Contents/MacOS/SlimeBot`, launchedAt = 1) {
  return {
    processIdentifier: pid, bundleURL: macURL(bundlePath), executableURL: macURL(executablePath),
    launchDate: { timeIntervalSince1970: launchedAt }, isTerminated: false,
    get forceTerminate() { this.isTerminated = true },
  }
}

function stopBundledApp(apps, onSignal = () => {}, onPoll = () => {}) {
  let now = 0
  const run = runInNewContext(`${stopAppSource}\nrun`, {
    Date: { now: () => now },
    ObjC: { import: () => {}, unwrap: value => value },
    $: {
      NSURL: { fileURLWithPath: macURL },
      NSBundle: { bundleWithURL: () => ({
        isNil: () => false, bundleIdentifier: bundleId, executableURL: macURL(`${installedApp}/Contents/MacOS/SlimeBot`),
      }) },
      NSRunningApplication: { runningApplicationsWithBundleIdentifier: id => {
        assert.equal(id, bundleId)
        return { count: apps.length, objectAtIndex: index => apps[index] }
      } },
      NSTask: { launchedTaskWithLaunchPathArguments: (command, [signal, pid]) => {
        assert.equal(command, '/bin/kill')
        assert.equal(signal, '-TERM')
        onSignal(Number(pid))
        return { terminationStatus: 0 }
      } },
      NSDate: { dateWithTimeIntervalSinceNow: seconds => ({ seconds, timeIntervalSinceNow: 0 }) },
      NSRunLoop: { currentRunLoop: { runUntilDate: ({ seconds }) => {
        now += seconds * 1000
        onPoll(now)
      } } },
    },
  })
  return run([installedApp])
}

test('the bundled CLI requests graceful exit and ignores other installs and helpers', () => {
  const app = runningApp(123)
  const otherCopy = runningApp(124, '/Users/test/SlimeBot.app')
  const helper = runningApp(125, installedApp, `${installedApp}/Contents/Frameworks/helper`)
  const signals = []
  assert.equal(stopBundledApp([app, otherCopy, helper], pid => {
    signals.push(pid)
    app.isTerminated = true
  }), 'stopped')
  assert.deepEqual(signals, [123])
  assert.equal(otherCopy.isTerminated, false)
  assert.equal(helper.isTerminated, false)
  assert.equal(stopBundledApp([otherCopy, helper], () => assert.fail('signalled an unrelated app')), 'already-closed')
})

test('the bundled CLI force-terminates the verified app after its grace period', () => {
  const app = runningApp(123)
  const otherCopy = runningApp(124, '/Users/test/SlimeBot.app')
  const signals = []
  let elapsed = 0
  assert.equal(stopBundledApp([app, otherCopy], pid => signals.push(pid), now => { elapsed = now }), 'stopped')
  assert.deepEqual(signals, [123])
  assert.equal(elapsed, 10_000)
  assert.equal(app.isTerminated, true)
  assert.equal(otherCopy.isTerminated, false)
})

test('the bundled CLI fails if the verified app still runs after forced termination', () => {
  const app = runningApp(123)
  let forceAttempts = 0
  Object.defineProperty(app, 'forceTerminate', { get: () => { forceAttempts++ } })
  let elapsed = 0
  assert.throws(() => stopBundledApp([app], () => {}, now => { elapsed = now }), /did not exit/)
  assert.equal(forceAttempts, 1)
  assert.equal(elapsed, 15_000)
})

test('the bundled CLI refuses to force-terminate a relaunched app with a reused PID', () => {
  const original = runningApp(123)
  const relaunched = runningApp(123, installedApp, undefined, 2)
  const apps = [original]
  assert.throws(() => stopBundledApp(apps, () => { apps[0] = relaunched }), /reopened during the update/)
  assert.equal(relaunched.isTerminated, false)
})

async function tempDirectory(t) {
  const dir = await fsp.mkdtemp(path.join(os.tmpdir(), 'slimebot-mac-update-test-'))
  t.after(() => fsp.rm(dir, { recursive: true, force: true }))
  return dir
}

test('reads electron-builder metadata, finds the ZIP entry and handles a legacy manifest', () => {
  const parsed = parseLatestMacYml(manifest().replace(/\n/g, '\r\n'))
  assert.equal(parsed.path, zip)
  assert.equal(parsed.version, '2.2.10')
  assert.equal(parsed.releaseDate, date)
  assert.equal(parsed.sha512, digest)
  assert.equal(parsed.size, archive.length)
  assert.deepEqual(parsed.files.map(file => file.url), [dmg, zip])
  const legacy = parseLatestMacYml(`version: "2.2.10"\npath: ${zip}\nsha512: ${digest}\nsize: ${archive.length}\n`)
  assert.equal(legacy.path, zip)
  assert.equal(legacy.sha512, digest)
  assert.equal(legacy.size, archive.length)
})

test('rejects invalid versions, ZIP filenames, sizes and hashes', () => {
  for (const version of ['2.02.1', 'v2.2.1', '2.2', '2.2.1-01', '2.2.1+']) {
    assert.throws(() => parseLatestMacYml(manifest({ version })), /Invalid version/)
  }
  assert.equal(parseLatestMacYml(manifest({ version: '2.2.10-rc.1+build' })).version, '2.2.10-rc.1+build')
  for (const filename of ['../bad.zip', 'bad/other.zip', 'bad\\other.zip', '%2e%2e.zip', 'https://example.org/a.zip']) {
    assert.throws(() => parseLatestMacYml(manifest({ filename })), /Invalid asset filename/)
  }
  assert.throws(() => parseLatestMacYml(manifest({ filename: 'slimebot.tar' })), /No ZIP asset/)
  for (const checksum of ['', 'not-a-checksum', Buffer.alloc(63).toString('base64'), `${digest.slice(0, -3)}B==`]) {
    assert.throws(() => parseLatestMacYml(manifest({ checksum })), /Invalid SHA-512/)
  }
  assert.throws(() => parseLatestMacYml(manifest({ size: -1 })), /Invalid ZIP size/)
})

test('follows GitHub HTTPS redirects and rejects untrusted endpoints before requesting them', async () => {
  const urls = []
  const fetch = async (url, options) => {
    urls.push(url)
    assert.equal(options.redirect, 'manual')
    if (url === manifestUrl) return new Response(null, { status: 302, headers: { Location: '/next' } })
    if (url === 'https://github.com/next') return new Response(null, {
      status: 307, headers: { Location: 'https://objects.githubusercontent.com/my-file' },
    })
    return new Response('manifest')
  }
  assert.equal(await (await fetchUpdateAsset(fetch, manifestUrl)).text(), 'manifest')
  assert.deepEqual(urls, [manifestUrl, 'https://github.com/next', 'https://objects.githubusercontent.com/my-file'])
  for (const location of [
    'https://github.com.evil.test/asset', 'http://github.com/asset', 'https://github.com:444/asset',
    'https://user@github.com/asset', 'https://evil.test/asset', 'ftp://github.com/asset',
  ]) {
    let calls = 0
    await assert.rejects(fetchUpdateAsset(async () => {
      calls++
      return new Response(null, { status: 302, headers: { Location: location } })
    }, zipUrl), /Untrusted macOS update URL/)
    assert.equal(calls, 1)
  }
})

test('checks numeric version precedence and treats bilingual release notes as best effort', async () => {
  const notes = '## English\n\n- Update\n\n## 中文\n\n- 更新'
  const fetch = async url => { assert.equal(url, manifestUrl); return new Response(manifest()) }
  const updater = createMacUpdater({ currentVersion: '2.2.9', execPath, fetch, releaseNotes: async tag => {
    assert.equal(tag, 'v2.2.10')
    return notes
  } })
  assert.deepEqual(await updater.check(), {
    current: 'v2.2.9', latest: 'v2.2.10', updateAvailable: true, canApply: true, reason: '', manualHint: '',
    releaseName: 'v2.2.10', releaseUrl: `${releaseBase}/tag/v2.2.10`, releaseNotes: notes, assetName: zip, publishedAt: date,
  })
  const rateLimited = createMacUpdater({ currentVersion: '2.2.10-rc.2', execPath, fetch, releaseNotes: async () => {
    throw new Error('HTTP 429')
  } })
  const result = await rateLimited.check()
  assert.equal(result.canApply, true)
  assert.equal(result.releaseNotes, '')
  const current = createMacUpdater({ currentVersion: '2.2.11', execPath, fetch })
  assert.equal((await current.check()).updateAvailable, false)
  const rc = createMacUpdater({ currentVersion: '2.2.10-rc.2', execPath,
    fetch: async () => new Response(manifest({ version: '2.2.10-rc.10' })) })
  assert.equal((await rc.check()).updateAvailable, true)
})

test('requires an installed writable-or-elevatable bundle and localizes move guidance', async () => {
  assert.deepEqual(resolveMacAppBundle(execPath), { appPath: '/Applications/SlimeBot.app', installable: true, relocateRequired: false, reason: '' })
  assert.equal(resolveMacAppBundle('/usr/local/bin/electron').installable, false)
  const mountedAlias = resolveMacAppBundle(execPath, undefined, { realpathSync: () => '/Volumes/SlimeBot/SlimeBot.app' })
  assert.equal(mountedAlias.relocateRequired, true)
  for (const location of ['/Volumes/SlimeBot', '/private/var/foo/AppTranslocation/uuid/d']) {
    const updater = createMacUpdater({ currentVersion: '2.2.9', execPath: `${location}/SlimeBot.app/Contents/MacOS/SlimeBot`,
      fetch: async () => new Response(manifest()), label: zh => zh })
    const result = await updater.check()
    assert.equal(result.updateAvailable, true)
    assert.equal(result.canApply, false)
    assert.match(result.reason, /应用程序/)
    assert.equal(result.reason, result.manualHint)
    await assert.rejects(updater.download(), /应用程序/)
  }
})

async function downloadFixture(t, { xml = plist(), source = archive, invalidSignature = false } = {}) {
  const tempDir = await tempDirectory(t)
  const requests = []
  const run = t.mock.fn(async (command, [flag, zipPath, dest, bundle]) => {
    if (command === '/usr/bin/codesign') {
      assert.deepEqual([flag, zipPath, dest], ['--verify', '--deep', '--strict'])
      assert.equal(path.basename(bundle), 'SlimeBot.app')
      if (invalidSignature) throw new Error('invalid signature')
      return
    }
    assert.equal(command, '/usr/bin/ditto')
    assert.equal(flag, '-xk')
    assert.deepEqual(await fsp.readFile(zipPath), archive)
    const contents = path.join(dest, 'SlimeBot.app', 'Contents')
    await fsp.mkdir(contents, { recursive: true })
    await fsp.writeFile(path.join(contents, 'Info.plist'), xml)
  })
  const updater = createMacUpdater({
    currentVersion: '2.2.9', execPath, tempDir, run,
    fetch: async url => {
      requests.push(url)
      if (url === manifestUrl) return new Response(manifest())
      if (url === zipUrl) return new Response(null, { status: 302, headers: { Location: cdnUrl } })
      assert.equal(url, cdnUrl)
      return new Response(new ReadableStream({ start(controller) {
        controller.enqueue(source.subarray(0, 7))
        controller.enqueue(source.subarray(7))
        controller.close()
      } }))
    },
  })
  await updater.check()
  return { updater, requests, root: path.join(tempDir, 'slimebot-update'), run }
}

test('rejects an update with a broken nested signature and cleans up staging', async t => {
  const { updater, root } = await downloadFixture(t, { invalidSignature: true })
  await assert.rejects(updater.download(), /invalid signature/)
  assert.deepEqual(await fsp.readdir(root), [])
})

test('streams the ZIP, verifies SHA-512, extracts it and stages a verified app', async t => {
  const { updater, root, requests } = await downloadFixture(t)
  const progress = []
  const first = await updater.download(value => progress.push(value))
  assert.deepEqual(requests, [manifestUrl, zipUrl, cdnUrl])
  assert.deepEqual(progress.map(item => item.transferred), [0, 7, archive.length])
  assert.deepEqual(progress.at(-1), { transferred: archive.length, total: archive.length, percent: 100 })
  assert.equal(first.appPath, '/Applications/SlimeBot.app')
  assert.equal(path.dirname(first.stagingDir), root)
  assert.deepEqual(await fsp.readdir(first.stagingDir), ['extracted'])
  const second = await updater.download()
  assert.notEqual(first.stagingDir, second.stagingDir)
})

test('removes an invalid archive on checksum mismatch before extraction', async t => {
  const corrupted = Buffer.from(archive)
  corrupted[0] ^= 1
  const { updater, root, run } = await downloadFixture(t, { source: corrupted })
  await assert.rejects(updater.download(), /SHA-512 checksum verification failed/)
  assert.equal(run.mock.callCount(), 0)
  assert.deepEqual(await fsp.readdir(root), [])
})

test('validates the staged plist identity and version before exposing a staged app', async t => {
  assert.doesNotThrow(() => verifyInfoPlist(plist(), '2.2.10'))
  assert.throws(() => verifyInfoPlist(plist('2.2.9'), '2.2.10'), /Info.plist/)
  assert.throws(() => verifyInfoPlist(plist('2.2.10', 'other.app'), '2.2.10'), /Info.plist/)
  assert.throws(() => verifyInfoPlist(plist().replace('<dict>', `<dict><key>CFBundleIdentifier</key><string>${bundleId}</string>`), '2.2.10'), /Info.plist/)
  const { updater, root } = await downloadFixture(t, { xml: plist('2.2.9') })
  await assert.rejects(updater.download(), /unexpected identifier or version/)
  assert.deepEqual(await fsp.readdir(root), [])
})

async function installFixture(t) {
  const dir = await tempDirectory(t)
  const appPath = path.join(dir, "SlimeBot's & $(sample).app")
  const stagingDir = path.join(dir, 'slimebot-update', 'release-test')
  const stagedAppPath = path.join(stagingDir, 'extracted', 'SlimeBot.app')
  await fsp.mkdir(appPath)
  await fsp.mkdir(stagedAppPath, { recursive: true })
  await fsp.writeFile(path.join(appPath, 'version'), 'old')
  await fsp.writeFile(path.join(stagedAppPath, 'version'), 'new')
  return { pid: 2147483647, appPath, stagingDir, stagedAppPath }
}

function captureHelper(t) {
  const unref = t.mock.fn()
  const spawnProcess = t.mock.fn(() => {
    const child = new EventEmitter()
    child.unref = unref
    queueMicrotask(() => child.emit('spawn'))
    return child
  })
  return { spawnProcess, unref }
}

test('launches a detached replacement helper with app paths passed as positional arguments', async t => {
  const options = await installFixture(t)
  const { spawnProcess, unref } = captureHelper(t)
  await installAndRestart(options, { spawnProcess })
  const [command, [flag, script, argv0, pid, app, backup, staged, staging], settings] = spawnProcess.mock.calls[0].arguments
  assert.equal(command, '/bin/sh')
  assert.equal(flag, '-c')
  assert.equal(argv0, 'slimebot-update')
  assert.equal(pid, String(options.pid))
  assert.equal(app, options.appPath)
  assert.equal(path.dirname(backup), path.dirname(app))
  assert.equal(staged, options.stagedAppPath)
  assert.equal(staging, options.stagingDir)
  assert.ok(!script.includes(app) && !script.includes(staged))
  assert.deepEqual(settings, { detached: true, stdio: 'ignore' })
  assert.equal(unref.mock.callCount(), 1)
})

const sh = process.platform === 'win32'
  ? [process.env.ProgramFiles, process.env['ProgramFiles(x86)']].filter(Boolean)
    .map(dir => path.join(dir, 'Git', 'bin', 'bash.exe')).find(file => fs.existsSync(file))
  : '/bin/sh'

test('helper replaces atomically, restores the backup on failure and honors the PID deadline', { skip: !sh }, async t => {
  for (const mode of ['success', 'rollback', 'timeout']) {
    const options = await installFixture(t)
    const { spawnProcess } = captureHelper(t)
    await installAndRestart(options, { spawnProcess })
    const [, [, source, argv0, ...args]] = spawnProcess.mock.calls[0].arguments
    const backup = args[2]
    const script = source.replace('#!/bin/sh\n', '').replace(/\/usr\/bin\/(ditto|xattr|stat|id|open)|\/bin\/(mv|sleep)/g,
      (_, usr, bin) => `fixture_${usr || bin}`)
    const mocks = `
fixture_ditto() { cp -R "$1/." "$2"; }
fixture_xattr() { return 0; }
fixture_stat() { printf '501\\n'; }
fixture_id() { printf '501\\n'; }
fixture_open() { printf 'launched'; }
fixture_mv() { case "$MODE:$1" in rollback:*.new) return 1;; esac; command mv "$@"; }
fixture_sleep() { :; }
kill() { [ "$MODE" = timeout ]; }
`
    const result = spawnSync(sh, ['-c', mocks + script, argv0, ...args.map(value => value.replace(/\\/g, '/'))], {
      encoding: 'utf8', env: { ...process.env, MODE: mode },
    })
    assert.equal(result.status, mode === 'success' ? 0 : 1, result.stderr)
    assert.equal(result.stdout, mode === 'success' ? 'launched' : '')
    assert.equal(await fsp.readFile(path.join(options.appPath, 'version'), 'utf8'), mode === 'success' ? 'new' : 'old')
    assert.equal(fs.existsSync(backup), false)
    assert.equal(fs.existsSync(`${backup}.new`), false)
    assert.equal(fs.existsSync(options.stagingDir), mode !== 'success')
  }
})

test('requests elevation with safely quoted argv, surfaces cancellation and leaves staging for retry', async t => {
  const options = await installFixture(t)
  const filesystem = { promises: {
    access: async () => { throw Object.assign(new Error('read-only permissions'), { code: 'EACCES' }) },
    writeFile: fsp.writeFile,
  } }
  const spawnProcess = t.mock.fn()
  const run = t.mock.fn(async () => { throw Object.assign(new Error('osascript failed'), { stderr: 'User canceled. (-128)' }) })
  await assert.rejects(installAndRestart(options, { filesystem, spawnProcess, run }), /authorization was canceled/)
  assert.equal(spawnProcess.mock.callCount(), 0)
  const [command, [flag, launcher, scriptPath, pid, app, , staged, staging]] = run.mock.calls[0].arguments
  assert.equal(command, '/usr/bin/osascript')
  assert.equal(flag, '-e')
  assert.match(launcher, /quoted form of \(contents of arg\)/)
  assert.match(launcher, /with administrator privileges/)
  assert.ok(!launcher.includes(options.appPath))
  assert.equal(pid, String(options.pid))
  assert.equal(app, options.appPath)
  assert.equal(staged, options.stagedAppPath)
  assert.equal(staging, options.stagingDir)
  assert.match(await fsp.readFile(scriptPath, 'utf8'), /backup=\$3/)
  assert.equal(await fsp.readFile(path.join(options.appPath, 'version'), 'utf8'), 'old')
  await assert.rejects(installAndRestart(options, { filesystem, run: async () => { throw new Error('permission denied') } }), /permission denied/)
  await installAndRestart(options, { filesystem, run: async () => {} })
})
