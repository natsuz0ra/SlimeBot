import assert from 'node:assert/strict'
import test from 'node:test'
import { createMessagePlatformThinkingOptions } from '../src/utils/messagePlatformSettings'

test('createMessagePlatformThinkingOptions returns the supported thinking levels in UI order', () => {
  const got = createMessagePlatformThinkingOptions((key) => key)

  assert.deepEqual(got, [
    { value: 'off', label: 'thinkingOff' },
    { value: 'minimal', label: 'thinkingMinimal' },
    { value: 'low', label: 'thinkingLow' },
    { value: 'medium', label: 'thinkingMedium' },
    { value: 'high', label: 'thinkingHigh' },
    { value: 'xhigh', label: 'thinkingXHigh' },
    { value: 'max', label: 'thinkingMax' },
  ])
})
