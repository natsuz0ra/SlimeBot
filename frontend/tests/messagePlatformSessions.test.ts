import assert from 'node:assert/strict'
import test from 'node:test'
import { isMessagePlatformSessionId, listPlatformSessions, platformFromSessionId, platformSessionName } from '../src/utils/messagePlatformSessions'

test('legacy platform history belongs to Telegram and other platforms stay separate', () => {
  const sessions = [
    { id: 'im-platform-session:discord', name: 'discord', updatedAt: '' },
    { id: 'ordinary', name: 'ordinary', updatedAt: '' },
  ]
  assert.deepEqual(listPlatformSessions(sessions).map((item) => item.id), ['im-platform-session', 'im-platform-session:discord'])
  assert.equal(platformFromSessionId('im-platform-session'), 'telegram')
  assert.equal(platformSessionName('im-platform-session', 'Telegram'), 'Telegram')
  assert.equal(platformFromSessionId('im-platform-session:discord'), 'discord')
  assert.equal(isMessagePlatformSessionId('ordinary'), false)
})

test('listPlatformSessions merges enabled configured platforms without duplicating existing sessions', () => {
  const sessions = [
    { id: 'im-platform-session:feishu', name: 'feishu', updatedAt: '2026-11-30T10:00:00Z' },
  ]
  const configured = [
    { platform: 'feishu', displayName: 'Feishu', isEnabled: true },
    { platform: 'slack', displayName: 'Slack', isEnabled: true },
    { platform: 'dingtalk', displayName: 'DingTalk', isEnabled: false },
  ]
  assert.deepEqual(
    listPlatformSessions(sessions, configured).map((item) => item.id),
    ['im-platform-session:feishu', 'im-platform-session:slack'],
  )
})

test('platformSessionName translates known platform brands and preserves unknown platform names', () => {
  const translate = (key: string) => `i18n:${key}`
  assert.equal(platformSessionName('im-platform-session', translate), 'i18n:platformGateway.name.telegram')
  assert.equal(platformSessionName('im-platform-session:feishu', translate), 'i18n:platformGateway.name.feishu')
  assert.equal(platformSessionName('im-platform-session:wechat', translate), 'i18n:platformGateway.name.weixin')
  assert.equal(platformSessionName('im-platform-session:googlechat', translate), 'i18n:platformGateway.name.google_chat')
  assert.equal(platformSessionName('im-platform-session:custom-bot', translate), 'custom-bot')
})

test('routed sessions keep their platform and user-facing title alongside legacy history', () => {
  const id = 'im-platform-session:telegram:3d375e45-7623-435a-b12e-dc69d4801b61'
  assert.equal(platformFromSessionId(id), 'telegram')
  assert.equal(platformSessionName(id, 'Telegram', '项目讨论'), '项目讨论')
  assert.deepEqual(listPlatformSessions([
    { id, name: '项目讨论', updatedAt: '2026-11-30T10:00:00Z' },
    { id: 'im-platform-session', name: 'Telegram', updatedAt: '' },
  ]).map(item => item.id), [id, 'im-platform-session'])
})
