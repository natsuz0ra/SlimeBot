import assert from 'node:assert/strict'
import test from 'node:test'
import { deliveryChoice, deliveryFields, recentDeliveryRoutes } from '../src/utils/scheduleDelivery'
import type { DeliverablePlatformTarget } from '../src/api/schedule'

const platforms: DeliverablePlatformTarget[] = [{
  platform: 'teams',
  name: 'Teams',
  status: { state: 'connected' },
  proactivePushMode: 'context_required',
  hasHomeChannel: true,
  recentChats: [
    { name: 'Room', chatId: '19:room@thread.tacv2', threadId: 'one:topic', lastActiveAt: '2026-10-01T00:00:00Z' },
    { name: 'Room', chatId: '19:room@thread.tacv2', threadId: 'two:topic', lastActiveAt: '2026-10-01T00:00:00Z' },
  ],
}]

test('recent chats preserve opaque IDs and distinguish threads in a shared channel', () => {
  const routes = recentDeliveryRoutes(platforms)
  assert.notEqual(routes[0].value, routes[1].value)
  assert.notEqual(routes[0].label, routes[1].label)
  const target = 'teams:19:room@thread.tacv2'
  const choice = deliveryChoice(routes, target, 'two:topic')
  assert.equal(choice, routes[1].value)
  assert.deepEqual(deliveryFields(choice, routes, ''), {
    deliveryTarget: target,
    deliveryThreadId: 'two:topic',
  })
  assert.equal(deliveryChoice(routes, target, 'previously saved'), 'custom')
})

test('saved local, default, origin and custom targets remain selectable without recent chats', () => {
  assert.equal(deliveryChoice([], '', ''), 'local')
  assert.equal(deliveryChoice([], 'teams', 'thread'), 'teams')
  assert.equal(deliveryChoice([], 'origin', ''), 'origin')
  assert.equal(deliveryChoice([], 'qqbot:c2c:peer', ''), 'custom')
  assert.deepEqual(deliveryFields('local', [], 'qqbot:c2c:peer'), { deliveryTarget: 'local', deliveryThreadId: '' })
  assert.deepEqual(deliveryFields('custom', [], 'qqbot:c2c:peer'), { deliveryTarget: 'qqbot:c2c:peer', deliveryThreadId: '' })
  assert.deepEqual(deliveryFields('custom', [], 'teams'), { deliveryTarget: '', deliveryThreadId: '' })
})
