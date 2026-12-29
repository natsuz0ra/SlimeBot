import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { computerDoctorSummary, computerHeroState, computerProgress, formatComputerBytes } from '../src/utils/computerUse'
import type { ComputerUseStatus } from '../src/types/computerUse'

const missing: ComputerUseStatus = {
  config: { noOverlay: true, telemetry: false },
  installed: false,
  managedInstalled: false,
  running: false,
  install: { active: false, stage: 'idle', downloadedBytes: 0, totalBytes: 0 },
}

test('exposes the driver lifecycle actions for missing, active, ready, failed and update states', () => {
  const ready = { ...missing, installed: true, managedInstalled: true, version: '0.71.0' }
  assert.deepEqual(computerHeroState(missing), { tone: 'neutral', action: 'install', label: 'missing' })
  assert.equal(computerHeroState(ready).action, 'refresh')
  assert.equal(computerHeroState({ ...ready, update: { version: '0.73.0', available: true } }).action, 'update')
  assert.equal(computerHeroState({ ...ready, install: { ...ready.install, active: true } }).action, 'cancel')
  assert.equal(computerHeroState({ ...missing, install: { ...missing.install, stage: 'failed' } }).tone, 'danger')
})

test('reports byte progress and uses an indeterminate bar until download size is known', () => {
  assert.equal(computerProgress({ ...missing.install, stage: 'resolving' }), undefined)
  assert.equal(computerProgress({ ...missing.install, stage: 'downloading' }), undefined)
  assert.equal(computerProgress({ ...missing.install, stage: 'downloading', downloadedBytes: 25, totalBytes: 100 }), 25)
  assert.equal(computerProgress({ ...missing.install, stage: 'validating' }), 100)
  assert.equal(formatComputerBytes(1536), '1.5 KiB')
})

test('keeps uninstall beside doctor and centers the installed status label', () => {
  const view = readFileSync(new URL('../src/components/settings/SettingsComputerUseTab.vue', import.meta.url), 'utf8')
  const actions = view.match(/<div class="computer-action-group">([\s\S]*?)<\/div>/)?.[1] ?? ''
  const doctor = actions.indexOf('@click="runDoctor"')
  const uninstall = actions.indexOf('@click="confirmUninstall = true"')
  assert.ok(doctor >= 0 && uninstall > doctor)
  assert.match(view, /class="computer-pill computer-status"/)
  assert.equal(actions.match(/class="control-label"/g)?.length, 3)
  assert.match(view, /class="control-label">{{ t\(`computerUse\.labels\./)
  assert.match(view, /class="control-label">{{ t\('computerUse\.release'\)/)
  assert.match(view, /\.computer-status \{[\s\S]*?height: 32px;[\s\S]*?line-height: 1;/)
  const css = readFileSync(new URL('../src/styles/components.css', import.meta.url), 'utf8')
  assert.match(css, /\.control-label\s*\{[^}]*text-box: trim-both cap alphabetic;/)
})

test('excludes skipped diagnostics from the actionable total', () => {
  assert.deepEqual(computerDoctorSummary([
    { name: 'binary', status: 'pass' }, { name: 'permissions', status: 'warn' },
    { name: 'desktop', status: 'fail' }, { name: 'tcc', status: 'skip' },
  ]), { passed: 1, total: 3, actionNeeded: 2 })
})
