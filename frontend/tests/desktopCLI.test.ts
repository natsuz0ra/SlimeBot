import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { compile, createSSRApp, h } from 'vue'
import { parse } from 'vue/compiler-sfc'
import { renderToString } from 'vue/server-renderer'
import { i18n } from '../src/i18n'
import type { DesktopCLI, MacCLIStatus } from '../src/types/desktopCLI'

const source = readFileSync(new URL('../src/components/settings/SettingsBasicTab.vue', import.meta.url), 'utf8').replaceAll('\r\n', '\n')
const template = parse(source).descriptor.template!.content
const cliStart = template.indexOf('<div v-if="isMacDesktop"')
const cliEnd = template.indexOf('\n      </div>\n    </section>', cliStart)
const render = compile(template.slice(cliStart, cliEnd))

async function renderCLI(status?: MacCLIStatus['status'], action?: keyof DesktopCLI, isMacDesktop = true) {
  const english = i18n.global.getLocaleMessage('en-US') as Record<string, string>
  const app = createSSRApp({
    setup: () => ({
      isMacDesktop,
      cliStatus: status && { status, supported: true },
      cliAction: action,
      cliPath: status === 'installed' ? '/Users/cli/.local/bin/slimebot' : '',
      cliHint: status === 'installed' ? english.basicCliShellReload.replace('{path}', '/Users/cli/.zshrc') : '',
      t: (key: string) => english[key],
      manageCLI() {},
    }),
    render,
  })
  app.component('LoadingSpinner', { render: () => h('i', { 'data-spinner': '' }) })
  return renderToString(app)
}

test('CLI controls render only on macOS desktops inside Execution and terminal', async () => {
  assert.ok(template.indexOf('basic-execution-heading') < cliStart && cliStart < cliEnd)
  assert.doesNotMatch(await renderCLI('not_installed', undefined, false), /Command-line tool|Install to PATH/)
  assert.match(await renderCLI('not_installed'), /Command-line tool \(slimebot\)/)
  assert.match(source, /desktopPlatform === 'darwin' && Boolean\(desktopCLI\)/)
})

test('CLI statuses offer the requested actions and pass paths through the shared layout', async () => {
  const missing = await renderCLI('not_installed')
  assert.match(missing, /cli-status-not_installed[\s\S]*Install to PATH/)
  assert.doesNotMatch(missing, /Uninstall|Recheck/)

  const installed = await renderCLI('installed')
  assert.match(installed, /cli-status-installed/)
  assert.match(installed, /<code class="break-all font-mono">\/Users\/cli\/\.local\/bin\/slimebot<\/code>/)
  assert.match(installed, /reload \/Users\/cli\/\.zshrc/)
  assert.match(installed, /Uninstall/)
  assert.doesNotMatch(installed, /Install to PATH/)

  const stale = await renderCLI('stale')
  assert.match(stale, /cli-status-stale[\s\S]*Repair path[\s\S]*Uninstall/)
  const moved = await renderCLI('relocate_required')
  assert.match(moved, /cli-status-relocate_required[\s\S]*<button[^>]* disabled[^>]*>[\s\S]*Install to PATH[\s\S]*Recheck/)
  const conflict = await renderCLI('conflict')
  assert.match(conflict, /cli-status-conflict[\s\S]*Recheck/)
  assert.doesNotMatch(conflict, /Install to PATH|Repair path|Uninstall/)
})

test('CLI actions disable controls and show activity while a request is pending', async () => {
  for (const [status, action] of [['stale', 'install'], ['installed', 'uninstall'], ['conflict', 'status']] as const) {
    const busy = await renderCLI(status, action)
    assert.match(busy, /aria-busy="true"/)
    assert.match(busy, /<button[^>]* disabled[^>]*>[\s\S]*data-spinner/)
  }
  assert.match(source, /toast\.success\(t\('basicCliInstallSuccess'\)\)/)
  assert.match(source, /toast\.success\(t\('basicCliUninstallSuccess'\)\)/)
  assert.match(source, /toast\.error\(t\(errorKey\)\)/)
})

test('every CLI message is available in Chinese and English', () => {
  const chinese = i18n.global.getLocaleMessage('zh-CN') as Record<string, string>
  const english = i18n.global.getLocaleMessage('en-US') as Record<string, string>
  const keys = Object.keys(english).filter(key => key.startsWith('basicCli'))
  assert.ok(keys.length > 0)
  for (const key of keys) {
    assert.ok(chinese[key] && english[key], key)
    assert.notEqual(chinese[key], english[key], key)
  }
})
