const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { execFile, spawn } = require('node:child_process')
const { createHash, randomUUID, timingSafeEqual } = require('node:crypto')
const { pipeline } = require('node:stream/promises')
const { promisify } = require('node:util')

const releaseBase = 'https://github.com/natsuz0ra/SlimeBot/releases'
const trustedHosts = new Set(['github.com', 'objects.githubusercontent.com', 'release-assets.githubusercontent.com'])
const bundleIdentifier = 'com.natsuzora.slimebot.desktop'
const appName = 'SlimeBot.app'
const english = (_zh, en) => en
const numericIdentifier = /^(?:0|[1-9]\d*)$/

function semver(value) {
  const match = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/.exec(value || '')
  if (!match) return null
  const prerelease = match[4]?.split('.') || []
  if (prerelease.some(part => /^\d+$/.test(part) && !numericIdentifier.test(part))) return null
  return { core: match.slice(1, 4).map(BigInt), prerelease }
}

function isNewer(left, right) {
  if (!left || !right) return false
  for (let i = 0; i < left.core.length; i++) {
    if (left.core[i] !== right.core[i]) return left.core[i] > right.core[i]
  }
  if (!left.prerelease.length || !right.prerelease.length) return left.prerelease.length < right.prerelease.length
  for (let i = 0; i < Math.min(left.prerelease.length, right.prerelease.length); i++) {
    const a = left.prerelease[i], b = right.prerelease[i]
    if (a === b) continue
    const aNumeric = numericIdentifier.test(a), bNumeric = numericIdentifier.test(b)
    if (aNumeric && bNumeric) return BigInt(a) > BigInt(b)
    if (aNumeric !== bNumeric) return bNumeric
    return a > b
  }
  return left.prerelease.length > right.prerelease.length
}

function validFilename(value) {
  return typeof value === 'string' && /^[A-Za-z0-9][A-Za-z0-9._+-]*$/.test(value)
}

function validSHA512(value) {
  return typeof value === 'string' && /^[A-Za-z0-9+/]{86}==$/.test(value) &&
    Buffer.from(value, 'base64').toString('base64') === value
}

function yamlScalar(raw) {
  const value = raw.trim()
  if (value.startsWith('"')) return JSON.parse(value)
  if (value.startsWith("'") && value.endsWith("'")) return value.slice(1, -1).replace(/''/g, "'")
  return value
}

function parseLatestMacYml(source) {
  const fields = Object.create(null)
  const files = []
  let inFiles = false
  let entry
  let entryIndent = 0
  for (const line of source.split(/\r?\n/)) {
    const item = /^( *)- +([\w]+): *(.*)$/.exec(line)
    if (item && inFiles) {
      entry = Object.create(null)
      entryIndent = item[1].length
      files.push(entry)
      if (['url', 'sha512', 'size'].includes(item[2])) entry[item[2]] = yamlScalar(item[3])
      continue
    }
    const field = /^( *)([\w]+): *(.*)$/.exec(line)
    if (!field) continue
    const [, indent, key, raw] = field
    if (inFiles && entry && indent.length > entryIndent) {
      if (['url', 'sha512', 'size'].includes(key)) entry[key] = yamlScalar(raw)
    } else if (!indent.length) {
      inFiles = key === 'files'
      entry = undefined
      if (['version', 'releaseDate', 'path', 'sha512', 'size'].includes(key)) fields[key] = yamlScalar(raw)
    }
  }
  if (typeof fields.version !== 'string' || !semver(fields.version)) throw new Error('Invalid version in latest-mac.yml')
  if ((fields.path !== undefined && !validFilename(fields.path)) || files.some(file => !validFilename(file.url))) {
    throw new Error('Invalid asset filename in latest-mac.yml')
  }
  const zip = files.find(file => file.url.endsWith('.zip')) || (!files.length && fields.path?.endsWith('.zip') && {
    url: fields.path, sha512: fields.sha512, size: fields.size,
  })
  if (!zip) throw new Error('No ZIP asset in latest-mac.yml')
  const checksum = zip.sha512 ?? (zip.url === fields.path ? fields.sha512 : undefined)
  if (!validSHA512(checksum)) throw new Error('Invalid SHA-512 checksum in latest-mac.yml')
  const size = zip.size ?? (zip.url === fields.path ? fields.size : undefined)
  if (size !== undefined && (!/^\d+$/.test(size) || !Number.isSafeInteger(Number(size)) || Number(size) <= 0)) {
    throw new Error('Invalid ZIP size in latest-mac.yml')
  }
  return {
    version: fields.version, releaseDate: fields.releaseDate || '', files,
    path: zip.url, sha512: checksum, size: Number(size || 0),
  }
}

function trustedURL(value, base) {
  const url = new URL(value, base)
  if (url.protocol !== 'https:' || !trustedHosts.has(url.hostname) || url.port || url.username || url.password) {
    throw new Error('Untrusted macOS update URL')
  }
  return url
}

async function fetchUpdateAsset(fetch, url, signal) {
  let target = trustedURL(url)
  for (let redirects = 0; redirects <= 5; redirects++) {
    const response = await fetch(target.href, { redirect: 'manual', signal, headers: { 'User-Agent': 'SlimeBot-Desktop' } })
    if (response.ok) return response
    const location = response.headers.get('Location')
    await response.body?.cancel()
    if ([301, 302, 303, 307, 308].includes(response.status) && location) target = trustedURL(location, target)
    else throw new Error(`Could not fetch macOS update (HTTP ${response.status})`)
  }
  throw new Error('Too many redirects while fetching macOS update')
}

function resolveMacAppBundle(execPath, label = english, filesystem = fs) {
  const enclosingApp = value => /^(\/.*?\.app)(?=\/Contents(?:\/|$)|$)/.exec(path.posix.normalize(value || ''))?.[1] || ''
  const needsRelocation = value => value.startsWith('/Volumes/') || value.includes('/AppTranslocation/')
  const originalAppPath = enclosingApp(execPath)
  let appPath = originalAppPath
  if (originalAppPath) {
    try { appPath = enclosingApp(filesystem.realpathSync?.(originalAppPath)) || originalAppPath } catch {}
  }
  const relocateRequired = needsRelocation(originalAppPath) || needsRelocation(appPath)
  const reason = relocateRequired
    ? label('请先将 SlimeBot.app 移到“应用程序”文件夹，然后重新打开 SlimeBot。', 'Move SlimeBot.app to Applications, then reopen SlimeBot.')
    : appPath ? '' : label('无法找到当前 SlimeBot.app，请从发布页面手动安装。', 'The running SlimeBot.app could not be located. Install the update from Releases.')
  return { appPath, installable: Boolean(appPath && !relocateRequired), relocateRequired, reason }
}

function verifyInfoPlist(xml, version) {
  const read = key => {
    const matches = [...xml.matchAll(new RegExp(`<key>\\s*${key}\\s*</key>\\s*<string>([^<]*)</string>`, 'g'))]
    return matches.length === 1 ? matches[0][1].trim() : ''
  }
  if (!/<plist\b/.test(xml) || read('CFBundleIdentifier') !== bundleIdentifier || read('CFBundleShortVersionString') !== version) {
    throw new Error('The downloaded app bundle has an unexpected identifier or version (Info.plist)')
  }
}

// The copy is made next to the installed app, so the two renames stay atomic even across volumes.
const installScript = `#!/bin/sh
set -eu
pid=$1
app=$2
backup=$3
staged=$4
staging=$5
incoming="$backup.new"
attempt=0
while kill -0 "$pid" 2>/dev/null; do
  [ "$attempt" -lt 15 ] || exit 1
  /bin/sleep 1
  attempt=$((attempt + 1))
done
[ ! -e "$backup" ] && [ ! -L "$backup" ] || exit 1
uid=$(/usr/bin/stat -f %u "$staging")
/bin/mkdir -m 755 "$incoming"
trap '/bin/rm -rf "$incoming"' 0
/usr/bin/ditto "$staged" "$incoming"
/bin/mv "$app" "$backup"
if ! /bin/mv "$incoming" "$app"; then
  /bin/mv "$backup" "$app"
  exit 1
fi
trap - 0
/usr/bin/xattr -dr com.apple.quarantine "$app" 2>/dev/null || true
/bin/rm -rf "$backup" "$staging" || true
if [ "$(/usr/bin/id -u)" = 0 ] && [ "$uid" != 0 ]; then
  /bin/launchctl asuser "$uid" /usr/bin/sudo -n -u "#$uid" /usr/bin/open -n "$app"
else
  /usr/bin/open -n "$app"
fi
`

const elevatedLauncher = `on run argv
  set commandText to "/bin/sh"
  repeat with arg in argv
    set commandText to commandText & " " & quoted form of (contents of arg)
  end repeat
  do shell script (commandText & " </dev/null >/dev/null 2>&1 &") with administrator privileges
end run`

async function installAndRestart({ pid, appPath, stagedAppPath, stagingDir }, {
  filesystem = fs, run = promisify(execFile), spawnProcess = spawn, label = english,
} = {}) {
  if (!Number.isSafeInteger(pid) || pid <= 0 || !path.isAbsolute(appPath) || !path.isAbsolute(stagingDir) ||
    !path.isAbsolute(stagedAppPath) || stagedAppPath !== path.join(stagingDir, 'extracted', appName)) {
    throw new Error('Invalid macOS update installation paths')
  }
  const parent = path.dirname(appPath)
  const backupPath = path.join(parent, `.SlimeBot-update-${randomUUID()}.app`)
  const args = [String(pid), appPath, backupPath, stagedAppPath, stagingDir]
  let writable = true
  try {
    await filesystem.promises.access(parent, fs.constants.W_OK)
    await filesystem.promises.access(appPath, fs.constants.W_OK)
  } catch (error) {
    if (error.code !== 'EACCES' && error.code !== 'EPERM') throw error
    writable = false
  }
  if (writable) {
    await new Promise((resolve, reject) => {
      const child = spawnProcess('/bin/sh', ['-c', installScript, 'slimebot-update', ...args], { detached: true, stdio: 'ignore' })
      child.once('error', reject)
      child.once('spawn', () => { child.unref(); resolve() })
    })
    return
  }
  const scriptPath = path.join(stagingDir, 'install.sh')
  await filesystem.promises.writeFile(scriptPath, installScript, { mode: 0o600 })
  try {
    await run('/usr/bin/osascript', ['-e', elevatedLauncher, scriptPath, ...args])
  } catch (error) {
    if (error.code === -128 || /\(-128\)/.test(`${error.stderr || ''}\n${error.message || ''}`)) {
      throw new Error(label('已取消管理员授权，更新尚未安装。', 'Administrator authorization was canceled. The update was not installed.'))
    }
    throw error
  }
}

function createMacUpdater({
  currentVersion, execPath = process.execPath, tempDir = os.tmpdir(),
  filesystem = fs, fetch = globalThis.fetch, run = promisify(execFile), label = english, releaseNotes = async () => '',
} = {}) {
  const bundle = resolveMacAppBundle(execPath, label, filesystem)
  let available

  async function check() {
    const response = await fetchUpdateAsset(fetch, `${releaseBase}/latest/download/latest-mac.yml`, AbortSignal.timeout(45_000))
    const info = parseLatestMacYml(await response.text())
    const current = `v${currentVersion}`
    const latest = `v${info.version}`
    const updateAvailable = isNewer(semver(info.version), semver(currentVersion))
    const canApply = updateAvailable && bundle.installable
    available = canApply ? info : undefined
    let notes = ''
    if (updateAvailable) {
      try { notes = await releaseNotes(latest) } catch {}
    }
    return {
      current, latest, updateAvailable, canApply, reason: bundle.reason, manualHint: bundle.reason,
      releaseName: latest, releaseNotes: notes || '', releaseUrl: `${releaseBase}/tag/${latest}`,
      publishedAt: info.releaseDate, assetName: info.path,
    }
  }

  async function download(onProgress = () => {}) {
    const info = available
    if (!info) throw new Error(bundle.reason || label('没有可安装的更新', 'No update is available'))
    const root = path.join(tempDir, 'slimebot-update')
    await filesystem.promises.mkdir(root, { recursive: true, mode: 0o700 })
    const stagingDir = await filesystem.promises.mkdtemp(path.join(root, 'release-'))
    try {
      const zipPath = path.join(stagingDir, info.path)
      const url = `${releaseBase}/download/v${encodeURIComponent(info.version)}/${encodeURIComponent(info.path)}`
      const response = await fetchUpdateAsset(fetch, url, AbortSignal.timeout(30 * 60_000))
      const total = info.size || Number(response.headers.get('Content-Length')) || 0
      const hash = createHash('sha512')
      let transferred = 0
      const sizeError = () => new Error(label('下载大小与 macOS 更新清单不符。', 'The download size does not match the macOS update manifest.'))
      onProgress({ transferred, total, percent: 0 })
      await pipeline(response.body, async function* (source) {
        for await (const chunk of source) {
          transferred += chunk.byteLength
          if (info.size && transferred > info.size) throw sizeError()
          hash.update(chunk)
          onProgress({ transferred, total, percent: total ? Math.min(100, transferred / total * 100) : 0 })
          yield chunk
        }
      }, filesystem.createWriteStream(zipPath, { flags: 'wx', mode: 0o600 }))
      if (!timingSafeEqual(hash.digest(), Buffer.from(info.sha512, 'base64'))) {
        throw new Error(label('macOS 更新 SHA-512 校验失败。', 'macOS update SHA-512 checksum verification failed.'))
      }
      if (info.size && transferred !== info.size) throw sizeError()
      const extractDir = path.join(stagingDir, 'extracted')
      await run('/usr/bin/ditto', ['-xk', zipPath, extractDir])
      const stagedAppPath = path.join(extractDir, appName)
      const contents = path.join(stagedAppPath, 'Contents')
      const plist = path.join(contents, 'Info.plist')
      if (!(await filesystem.promises.lstat(stagedAppPath)).isDirectory() ||
        !(await filesystem.promises.lstat(contents)).isDirectory() || !(await filesystem.promises.lstat(plist)).isFile()) {
        throw new Error('Invalid macOS update bundle layout')
      }
      verifyInfoPlist(await filesystem.promises.readFile(plist, 'utf8'), info.version)
      await run('/usr/bin/codesign', ['--verify', '--deep', '--strict', stagedAppPath])
      await filesystem.promises.unlink(zipPath)
      return { appPath: bundle.appPath, stagedAppPath, stagingDir }
    } catch (error) {
      await filesystem.promises.rm(stagingDir, { recursive: true, force: true })
      throw error
    }
  }

  return { check, download }
}

module.exports = { createMacUpdater, fetchUpdateAsset, installAndRestart, parseLatestMacYml, resolveMacAppBundle, verifyInfoPlist }
