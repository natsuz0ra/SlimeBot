import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import assert from 'node:assert/strict'
import { providerProtocolLabels } from '../src/utils/providerPresets.ts'

const projectRoot = resolve(import.meta.dirname, '..')

test('settings provider cards show protocol badges separately from provider names', () => {
  const source = readFileSync(resolve(projectRoot, 'src/components/settings/SettingsLLMTab.vue'), 'utf8')

  assert.deepEqual(providerProtocolLabels, {
    openai: 'providerOpenAI',
    anthropic: 'providerAnthropic',
    deepseek: 'providerDeepSeek',
    gemini: 'providerGemini',
  })
  assert.match(source, /protocolLabel\(provider\.protocol\)/)
  assert.match(source, /llm-protocol-badge/)
  assert.match(source, /provider\.name/)
})
