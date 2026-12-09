import assert from 'node:assert/strict'
import test from 'node:test'
import {
  filterMCPTools,
  formatMCPToolParameters,
  getMCPToolsBadge,
} from '../src/utils/mcpTools'
import type { MCPRuntimeStatus } from '../src/types/settings'

test('formatMCPToolParameters prefers required parameter names', () => {
  assert.equal(
    formatMCPToolParameters({
      name: 'search',
      functionName: 'mcp_1__search',
      description: '',
      parameterCount: 3,
      requiredParameters: ['query', 'owner'],
      parameters: [],
      inputSchema: {},
    }),
    '3 参数 · 必填 query, owner',
  )
})

test('formatMCPToolParameters tolerates null required parameters from API responses', () => {
  assert.equal(
    formatMCPToolParameters({
      parameterCount: 1,
      requiredParameters: null as unknown as string[],
    }),
    '1 参数',
  )
})

test('getMCPToolsBadge uses the runtime snapshot before tools are opened', () => {
  const status: MCPRuntimeStatus = { status: 'ok', toolCount: 2, checkedAt: '2026-04-29T01:02:03Z' }
  const failed: MCPRuntimeStatus = { ...status, status: 'error', error: 'failed' }
  assert.deepEqual(getMCPToolsBadge(true, false, status), { label: 'mcpToolsCount', count: 2, tone: 'ok' })
  assert.deepEqual(getMCPToolsBadge(true, true, undefined), { label: 'mcpToolsChecking', tone: 'muted' })
  assert.deepEqual(getMCPToolsBadge(true, false, failed), { label: 'mcpToolsUnavailable', tone: 'warn' })
  assert.deepEqual(getMCPToolsBadge(true, true, failed), { label: 'mcpToolsUnavailable', tone: 'warn' })
  assert.deepEqual(getMCPToolsBadge(false, false, failed), { label: 'mcpToolsDisabled', tone: 'muted' })
})

test('filterMCPTools matches name and description case insensitively', () => {
  const tools = [
    { name: 'search_repositories', functionName: '', description: 'Find repos', parameterCount: 0, requiredParameters: [], parameters: [], inputSchema: {} },
    { name: 'create_issue', functionName: '', description: 'Open a ticket', parameterCount: 0, requiredParameters: [], parameters: [], inputSchema: {} },
  ]

  assert.equal(filterMCPTools(tools, 'REPOS').length, 1)
  assert.equal(filterMCPTools(tools, 'ticket')[0].name, 'create_issue')
  assert.equal(filterMCPTools(tools, '').length, 2)
})
