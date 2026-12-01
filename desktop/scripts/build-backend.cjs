const { execFileSync } = require('node:child_process')
const { chmodSync, cpSync, existsSync, mkdirSync, rmSync, writeFileSync } = require('node:fs')
const path = require('node:path')

const root = path.resolve(__dirname, '../..')
const desktop = path.resolve(__dirname, '..')
const output = path.join(desktop, 'build')
const version = require('../package.json').version
const prepareRipgrep = require('./prepare-ripgrep.cjs')

function run(command, args, options = {}) {
  execFileSync(command, args, { cwd: root, stdio: 'inherit', ...options })
}

mkdirSync(output, { recursive: true })
if (!process.env.npm_execpath) throw new Error('Run this script through npm')
run(process.execPath, [process.env.npm_execpath, '--prefix', 'frontend', 'run', 'build'])

function stageCLIBundle() {
  const cliDir = path.join(root, 'cli')
  const cliEntry = path.join(cliDir, 'cli.cjs')
  const cliDist = path.join(cliDir, 'dist')
  const cliBundle = path.join(cliDist, 'index.js')
  if (existsSync(path.join(cliDir, 'node_modules'))) {
    run(process.execPath, [process.env.npm_execpath, '--prefix', 'cli', 'run', 'build'])
  } else if (!existsSync(cliBundle)) {
    throw new Error('Missing cli/dist/index.js and cli/node_modules. Run `npm --prefix cli/packages/ink ci && npm --prefix cli ci` first.')
  }
  if (!existsSync(cliEntry) || !existsSync(cliBundle)) {
    throw new Error('CLI build did not produce cli/cli.cjs and cli/dist/index.js')
  }
  const destCliDir = path.join(output, 'cli')
  rmSync(destCliDir, { recursive: true, force: true })
  mkdirSync(destCliDir, { recursive: true })
  cpSync(cliEntry, path.join(destCliDir, 'cli.cjs'))
  cpSync(cliDist, path.join(destCliDir, 'dist'), { recursive: true })

  if (process.platform === 'win32') {
    writeFileSync(path.join(output, 'slimebot-cli.cmd'), '@echo off\r\n"%~dp0slimebot.exe" cli %*\r\n')
  } else {
    const wrapperPath = path.join(output, 'slimebot-cli')
    writeFileSync(wrapperPath, '#!/usr/bin/env sh\nexec "$(dirname "$0")/slimebot" cli "$@"\n')
    chmodSync(wrapperPath, 0o755)
  }
}

stageCLIBundle()

function build(goos, goarch, dest) {
  rmSync(dest, { force: true })
  run('go', ['build', '-trimpath', '-ldflags', `-s -w -X slimebot/internal/version.Version=v${version}`, '-o', dest, './cmd/server'], {
    env: { ...process.env, GOOS: goos, GOARCH: goarch, CGO_ENABLED: '0' },
  })
}

if (process.platform === 'darwin' && process.env.SLIMEBOT_DESKTOP_UNIVERSAL === '1') {
  const arm64 = path.join(output, 'slimebot-arm64')
  const amd64 = path.join(output, 'slimebot-amd64')
  build('darwin', 'arm64', arm64)
  build('darwin', 'amd64', amd64)
  const universal = path.join(output, 'slimebot')
  rmSync(universal, { force: true })
  run('lipo', ['-create', '-output', universal, arm64, amd64])
  prepareRipgrep(output, 'darwin', 'arm64')
  prepareRipgrep(output, 'darwin', 'amd64')
} else {
  const goos = process.platform === 'win32' ? 'windows' : process.platform === 'darwin' ? 'darwin' : 'linux'
  const goarch = process.arch === 'arm64' ? 'arm64' : 'amd64'
  build(goos, goarch, path.join(output, process.platform === 'win32' ? 'slimebot.exe' : 'slimebot'))
  prepareRipgrep(output, goos, goarch)
}
