import test from 'node:test'
import assert from 'node:assert/strict'
import { groupedModelOptions } from '../src/utils/modelSelectOptions.ts'
import type { LLMConfig } from '../src/types/settings.ts'

test('model choices group by provider and carry provider branding', () => {
  const models = [
    { id: 'b2', providerId: 'b', providerName: 'Beta', provider: 'openai', name: 'Zeta' },
    { id: 'a1', providerId: 'a', providerName: 'Alpha', provider: 'gemini', providerIcon: 'gemini-color', name: 'Prime' },
    { id: 'b1', providerId: 'b', providerName: 'Beta', provider: 'openai', name: 'Atlas' },
  ] as LLMConfig[]

  assert.deepEqual(groupedModelOptions(models), [
    { value: 'a1', label: 'Prime', group: 'Alpha', icon: 'gemini-color', groupIcon: 'gemini-color', providerProtocol: 'gemini' },
    { value: 'b1', label: 'Atlas', group: 'Beta', icon: undefined, groupIcon: undefined, providerProtocol: 'openai' },
    { value: 'b2', label: 'Zeta', group: 'Beta', icon: undefined, groupIcon: undefined, providerProtocol: 'openai' },
  ])
  assert.equal(models[0]?.id, 'b2')
})
