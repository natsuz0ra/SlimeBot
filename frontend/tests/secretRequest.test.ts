import assert from 'node:assert/strict'
import test from 'node:test'
import { buildSecretSubmission, getSecretDisplayStatus, invalidSecretFieldIndex, parseSecretRequest, validSecretValue, validateSecretRequestUrl } from '../../shared/chat-protocol/secretRequest.js'
import { buildToolCallSummary, buildToolResultDisplay, filterToolParamsForDetail } from '../src/utils/toolDisplay'
import { isBatchApprovableTool } from '../src/utils/toolApprovals'
import type { ToolCallItem } from '../src/api/chat'

test('secret request parameters default to a masked single value or validate multiple fields', () => {
  assert.deepEqual(parseSecretRequest({ label: ' Token ', reason: ' Authenticate ', placeholder: 'Enter token' })?.fields, [
    { name: 'value', label: 'Token', placeholder: 'Enter token', sensitive: true, required: true },
  ])
  const fields = [{ name: 'id', label: 'User', sensitive: false }, { name: 'pin', label: 'PIN' }]
  for (const fieldParams of [fields, JSON.stringify(fields)]) {
    assert.deepEqual(parseSecretRequest({ label: 'Sign in', reason: 'Authenticate', fields: fieldParams })?.fields.map((field) => field.sensitive), [false, true])
  }
  assert.equal(parseSecretRequest({ label: 'Credentials', reason: 'Sign in', fields: [fields[0], fields[0]] }), null)
  assert.equal(parseSecretRequest({ label: 'Credentials', reason: 'Sign in', fields: '[1]' }), null)
})

test('optional values may be omitted but still enforce the byte limit', () => {
  const fields = [{ name: 'user', label: 'User', sensitive: false }, { name: 'pin', label: 'PIN', required: false }]
  const params = { label: 'Login', reason: 'Connect', fields }
  const parsed = parseSecretRequest(params)!.fields
  assert.deepEqual(parsed.map(field => field.required), [true, false])
  assert.equal(invalidSecretFieldIndex(parsed, { pin: '123' }), 0)
  assert.equal(invalidSecretFieldIndex(parsed, { user: 'demo' }), -1)
  assert.equal(invalidSecretFieldIndex(parsed, { user: 'demo', pin: '密'.repeat(6000) }), 1)
  assert.deepEqual(Object.keys(buildSecretSubmission('tool', 'session', { user: 'demo', pin: '' }).secrets), ['user'])
  assert.equal(parseSecretRequest({ ...params, fields: [{ ...fields[0], required: 'false' }] }), null)
})

test('secret retrieval links require an HTTP(S) host and disallow credentials', () => {
  assert.equal(validateSecretRequestUrl(' https://example.org/token '), 'https://example.org/token')
  assert.equal(validateSecretRequestUrl('http://localhost:8000'), 'http://localhost:8000/')
  for (const raw of ['javascript:alert(1)', 'file:///tmp/secret', '//example.org', 'https:///example.org', 'https://user:pass@example.org', 'https://example.org\\@another.test']) {
    assert.equal(validateSecretRequestUrl(raw), undefined)
  }
})

test('secret submission uses the dedicated transient wire message and preserves UTF-8 values', () => {
  const value = ' sample-π-口令='
  const submission = buildSecretSubmission('tool', 'session', { pin: value })
  assert.equal(submission.type, 'secret_submit')
  assert.equal(submission.toolCallId, 'tool')
  assert.equal(submission.sessionId, 'session')
  assert.equal(submission.approved, true)
  assert.equal(Buffer.from(submission.secrets.pin!, 'base64').toString('utf8'), value)
  assert.equal(JSON.stringify(submission).includes(value), false)
  assert.equal(buildSecretSubmission('tool', 'session', null).approved, false)
  assert.equal(validSecretValue('密'.repeat(6_000)), false)
})

test('secret timeline uses only request label and a safe status', () => {
  const call = { toolName: 'request_secret', command: 'request', status: 'pending', params: { label: 'Token', value: 'unexpected' } }
  assert.equal(buildToolCallSummary(call), 'Token')
  assert.deepEqual(filterToolParamsForDetail(call), {})
  assert.equal(isBatchApprovableTool(call as ToolCallItem), false)
  assert.equal(buildToolResultDisplay('request_secret', 'request', 'unexpected plaintext').outputText, '')
  assert.equal(getSecretDisplayStatus('completed'), 'saved')
  assert.equal(getSecretDisplayStatus('rejected', { secretStatus: 'timed_out' }), 'timed_out')
})
