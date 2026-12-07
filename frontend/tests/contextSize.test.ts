import assert from 'node:assert/strict'
import test from 'node:test'
import { createServer } from 'vite'
import { i18n } from '../src/i18n'
import {
  CONTEXT_SIZE_DEFAULT,
  CONTEXT_SIZE_MAX,
  CONTEXT_SIZE_MIN,
  clampContextSize,
  contextSizeToSlider,
  contextUsageTone,
  formatCompactNumber,
  formatContextSize,
  formatContextTokenCount,
  sliderToContextSize,
} from '../src/utils/contextSize'

test('manual context compaction uses a two-minute timeout', async t => {
  const server = await createServer({ server: { middlewareMode: true, ws: false }, appType: 'custom' })
  t.after(() => server.close())
  const { apiClient } = await server.ssrLoadModule('/src/api/client.ts') as typeof import('../src/api/client')
  const { sessionAPI } = await server.ssrLoadModule('/src/api/chat.ts') as typeof import('../src/api/chat')
  const response = { sessionId: 'a', compacted: true }
  apiClient.defaults.adapter = async config => {
    assert.equal(config.method, 'post')
    assert.equal(config.url, '/api/sessions/a/context/compact')
    assert.deepEqual(JSON.parse(config.data), { modelId: 'model' })
    assert.equal(config.timeout, 120_000)
    return { data: response, status: 200, statusText: 'OK', headers: {}, config }
  }
  assert.deepEqual(await sessionAPI.compactContext('a', 'model'), response)
  assert.equal(apiClient.defaults.timeout, 15_000)
})

test('context compaction copy uses consistent terminology in both locales', () => {
  const chinese = i18n.global.getLocaleMessage('zh-CN')
  const english = i18n.global.getLocaleMessage('en-US')
  for (const [key, value] of Object.entries(chinese)) {
    if (key.startsWith('context') && typeof value === 'string') assert.doesNotMatch(value, /整理/, key)
  }
  for (const [key, value] of Object.entries(english)) {
    if (key.startsWith('context') && typeof value === 'string') assert.doesNotMatch(value, /organiz/i, key)
  }
  assert.equal(chinese.contextCompactingActivity, '正在压缩上下文')
  assert.equal(chinese.contextCompactedActivity, '已完成上下文压缩')
  assert.equal(english.contextCompactingActivity, 'Compacting context')
  assert.equal(english.contextCompactedActivity, 'Context compaction completed')
})

test('clampContextSize keeps values in the supported range', () => {
  assert.equal(clampContextSize(4_000), CONTEXT_SIZE_MIN)
  assert.equal(clampContextSize(2_000_000), CONTEXT_SIZE_MAX)
  assert.equal(clampContextSize('bad'), CONTEXT_SIZE_DEFAULT)
  assert.equal(clampContextSize('128000'), 128_000)
})

test('formatContextSize renders compact labels', () => {
  assert.equal(formatContextSize(8_000), '8K')
  assert.equal(formatContextSize(128_000), '128K')
  assert.equal(formatContextSize(131_072), '128K')
  assert.equal(formatContextSize(262_144), '256K')
  assert.equal(formatContextSize(1_000_000), '1M')
  assert.equal(formatContextSize(1_048_576), '1M')
  assert.equal(formatContextSize(1_047_576), '1M')
  assert.equal(formatContextSize(1_500_000), '1.5M')
  assert.equal(formatContextSize(2_000_000), '2M')
})

test('formatCompactNumber and formatContextTokenCount render K, M and B units', () => {
  assert.equal(formatContextTokenCount(987), '987')
  assert.equal(formatContextTokenCount(23_700), '23.7K')
  assert.equal(formatContextTokenCount(1_240_000), '1.2M')
  assert.equal(formatCompactNumber(1_000_000), '1M')
  assert.equal(formatCompactNumber(1_250_000_000), '1.3B')
})

test('contextUsageTone maps usage percent to visual states', () => {
  assert.equal(contextUsageTone(69), 'normal')
  assert.equal(contextUsageTone(70), 'warning')
  assert.equal(contextUsageTone(89), 'warning')
  assert.equal(contextUsageTone(90), 'danger')
})

test('context size slider round trips through logarithmic mapping', () => {
  assert.equal(contextSizeToSlider(CONTEXT_SIZE_MIN), 0)
  assert.equal(contextSizeToSlider(CONTEXT_SIZE_MAX), 100)

  const roundTrip = sliderToContextSize(contextSizeToSlider(128_000))
  assert.ok(Math.abs(roundTrip - 128_000) < 8_000)
})
