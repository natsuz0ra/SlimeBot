import assert from 'node:assert/strict'
import test from 'node:test'
import { appendUniqueAllowRule, suggestAllowRuleFromToolCall } from '../src/utils/approvalRules'

test('suggestAllowRuleFromToolCall extracts safe subcommand prefix for exec', () => {
  const rule = suggestAllowRuleFromToolCall({
    toolCallId: '1',
    toolName: 'exec',
    command: 'run',
    params: { command: 'git status -sb' },
    requiresApproval: true,
    status: 'pending',
  }, '/repo')
  assert.deepEqual(rule, {
    tool: 'exec',
    pattern: 'git status',
    workspace: '/repo',
    enabled: true,
  })
})

test('suggestAllowRuleFromToolCall rejects chained shell commands and high-risk reviews', () => {
  assert.equal(suggestAllowRuleFromToolCall({
    toolCallId: '2',
    toolName: 'exec',
    command: 'run',
    params: { command: 'git status && rm -rf /' },
    requiresApproval: true,
    status: 'pending',
  }), null)

  assert.equal(suggestAllowRuleFromToolCall({
    toolCallId: '3',
    toolName: 'exec',
    command: 'run',
    params: { command: 'rm -rf dist' },
    requiresApproval: true,
    status: 'pending',
    reviewRisk: 'high',
  }), null)
})

test('appendUniqueAllowRule deduplicates and re-enables existing matching rule', () => {
  const existing = [{ id: 'r1', tool: 'exec', pattern: 'go test', enabled: false }]
  const next = appendUniqueAllowRule(existing, { tool: 'exec', pattern: 'go test', enabled: true })
  assert.equal(next.length, 1)
  assert.equal(next[0]?.enabled, true)
})
