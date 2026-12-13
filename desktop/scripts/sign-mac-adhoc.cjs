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

  // Seal from the inside out. Preserve each Helper/framework's Info.plist
  // identifier and never follow framework aliases or links outside the app.
  function visit(directory) {
    for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
      const file = path.join(directory, entry.name)
      if (entry.isDirectory()) {
        visit(file)
        if (entry.name.endsWith('.app')) sign(file, ...runtime)
        else if (/\.(framework|xpc)$/.test(entry.name)) sign(file)
      } else if (entry.isFile() && isMachO(file)) {
        const suffix = path.relative(app, file).replace(/[^a-zA-Z0-9.-]+/g, '.')
        sign(file, '--identifier', identifier + '.' + suffix)
      }
    }
  }

  visit(path.join(app, 'Contents'))
  sign(app, '--identifier', identifier, ...runtime)
  codesign('--verify', '--deep', '--strict', app)
}

async function afterSign({ electronPlatformName, appOutDir, packager }) {
  if (electronPlatformName !== 'darwin' || process.env.CSC_LINK) return
  const { productFilename, id } = packager.appInfo
  signBundle(path.join(appOutDir, productFilename + '.app'), id)
}

module.exports = afterSign
module.exports.signBundle = signBundle
