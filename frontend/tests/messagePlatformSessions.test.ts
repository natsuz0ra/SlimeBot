import assert from 'node:assert/strict'
import test from 'node:test'
import { canManageSession, groupPlatformSessions, isMessagePlatformSessionId, listPlatformSessions, platformFromSessionId, platformSessionName, platformSessionTitle } from '../src/utils/messagePlatformSessions'

test('listPlatformSessions only returns persisted platform sessions', () => {
  const sessions = [
    { id: 'im-platform-session:discord', name: 'discord', updatedAt: '' },
    { id: 'ordinary', name: 'ordinary', updatedAt: '' },
  ]
  assert.deepEqual(listPlatformSessions(sessions).map((item) => item.id), ['im-platform-session:discord'])
  assert.deepEqual(listPlatformSessions([]), [])
  assert.equal(platformFromSessionId('im-platform-session'), 'telegram')
  assert.equal(platformSessionName('im-platform-session', 'Telegram'), 'Telegram')
  assert.equal(platformFromSessionId('im-platform-session:discord'), 'discord')
  assert.equal(isMessagePlatformSessionId('ordinary'), false)
})

const translations: Record<string, string> = {
  'platformGateway.name.qqbot': 'QQ 机器人',
  'platformGateway.name.telegram': 'Telegram',
  'platformGateway.name.weixin': '微信',
  newSession: '新会话',
}
const translate = (key: string) => translations[key] ?? key

test('groups real history by platform and keeps the order of sessions within each group', () => {
  const qqGroup = { id: 'im-platform-session:qqbot:3d375e45-7623-435a-b12e-dc69d4801b61', name: 'qqbot · 研发讨论', updatedAt: '2026-11-30T10:00:00Z' }
  const qqDirect = { id: 'im-platform-session:qqbot:3d375e45-7623-435a-b12e-dc69d4801b62', name: '直接对话', updatedAt: '' }
  const legacyTelegram = { id: 'im-platform-session', name: 'telegram', updatedAt: '' }
  const wechat = { id: 'im-platform-session:wechat', name: '微信 · 旧会话', updatedAt: '' }
  const weixin = { id: 'im-platform-session:weixin', name: '朋友', updatedAt: '' }
  const ordinary = { id: 'ordinary', name: 'ordinary', updatedAt: '' }

  assert.deepEqual(groupPlatformSessions([qqGroup, legacyTelegram, wechat, qqDirect, weixin, ordinary], translate), [
    { platform: 'qqbot', label: 'QQ 机器人', sessions: [{ ...qqGroup, name: '研发讨论' }, qqDirect] },
    { platform: 'telegram', label: 'Telegram', sessions: [{ ...legacyTelegram, name: '新会话' }] },
    { platform: 'weixin', label: '微信', sessions: [{ ...wechat, name: '旧会话' }, weixin] },
  ])
  assert.deepEqual(groupPlatformSessions([ordinary], translate), [])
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
  assert.equal(platformSessionTitle(id, translate, '  TELEGRAM · 项目讨论 · 周会  '), '项目讨论 · 周会')
  assert.equal(platformSessionTitle(id, translate, 'Other · 项目讨论'), 'Other · 项目讨论')
  for (const name of ['', '  ', 'New Chat', 'telegram · New Session', 'Telegram · ']) {
    assert.equal(platformSessionTitle(id, translate, name), '新会话')
  }
  assert.deepEqual(listPlatformSessions([
    { id, name: '项目讨论', updatedAt: '2026-11-30T10:00:00Z' },
    { id: 'im-platform-session', name: 'Telegram', updatedAt: '' },
  ]).map(item => item.id), [id, 'im-platform-session'])
  assert.equal(canManageSession(id), true)
  assert.equal(canManageSession('ordinary'), true)
  assert.equal(canManageSession('im-platform-session'), true)
  assert.equal(canManageSession('im-platform-session:telegram'), true)
  assert.equal(canManageSession(''), false)
  assert.equal(canManageSession('  '), false)
})
