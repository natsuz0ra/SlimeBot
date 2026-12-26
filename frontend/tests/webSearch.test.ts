import assert from 'node:assert/strict'
import test from 'node:test'
import type { ToolCallItem } from '../src/api/chat'
import { i18n } from '../src/i18n'
import { splitReplyActivity } from '../src/utils/replyActivity'
import { buildSettingsPayload, normalizeSettingsPayload } from '../src/utils/settingsPayload'
import { collectWebCitations, parseWebSearchPayload, webSearchBadgeKey } from '../src/utils/toolDisplay'

function search(output: string, id = 'search', status: ToolCallItem['status'] = 'completed'): ToolCallItem {
  return { toolCallId: id, toolName: 'web_search', command: 'search', params: {}, status, output, requiresApproval: false }
}

test('web search preferences default to auto and explicitly clear a dedicated key', () => {
  const defaults = normalizeSettingsPayload({})
  assert.equal(defaults.webSearchMode, 'auto')
  assert.equal(defaults.webSearchProvider, 'auto')
  const settings = normalizeSettingsPayload({
    webSearchMode: 'tool_only', webSearchProvider: 'kimi', webSearchApiKey: '',
    webSearchStatus: { resolvedProvider: 'kimi', usingModelKey: true, availableProviders: [] },
  })
  assert.equal(settings.webSearchStatus?.usingModelKey, true)
  assert.deepEqual(buildSettingsPayload(settings).webSearchMode, 'tool_only')
  assert.deepEqual(buildSettingsPayload({
    webSearchKey: settings.webSearchKey,
    webSearchMode: settings.webSearchMode,
    webSearchProvider: settings.webSearchProvider,
    webSearchStatus: settings.webSearchStatus,
  }), { webSearchApiKey: '', webSearchMode: 'tool_only', webSearchProvider: 'kimi' })
})

test('web sources merge native and saved tool results with safe links and useful snippets', () => {
  const native = JSON.stringify({
    native: true, provider: 'google', query: 'weather', queries: ['weather', 'weather tomorrow'],
    results: [{ title: 'Weather report', url: 'https://www.example.com/report#today' }],
  })
  const local = JSON.stringify({
    provider: 'tavily', query: 'forecast', answer: 'Sunny',
    results: [
      { url: 'https://www.example.com/report#forecast', content: 'Sunny skies' },
      { url: 'https://forecast.example.com', title: 'Forecast', snippet: 'More sun' },
      { title: 'Rejected', url: 'javascript:alert(1)' },
    ],
  })
  const legacy = 'Answer:\nRain tomorrow.\nSources:\n1. Weather bulletin\n   URL: https://example.org/weather\n   Snippet: Bring an umbrella.'
  const payload = parseWebSearchPayload(native)!
  assert.equal(webSearchBadgeKey(payload), 'webSearchNative_google')
  assert.deepEqual(payload.queries, ['weather', 'weather tomorrow'])
  assert.equal(parseWebSearchPayload(legacy)?.answer, 'Rain tomorrow.')
  const items = collectWebCitations([search(native), search(local, 'local'), search(legacy, 'legacy'), search(local, 'failed', 'error')])
  assert.deepEqual(items.map(item => item.domain), ['example.com', 'forecast.example.com', 'example.org'])
  assert.deepEqual(items.map(item => item.content), ['Sunny skies', 'More sun', 'Bring an umbrella.'])
  assert.equal(items[0]?.title, 'Weather report')
})

test('late native metadata leaves the assistant text in the final output region', () => {
  const sections = splitReplyActivity([
    { kind: 'text', id: 'preamble', content: 'Let me check.' },
    { kind: 'tool_start', id: 'local-tool', toolCallId: 'local' },
    { kind: 'text', id: 'final-answer', content: 'Final answer.' },
    { kind: 'tool_start', id: 'native-tool', toolCallId: 'native' },
    { kind: 'tool_result', id: 'native-result', toolCallId: 'native' },
  ], new Map(), new Set(['native']))
  assert.deepEqual(sections.output.map(row => row.id), ['final-answer'])
  assert.deepEqual(sections.activity.map(row => row.id), ['preamble', 'tool-segment:local'])
})

test('the search settings and citations have English and Chinese labels', () => {
  for (const [locale, label] of [['en-US', 'Web Search'], ['zh-CN', '联网搜索']] as const) {
    assert.equal(i18n.global.t('webSearchSetting', {}, { locale }), label)
    assert.match(i18n.global.t('webSearchSources', { count: 6 }, { locale }), /6/)
    assert.match(i18n.global.t('webSearchStatusAuto', { backend: 'DeepSeek' }, { locale }), /DeepSeek/)
  }
})
