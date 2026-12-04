import assert from 'node:assert/strict'
import test from 'node:test'
import { computerDoctorSummary, computerElementLimit, computerHeroState, computerProgress, formatComputerBytes } from '../src/utils/computerUse'
import type { ComputerUseStatus } from '../src/types/computerUse'

const missing: ComputerUseStatus = {
  config: { maxElements: 200, noOverlay: true, telemetry: false },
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

test('excludes skipped diagnostics from the actionable total and clamps the saved element limit', () => {
  assert.deepEqual(computerDoctorSummary([
    { name: 'binary', status: 'pass' }, { name: 'permissions', status: 'warn' },
    { name: 'desktop', status: 'fail' }, { name: 'tcc', status: 'skip' },
  ]), { passed: 1, total: 3, actionNeeded: 2 })
  assert.equal(computerElementLimit(800), 500)
  assert.equal(computerElementLimit(20), 50)
  assert.equal(computerElementLimit(NaN), 200)
})
