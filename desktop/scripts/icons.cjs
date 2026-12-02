const { readFileSync, writeFileSync, mkdirSync, mkdtempSync, rmSync } = require('node:fs')
const { execFileSync } = require('node:child_process')
const { tmpdir } = require('node:os')
const path = require('node:path')
const { Resvg } = require('@resvg/resvg-js')

const root = path.resolve(__dirname, '../..')
const output = path.resolve(__dirname, '../resources')
const appSvg = readFileSync(path.join(root, 'frontend/public/slime-icon.svg'))
mkdirSync(output, { recursive: true })

function render(svg, size) {
  return new Resvg(svg, { fitTo: { mode: 'width', value: size } }).render().asPng()
}

const trayColorSvg = Buffer.from(
  appSvg
    .toString('utf8')
    .replace('viewBox="0 0 100 100"', 'viewBox="11 10 78 78"')
    .replace(/<ellipse[^>]*filter="url\(#slimeShadow\)"[^>]*\/>/, ''),
)

const taskbarSvg = Buffer.from(appSvg.toString('utf8').replace('viewBox="0 0 100 100"', 'viewBox="8 7 84 84"'))
writeFileSync(path.join(output, 'icon.png'), render(taskbarSvg, 1024))
writeFileSync(path.join(output, 'tray.png'), render(trayColorSvg, 64))
const traySvg = readFileSync(path.join(output, 'trayTemplate.svg'))
writeFileSync(path.join(output, 'trayTemplate.png'), render(traySvg, 22))
writeFileSync(path.join(output, 'trayTemplate@2x.png'), render(traySvg, 44))

function trayMenuSvg(paths, color) {
  return Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="${color}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${paths}</svg>`)
}
const openPaths = '<rect x="3" y="4" width="18" height="16" rx="3"/><path d="M3 9h18"/><path d="M9 15l3-3 3 3"/>'
const quitPaths = '<path d="M12 3v9"/><path d="M18.36 6.64a9 9 0 1 1-12.73 0"/>'
writeFileSync(path.join(output, 'tray-open-dark.png'), render(trayMenuSvg(openPaths, '#27272a'), 32))
writeFileSync(path.join(output, 'tray-open-light.png'), render(trayMenuSvg(openPaths, '#f4f4f5'), 32))
writeFileSync(path.join(output, 'tray-quit-dark.png'), render(trayMenuSvg(quitPaths, '#dc2626'), 32))
writeFileSync(path.join(output, 'tray-quit-light.png'), render(trayMenuSvg(quitPaths, '#f87171'), 32))

const sizes = [16, 24, 32, 48, 64, 256]
const images = sizes.map(size => render(taskbarSvg, size))
const header = Buffer.alloc(6 + sizes.length * 16)
header.writeUInt16LE(1, 2)
header.writeUInt16LE(sizes.length, 4)
let offset = header.length
for (let i = 0; i < sizes.length; i++) {
  const entry = 6 + i * 16
  header.writeUInt8(sizes[i] === 256 ? 0 : sizes[i], entry)
  header.writeUInt8(sizes[i] === 256 ? 0 : sizes[i], entry + 1)
  header.writeUInt16LE(1, entry + 4)
  header.writeUInt16LE(32, entry + 6)
  header.writeUInt32LE(images[i].length, entry + 8)
  header.writeUInt32LE(offset, entry + 12)
  offset += images[i].length
}
writeFileSync(path.join(output, 'icon.ico'), Buffer.concat([header, ...images]))

if (process.platform === 'darwin') {
  const temp = mkdtempSync(path.join(tmpdir(), 'slimebot-icon-'))
  const iconset = path.join(temp, 'SlimeBot.iconset')
  mkdirSync(iconset)
  for (const size of [16, 32, 128, 256, 512]) {
    writeFileSync(path.join(iconset, `icon_${size}x${size}.png`), render(appSvg, size))
    writeFileSync(path.join(iconset, `icon_${size}x${size}@2x.png`), render(appSvg, size * 2))
  }
  execFileSync('iconutil', ['-c', 'icns', '-o', path.join(output, 'icon.icns'), iconset])
  rmSync(temp, { recursive: true, force: true })
}
