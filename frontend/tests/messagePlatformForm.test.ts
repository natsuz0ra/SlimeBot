import assert from 'node:assert/strict'
import test from 'node:test'
import type { MessagePlatformSpec } from '../src/types/settings'
import {
  createPlatformForm,
  getPlatformWebhookUrl,
  matchesPlatformSearch,
  serializePlatformForm,
} from '../src/utils/messagePlatformForm'

const feishuSpec: MessagePlatformSpec = {
  id: 'feishu',
  name: '飞书 / Lark',
  category: 'china',
  transport: 'websocket',
  icon: 'feishu',
  description: 'Feishu and Lark bot',
  docsUrl: 'https://open.feishu.cn/document/',
  webhookPath: '/api/webhooks/platforms/feishu',
  supportsButtons: true,
  maxMessageLen: 4000,
  maxMessageUnit: 'runes',
  fields: [
    { key: 'appId', label: 'App ID', type: 'text', required: true, secret: false, section: 'credentials' },
    { key: 'appSecret', label: 'App Secret', type: 'password', required: true, secret: true, section: 'credentials' },
    { key: 'connectionMode', label: 'Mode', type: 'select', required: false, secret: false, default: 'websocket', section: 'credentials' },
    { key: 'encryptKey', label: 'Encrypt Key', type: 'password', required: false, secret: true, section: 'credentials' },
    { key: 'pollIntervalSec', label: 'Interval', type: 'number', required: false, secret: false, default: 10, section: 'credentials' },
    { key: 'allowAllUsers', label: 'Allow All', type: 'boolean', required: false, secret: false, default: true, section: 'access' },
  ],
}

test('createPlatformForm applies defaults and keeps secret inputs blank on edit', () => {
  const form = createPlatformForm(feishuSpec, 'Feishu', {
    id: 'cfg-1',
    platform: 'feishu',
    displayName: 'My Feishu',
    authConfigJson: JSON.stringify({ appId: 'cli_123', appSecret: 'should-not-prefill', connectionMode: 'webhook', allowAllUsers: false }),
    isEnabled: false,
    configuredSecrets: ['appSecret', 'encryptKey'],
  })

  assert.equal(form.displayName, 'My Feishu')
  assert.equal(form.isEnabled, false)
  assert.equal(form.values.appId, 'cli_123')
  assert.equal(form.values.appSecret, '')
  assert.equal(form.values.connectionMode, 'webhook')
  assert.equal(form.values.pollIntervalSec, '10')
  assert.equal(form.values.allowAllUsers, false)
})

test('proactive continuation defaults on for new and old QQ configs and retains false on save', () => {
  const spec: MessagePlatformSpec = {
    ...feishuSpec, id: 'qqbot',
    fields: [{ key: 'allowProactiveContinuation', label: 'Allow proactive continuation', type: 'boolean',
      required: false, secret: false, default: true, section: 'credentials' }],
  }
  const old = { id: 'qqbot', platform: 'qqbot', displayName: 'QQ', authConfigJson: '{}', isEnabled: false }
  assert.equal(createPlatformForm(spec, 'QQ').values.allowProactiveContinuation, true)
  const form = createPlatformForm(spec, 'QQ', old)
  assert.equal(form.values.allowProactiveContinuation, true)
  form.values.allowProactiveContinuation = false
  const { payload } = serializePlatformForm(spec, form)
  assert.equal(createPlatformForm(spec, 'QQ', { ...old, ...payload }).values.allowProactiveContinuation, false)
})

test('serializePlatformForm retains configured secrets unless cleared and validates numbers', () => {
  const form = createPlatformForm(feishuSpec, 'Feishu', {
    id: 'cfg-1',
    platform: 'feishu',
    displayName: 'My Feishu',
    authConfigJson: JSON.stringify({ appId: 'cli_123', connectionMode: 'websocket' }),
    isEnabled: true,
    configuredSecrets: ['appSecret', 'encryptKey'],
  })
  form.clearSecrets = ['encryptKey']

  const valid = serializePlatformForm(feishuSpec, form, ['appSecret', 'encryptKey'])
  assert.equal(valid.invalidField, undefined)
  assert.deepEqual(valid.payload.clearSecrets, ['encryptKey'])
  assert.deepEqual(JSON.parse(valid.payload.authConfigJson), {
    appId: 'cli_123',
    connectionMode: 'websocket',
    pollIntervalSec: 10,
    allowAllUsers: true,
  })

  form.values.pollIntervalSec = 'not-a-number'
  const invalidNum = serializePlatformForm(feishuSpec, form, ['appSecret'])
  assert.equal(invalidNum.invalidField, 'pollIntervalSec')

  form.values.pollIntervalSec = '10'
  form.clearSecrets = ['appSecret']
  const missingRequiredSecret = serializePlatformForm(feishuSpec, form, ['appSecret'])
  assert.equal(missingRequiredSecret.invalidField, 'appSecret')
})

test('getPlatformWebhookUrl only exposes Feishu callback URL in webhook mode', () => {
  assert.equal(getPlatformWebhookUrl(feishuSpec, 'https://bot.example.com', 'websocket'), '')
  assert.equal(
    getPlatformWebhookUrl(feishuSpec, 'https://bot.example.com', 'webhook'),
    'https://bot.example.com/api/webhooks/platforms/feishu',
  )
})

test('matchesPlatformSearch matches aliases, IDs, and localized labels', () => {
  assert.equal(matchesPlatformSearch(feishuSpec, 'lark', ['飞书']), true)
  assert.equal(matchesPlatformSearch(feishuSpec, 'feishu bot', []), true)
  assert.equal(matchesPlatformSearch(feishuSpec, 'discord', ['飞书']), false)
})
