import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

import {
  canJumpToUsageSession,
  defaultUsageTimeRange,
  formatUsageRowLabel,
  resolveUsageTimeRange,
  usageTimeRanges,
} from '../src/utils/usageRange'
import type { UsageSummary } from '../src/api/usage'

function makeSummary(overrides: Partial<UsageSummary> = {}): UsageSummary {
  return {
    groupKey: 'k',
    requestCount: 1,
    inputTokens: 100,
    outputTokens: 50,
    cacheCreationInputTokens: 0,
    cacheReadInputTokens: 0,
    totalTokens: 150,
    ...overrides,
  }
}

test('usage filters default to today and handle a seven-day range across years', () => {
  assert.deepEqual(usageTimeRanges, ['today', '7d', '30d'])
  const now = new Date(2026, 0, 3, 14, 30)
  assert.deepEqual(resolveUsageTimeRange(defaultUsageTimeRange, now), {
    since: new Date(2026, 0, 3).toISOString(),
  })
  assert.deepEqual(resolveUsageTimeRange('7d', now), {
    since: new Date(2025, 11, 28).toISOString(),
  })
})

test('resolveUsageTimeRange computes local midnight boundaries for presets', () => {
  const now = new Date(2026, 10, 26, 14, 30, 0, 0)

  const today = resolveUsageTimeRange('today', now)
  assert.equal(today.since, new Date(2026, 10, 26, 0, 0, 0, 0).toISOString())

  const sevenDays = resolveUsageTimeRange('7d', now)
  assert.equal(sevenDays.since, new Date(2026, 10, 20, 0, 0, 0, 0).toISOString())

  const thirtyDays = resolveUsageTimeRange('30d', now)
  assert.equal(thirtyDays.since, new Date(2026, 9, 28, 0, 0, 0, 0).toISOString())
})

test('formatUsageRowLabel formats session, model, project, IM and deleted fallback labels', () => {
  const labels = { unclassified: '未分类', telegram: 'Telegram' }

  assert.equal(
    formatUsageRowLabel('session', makeSummary({ rootSessionId: 'abc-123', sessionName: '修复接口超时' }), labels),
    '修复接口超时',
  )
  assert.equal(
    formatUsageRowLabel('session', makeSummary({ rootSessionId: '12345678-1234-5678-9999-abcdef012345' }), labels),
    '12345678…',
  )
  assert.equal(
    formatUsageRowLabel('session', makeSummary({ rootSessionId: 'im-platform-session' }), labels),
    'Telegram',
  )
  assert.equal(
    formatUsageRowLabel('session', makeSummary({ rootSessionId: 'im-platform-session:slack' }), labels),
    'slack',
  )
  assert.equal(
    formatUsageRowLabel('model', makeSummary({ groupKey: 'cfg-uuid:gpt-5.4', modelConfigId: 'cfg-uuid', model: 'gpt-5.4' }), labels),
    'gpt-5.4',
  )
  assert.equal(
    formatUsageRowLabel('project', makeSummary({ workingDirectory: '/repo/slimebot' }), labels),
    '/repo/slimebot',
  )
  assert.equal(
    formatUsageRowLabel('project', makeSummary({ workingDirectory: '' }), labels),
    '未分类',
  )
})

test('canJumpToUsageSession only allows existing ordinary chat sessions', () => {
  assert.equal(canJumpToUsageSession(makeSummary({ rootSessionId: 's1', sessionExists: true, sessionKind: 'chat' })), true)
  assert.equal(canJumpToUsageSession(makeSummary({ rootSessionId: 's1', sessionExists: true })), true)
  assert.equal(canJumpToUsageSession(makeSummary({ rootSessionId: 's1', sessionExists: false, sessionKind: 'chat' })), false)
  assert.equal(canJumpToUsageSession(makeSummary({ rootSessionId: 's1', sessionExists: true, sessionKind: 'task_run' })), false)
})

test('usage filter buttons keep labels vertically centered with the shared control label', () => {
  const source = readFileSync(new URL('../src/components/settings/SettingsUsageTab.vue', import.meta.url), 'utf8')
  assert.match(source, /<span class="control-label">/)
  const rule = source.match(/\.usage-btn-group button\s*\{([^}]+)\}/)?.[1] ?? ''
  assert.match(rule, /display:\s*inline-flex/)
  assert.match(rule, /align-items:\s*center/)
  assert.match(rule, /justify-content:\s*center/)
  assert.match(rule, /min-height:\s*30px/)
  assert.match(rule, /padding-block:\s*0/)
})
