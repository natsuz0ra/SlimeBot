import test from 'node:test'
import assert from 'node:assert/strict'
import type { SelectOption } from '../src/components/ui/AppSelect.vue'
import {
  composerModelTriggerLabels,
  defaultComposerModelFilter,
  FAVORITE_MODEL_IDS_KEY,
  FAVORITES_FILTER,
  filterComposerModels,
  formatComposerModelShortcut,
  groupComposerModels,
  readFavoriteModelIds,
  resolveComposerModelShortcut,
  saveFavoriteModelIds,
  toggleFavoriteModelId,
} from '../src/utils/composerModelMenu.ts'

const labels = { local: 'Local models', external: 'External ACP agents' }
const options: SelectOption[] = [
  { value: 'neon-4', label: '4 Neon', group: 'OpenAI', groupIcon: 'openai', providerProtocol: 'openai' },
  { value: 'sonnet', label: 'Sonnet', group: 'Anthropic', icon: 'claude', providerProtocol: 'anthropic' },
  { value: 'acp:codex', label: 'Codex', group: 'External ACP agents' },
  { value: 'neon-mini', label: 'Neon Mini', group: 'OpenAI', providerProtocol: 'openai' },
  { value: 'acp:claude', label: 'Claude Code' },
  { value: 'custom', label: 'Custom' },
]
const groups = groupComposerModels(options, labels)

test('groups providers in first-appearance order and retains their icons, protocols, and models', () => {
  assert.deepEqual(groups, [
    { key: 'provider:OpenAI', label: 'OpenAI', icon: 'openai', protocol: 'openai', external: false, models: [options[0], options[3]] },
    { key: 'provider:Anthropic', label: 'Anthropic', icon: 'claude', protocol: 'anthropic', external: false, models: [options[1]] },
    { key: 'acp', label: 'External ACP agents', icon: undefined, protocol: undefined, external: true, models: [options[2], options[4]] },
    { key: 'provider:', label: 'Local models', icon: undefined, protocol: undefined, external: false, models: [options[5]] },
  ])

  const [provider, acp] = groupComposerModels([
    { value: 'first', label: 'First', group: 'Custom' },
    { value: 'second', label: 'Second', group: 'Custom', groupIcon: 'gemini', providerProtocol: 'gemini' },
    { value: 'acp:agent', label: 'Agent' },
  ], labels)
  assert.equal(provider?.icon, 'gemini')
  assert.equal(provider?.protocol, 'gemini')
  assert.equal(acp?.label, labels.external)
})

test('defaults to the selected provider, available favorites, or the first provider', () => {
  const favorites = new Set(['sonnet', 'stale'])
  assert.equal(defaultComposerModelFilter(groups, 'neon-mini', favorites), 'provider:OpenAI')
  assert.equal(defaultComposerModelFilter(groups, 'acp:codex', favorites), 'acp')
  assert.equal(defaultComposerModelFilter(groups, '', favorites), FAVORITES_FILTER)
  assert.equal(defaultComposerModelFilter(groups, '', new Set(['stale'])), 'provider:OpenAI')
  assert.equal(defaultComposerModelFilter([], '', favorites), FAVORITES_FILTER)
})

test('filters the active provider or favorites and searches all providers by model or group name', () => {
  const favorites = new Set(['stale', 'acp:codex', 'neon-mini'])
  const filtered = (filter: string, query = '') => filterComposerModels(groups, filter, favorites, query).map(option => option.value)

  assert.deepEqual(filtered('provider:OpenAI', '  '), ['neon-4', 'neon-mini'])
  assert.deepEqual(filtered(FAVORITES_FILTER), ['neon-mini', 'acp:codex'])
  assert.deepEqual(filtered('absent'), [])
  assert.deepEqual(filtered(FAVORITES_FILTER, '  nEoN  '), ['neon-4', 'neon-mini'])
  assert.deepEqual(filtered('provider:OpenAI', 'aNtHrOpIc'), ['sonnet'])
  assert.deepEqual(filtered('provider:OpenAI', 'external acp'), ['acp:codex', 'acp:claude'])
  assert.deepEqual(filtered(FAVORITES_FILTER, 'cOdEx'), ['acp:codex'])
  assert.deepEqual(filtered(FAVORITES_FILTER, 'no result'), [])
})

test('toggles favorite IDs in insertion order and persists valid IDs without deleting stale entries', () => {
  const values = new Map<string, string>()
  const storage = {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => { values.set(key, value) },
  }
  assert.deepEqual(readFavoriteModelIds(storage), [])
  storage.setItem(FAVORITE_MODEL_IDS_KEY, '["stale", "neon-4", 12, "", " ", "neon-4"]')
  const original = readFavoriteModelIds(storage)!
  assert.deepEqual(original, ['stale', 'neon-4'])

  const added = toggleFavoriteModelId(original, 'acp:codex')
  assert.deepEqual(added, ['stale', 'neon-4', 'acp:codex'])
  assert.deepEqual(original, ['stale', 'neon-4'])
  assert.deepEqual(toggleFavoriteModelId(added, ' '), added)

  saveFavoriteModelIds(toggleFavoriteModelId(added, 'neon-4'), storage)
  assert.equal(storage.getItem(FAVORITE_MODEL_IDS_KEY), '["stale","acp:codex"]')
  assert.deepEqual(readFavoriteModelIds(storage), ['stale', 'acp:codex'])
})

test('handles malformed favorite data and storage failures', () => {
  assert.deepEqual(readFavoriteModelIds({ getItem: () => '{}' }), [])
  assert.equal(readFavoriteModelIds({ getItem: () => 'invalid' }), undefined)
  assert.equal(readFavoriteModelIds({ getItem: () => { throw new Error('Blocked') } }), undefined)
  assert.doesNotThrow(() => saveFavoriteModelIds(['neon-4'], { setItem: () => { throw new Error('Blocked') } }))
})

test('formats and resolves model shortcuts for the first nine rows on each platform', () => {
  for (let index = 0; index < 9; index++) {
    const key = String(index + 1)
    assert.equal(formatComposerModelShortcut(index, false), `Ctrl+${key}`)
    assert.equal(formatComposerModelShortcut(index, true), `⌘${key}`)
    assert.equal(resolveComposerModelShortcut({ key, ctrlKey: true }, false), index)
    assert.equal(resolveComposerModelShortcut({ key, metaKey: true }, true), index)
  }
  for (const index of [-1, 9, 1.5]) {
    assert.equal(formatComposerModelShortcut(index, false), '')
  }
  for (const event of [
    { key: '1' },
    { key: '0', ctrlKey: true },
    { key: 'H', ctrlKey: true },
    { key: '1', metaKey: true },
    { key: '1', ctrlKey: true, metaKey: true },
    { key: '1', ctrlKey: true, shiftKey: true },
    { key: '1', ctrlKey: true, altKey: true },
    { key: '1', ctrlKey: true, isComposing: true },
    { key: '1', ctrlKey: true, keyCode: 229 },
  ]) {
    assert.equal(resolveComposerModelShortcut(event, false), undefined)
  }
  assert.equal(resolveComposerModelShortcut({ key: '1', ctrlKey: true }, true), undefined)
})

test('builds the compact trigger labels for active, fixed, disabled, and ACP thinking', () => {
  const input = {
    modelLabel: '4 Neon',
    fallbackLabel: 'Model',
    selectedThinkingLevel: 'high',
    selectedThinkingLabel: '高',
    unsupportedThinkingLabel: 'Thinking not supported',
  }
  assert.deepEqual(composerModelTriggerLabels(input), { model: '4 Neon', thinking: '高' })
  assert.deepEqual(composerModelTriggerLabels({ ...input, selectedThinkingLevel: 'off' }), { model: '4 Neon', thinking: '' })
  assert.deepEqual(composerModelTriggerLabels({ ...input, selectedThinkingLevel: 'off', thinkingStatus: 'Always on' }), { model: '4 Neon', thinking: 'Always on' })
  assert.deepEqual(composerModelTriggerLabels({ ...input, thinkingStatus: input.unsupportedThinkingLabel }), { model: '4 Neon', thinking: '' })
  assert.deepEqual(composerModelTriggerLabels({ ...input, modelLabel: 'Codex', externalEngine: true, thinkingStatus: 'Always on' }), { model: 'Codex', thinking: '' })
  assert.deepEqual(composerModelTriggerLabels({ ...input, modelLabel: '', selectedThinkingLevel: 'off' }), { model: 'Model', thinking: '' })
})
