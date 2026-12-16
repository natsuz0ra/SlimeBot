const fs = require('node:fs')
const path = require('node:path')
const { execFileSync } = require('node:child_process')

// Both byte orders of Mach-O and universal binaries. Scripts and foreign native
// modules can also have executable bits or a .node suffix in app.asar.unpacked.
const magic = new Set(['feedface', 'feedfacf', 'cefaedfe', 'cffaedfe', 'cafebabe', 'cafebabf', 'bebafeca', 'bfbafeca'])

function isMachO(file) {
  const fd = fs.openSync(file, 'r')
  try {
    const header = Buffer.alloc(4)
    return fs.readSync(fd, header) === 4 && magic.has(header.toString('hex'))
  } finally {
    fs.closeSync(fd)
  }
}

function signBundle(app, identifier, run = execFileSync) {
  const codesign = (...args) => run('/usr/bin/codesign', args, { stdio: 'inherit' })
  const sign = (target, ...args) => codesign('--force', '--sign', '-', '--timestamp=none', ...args, target)
  const runtime = ['--options', 'runtime', '--entitlements', path.resolve(__dirname, '../resources/entitlements.mac.plist')]

  // Seal from the inside out: sign nested directories/subcomponents before
  // sibling Mach-O binaries (e.g. Electron Framework's Helpers/Libraries before
  // Versions/A/Electron Framework), and leave root Contents/MacOS to the final
  // bundle seal.
  const rootContents = path.join(app, 'Contents')
  function visit(directory) {
    const entries = fs.readdirSync(directory, { withFileTypes: true })
    const dirs = []
    const files = []
    for (const entry of entries) {
      if (entry.isDirectory()) dirs.push(entry)
      else if (entry.isFile()) files.push(entry)
    }
    for (const entry of dirs) {
      if (directory === rootContents && entry.name === 'MacOS') continue
      const file = path.join(directory, entry.name)
      visit(file)
      if (entry.name.endsWith('.app')) sign(file, ...runtime)
      else if (/\.(framework|xpc)$/.test(entry.name)) sign(file)
    }
    for (const entry of files) {
      const file = path.join(directory, entry.name)
      if (!isMachO(file)) continue
      const suffix = path.relative(app, file).replace(/[^a-zA-Z0-9.-]+/g, '.')
      sign(file, '--identifier', identifier + '.' + suffix)
    }
  }

  visit(rootContents)
  sign(app, '--identifier', identifier, '--requirements', `=designated => identifier "${identifier}"`, ...runtime)
  codesign('--verify', '--deep', '--strict', app)
}

async function afterSign({ electronPlatformName, appOutDir, packager }) {
  if (electronPlatformName !== 'darwin' || process.env.CSC_LINK) return
  const { productFilename, id } = packager.appInfo
  signBundle(path.join(appOutDir, productFilename + '.app'), id)
}

module.exports = afterSign
module.exports.signBundle = signBundle
