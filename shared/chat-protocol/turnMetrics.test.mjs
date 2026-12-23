import assert from 'node:assert/strict'
import test from 'node:test'
import { finishTurnMetrics, liveTurnMetrics, pauseTurnMetrics, startTurnMetrics, trackTurnOutput } from './turnMetrics.js'

test('starts with nonempty output, samples a sliding window and freezes across pauses', () => {
  let state = startTurnMetrics(1_000)
  assert.equal(trackTurnOutput(state, '', 1_100), state)
  state = trackTurnOutput(state, '想法', 1_400)
  state = trackTurnOutput(state, '12345678', 1_900)
  assert.deepEqual(liveTurnMetrics(state), { ttftMs: 400, tokensPerSecond: 4 })
  state = pauseTurnMetrics(state, 2_000)
  assert.equal(pauseTurnMetrics(state, 11_900), state)
  state = trackTurnOutput(state, '继续', 12_000)
  const final = finishTurnMetrics(state, 12_400)
  assert.equal(final?.generationMs, 1_000)
  assert.equal(final?.outputTokens, 6)
  assert.equal(final?.tokensPerSecond, 6)
  assert.equal(final?.ttftMs, 400)
})

test('uses exact completion metrics and supports providers that omit usage', () => {
  const state = trackTurnOutput(startTurnMetrics(0), 'first', 500)
  const exact = { ttftMs: 250, generationMs: 400, outputTokens: 10, tokensPerSecond: 25 }
  assert.deepEqual(finishTurnMetrics(state, 1_000, exact), exact)
  assert.deepEqual(finishTurnMetrics(state, 1_000, { ttftMs: 250 }),
    { ttftMs: 250, generationMs: 500, outputTokens: 2, tokensPerSecond: 4 })
  assert.equal(finishTurnMetrics(startTurnMetrics(0), 1_000), undefined)
})
