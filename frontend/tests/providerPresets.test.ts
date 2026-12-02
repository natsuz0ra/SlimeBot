import test from 'node:test'
import assert from 'node:assert/strict'
import type { ProviderPreset } from '../src/types/settings.ts'
import { allProviderIcons, resolveProviderIcon } from '../src/utils/providerIcons.ts'
import { createProviderForm, customProviderProtocols, hasFixedAnthropicAuth, matchesProviderPreset, providerConnection } from '../src/utils/providerPresets.ts'

const preset: ProviderPreset = {
  id: 'volcengine', name: 'Volcengine Ark', icon: 'volcengine-color', kind: 'vendor', protocol: 'openai',
  endpoints: { openai: 'https://example.com/coding/v3' }, note: 'Coding / Agent Plan',
  regions: [
    { id: 'coding', name: 'Coding Plan', endpoints: { openai: 'https://example.com/coding/v3', anthropic: 'https://example.com/coding' } },
    { id: 'api', name: 'Pay as you go', endpoints: { openai: 'https://example.com/v3' } },
  ],
}

test('provider forms prefill a preset and follow region/protocol changes', () => {
  const form = createProviderForm(preset)
  assert.equal(form.regionId, 'coding')
  assert.equal(form.presetId, 'volcengine')
  assert.equal(form.icon, 'volcengine-color')
  assert.equal(form.apiKey, '')
  assert.deepEqual(providerConnection(preset, 'coding', 'anthropic'), {
    regionId: 'coding', protocol: 'anthropic', baseUrl: 'https://example.com/coding',
  })
  assert.deepEqual(providerConnection(preset, 'api', 'anthropic'), {
    regionId: 'api', protocol: 'openai', baseUrl: 'https://example.com/v3',
  })
  assert.equal(createProviderForm().presetId, '')
  assert.equal(matchesProviderPreset(preset, '火山 coding'), true)
  assert.equal(matchesProviderPreset(preset, '中转'), false)
})

test('fixed Anthropic auth uses the actual host and AWS preset', () => {
  assert.equal(hasFixedAnthropicAuth('', 'https://api.anthropic.com/v1'), true)
  assert.equal(hasFixedAnthropicAuth('', 'https://api.anthropic.com.example.com'), false)
  assert.equal(hasFixedAnthropicAuth('bedrock', 'https://proxy.example.com'), true)
})

test('provider assets distinguish monochrome masks, color SVGs, and tiles', () => {
  assert.deepEqual(allProviderIcons({ presets: [preset], moreIcons: ['openai', 'volcengine-color'] }), ['openai', 'volcengine-color'])
  assert.deepEqual(resolveProviderIcon('openai', 'openai', new Set()), {
    name: 'openai', path: '/provider-icons/openai.svg', mask: true, tile: false,
  })
  assert.deepEqual(resolveProviderIcon('mlx-serve', undefined, new Set()), {
    name: 'mlx-serve', path: '/provider-icons/mlx-serve.png', mask: false, tile: true,
  })
  assert.deepEqual(customProviderProtocols, ['openai', 'anthropic', 'gemini'])
  assert.equal(resolveProviderIcon('', 'openai', new Set())?.name, 'openai')
  assert.equal(resolveProviderIcon('../outside', 'gemini', new Set())?.name, 'gemini-color')
  assert.equal(resolveProviderIcon('custom', 'gemini', new Set(['custom']))?.mask, false)
  assert.equal(resolveProviderIcon('custom', 'gemini', new Set(['custom', 'gemini-color'])), undefined)
})
