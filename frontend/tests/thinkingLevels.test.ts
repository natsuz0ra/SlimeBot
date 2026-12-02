import assert from 'node:assert/strict'
import test from 'node:test'
import type { ThinkingCapability, ThinkingLevel } from '../src/types/settings'
import { buildThinkingOptions, fitThinkingLevel, fixedThinkingLabel, GRADED_THINKING_LEVELS, normalizeThinkingLevel, selectThinkingLevel, THINKING_LEVEL_ORDER } from '../src/utils/thinkingLevels'

const model = (mode: ThinkingCapability['mode'], levels?: ThinkingLevel[]): ThinkingCapability => ({
  mode, supported: mode !== 'none', canDisable: levels?.includes('off') ?? false, levels,
})

test('normalizes saved aliases and the complete effort scale', () => {
  assert.deepEqual(THINKING_LEVEL_ORDER.map(normalizeThinkingLevel), THINKING_LEVEL_ORDER)
  for (const [input, want] of [[' NONE ', 'off'], ['light', 'low'], ['default', 'medium'], ['EXTRA_HIGH', 'xhigh'], ['ultra', 'max']]) {
    assert.equal(normalizeThinkingLevel(input!), want)
  }
  assert.equal(normalizeThinkingLevel('constructor'), undefined)
})

test('fits model effort with upward ties and a separate off state', () => {
  const sparse = model('levels', ['off', 'low', 'high', 'max'])
  assert.equal(fitThinkingLevel('medium', sparse), 'high')
  assert.equal(fitThinkingLevel('xhigh', sparse), 'max')
  assert.equal(fitThinkingLevel('minimal', sparse), 'low')
  assert.equal(fitThinkingLevel('off', model('levels', ['low', 'high'])), 'low')
  assert.equal(fitThinkingLevel('off', sparse), 'off')
  assert.equal(fitThinkingLevel('ultra'), 'max')
})

test('uses the model controls and labels in effort pickers', () => {
  const t = (key: string) => key
  assert.deepEqual(buildThinkingOptions(undefined, t).map(option => option.value), THINKING_LEVEL_ORDER)
  assert.deepEqual(buildThinkingOptions(model('toggle'), t), [
    { value: 'off', label: 'thinkingOff' },
    { value: 'high', label: 'thinkingOn' },
  ])
  assert.deepEqual(buildThinkingOptions(model('none'), t), [])
  assert.deepEqual(buildThinkingOptions(model('always'), t), [])
  assert.equal(fixedThinkingLabel(model('always'), t), 'thinkingAlwaysOn')
  assert.equal(fixedThinkingLabel(model('none'), t), 'thinkingUnsupported')
  assert.equal(fitThinkingLevel('max', model('toggle')), 'high')
  assert.equal(fitThinkingLevel('max', model('always')), 'off')

  // Graded models expose the full Hermes canonical ladder and annotate clamped wire levels.
  const deepseek = model('levels', ['off', 'low', 'medium', 'high', 'max'])
  const deepseekOptions = buildThinkingOptions(deepseek, t)
  assert.deepEqual(deepseekOptions.map(option => option.value), THINKING_LEVEL_ORDER)
  assert.equal(deepseekOptions.find(option => option.value === 'medium')?.label, 'thinkingMedium')
  assert.equal(deepseekOptions.find(option => option.value === 'xhigh')?.label, 'thinkingXHigh (thinkingMax)')
  assert.equal(selectThinkingLevel('xhigh', deepseek), 'xhigh')

  const required = model('levels', ['low', 'medium', 'high', 'max'])
  assert.deepEqual(buildThinkingOptions(required, t).map(option => option.value), GRADED_THINKING_LEVELS)
  assert.equal(selectThinkingLevel('off', required), 'low')
})
