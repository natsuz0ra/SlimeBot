import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import type { MessageItem } from '../src/api/chat'
import type { AssistantReplyBatch } from '../src/utils/replyBatchBuilder'
import { applyEditedUserMessage, canEditUserMessage, findLatestEditableUserMessageId, reconcilePersistedUserMessages, rollbackMessagesFromUserMessage } from '../src/utils/messageEditing'
import { createEmptyChatRuntimeState, reduceChatRuntimeEvent, type ChatRuntimeReducerDeps } from '../src/stores/chatSessionReducer'

function message(id: string, role: MessageItem['role'], seq?: number): MessageItem {
  return {
    id,
    sessionId: 's1',
    role,
    content: id,
    seq,
    createdAt: new Date(0).toISOString(),
  }
}

test('findLatestEditableUserMessageId returns the latest persisted user message', () => {
  const messages = [
    message('u1', 'user', 1),
    message('a1', 'assistant', 2),
    message('u2', 'user', 3),
    message('a2', 'assistant', 4),
  ]

  assert.equal(findLatestEditableUserMessageId(messages, false, new Set()), 'u2')
  assert.equal(findLatestEditableUserMessageId(messages, false, new Set(), 2), 'u2')
  assert.equal(findLatestEditableUserMessageId(messages, false, new Set(), 3), '')
})

test('findLatestEditableUserMessageId blocks legacy and routed message platform sessions', () => {
  for (const sessionId of [
    'im-platform-session',
    'im-platform-session:feishu',
    'im-platform-session:telegram:3d375e45-7623-435a-b12e-dc69d4801b61',
  ]) {
    const messages = [{ ...message('u1', 'user', 1), sessionId }]
    assert.equal(findLatestEditableUserMessageId(messages, false, new Set()), '', sessionId)
  }
})

test('the chat runtime checks the current session before selecting an editable message', () => {
  const source = readFileSync(resolve(import.meta.dirname, '../src/stores/chatSessionRuntime.ts'), 'utf8')

  assert.match(source, /const latestEditableUserMessageId = computed\(\(\) => \{\s*if \(isMessagePlatformSessionId\(currentSessionId\.value\)/)
  assert.match(source, /function isEditableUserMessage\(message: MessageItem\)\s*\{\s*const sessionId = currentSessionId\.value\s*return !!sessionId && message\.id === latestEditableUserMessageId\.value/)
})

test('findLatestEditableUserMessageId blocks while waiting and failed local messages', () => {
  const messages = [message('u1', 'user', 1), message('failed', 'user')]

  assert.equal(findLatestEditableUserMessageId(messages, true, new Set()), '')
  assert.equal(findLatestEditableUserMessageId(messages, false, new Set(['failed'])), '')
})

test('applyEditedUserMessage trims following messages and updates edited createdAt', () => {
  const messages = [
    message('u1', 'user', 1),
    message('a1', 'assistant', 2),
    message('u2', 'user', 3),
    message('a2', 'assistant', 4),
  ]
  const replyBatches = [
    { id: 'b1', sessionId: 's1', assistantMessageId: 'a1', toolCalls: [], timeline: [], collapsed: false },
    { id: 'b2', sessionId: 's1', assistantMessageId: 'a2', toolCalls: [], timeline: [], collapsed: false },
  ] as AssistantReplyBatch[]
  const editedAt = new Date(12345).toISOString()

  const result = applyEditedUserMessage(messages, replyBatches, 'u2', 'edited', editedAt)

  assert.deepEqual(result.messages.map((item) => item.id), ['u1', 'a1', 'u2'])
  assert.equal(result.messages[2].content, 'edited')
  assert.equal(result.messages[2].createdAt, editedAt)
  assert.deepEqual(result.replyBatches.map((item) => item.id), ['b1'])
})

test('message_edited reducer prunes only the acknowledged edit', () => {
  const replyBatches = [
    { id: 'b1', sessionId: 's1', assistantMessageId: 'a1', toolCalls: [], teamRuns: [], timeline: [], collapsed: false },
    { id: 'b2', sessionId: 's1', assistantMessageId: 'a2', toolCalls: [], teamRuns: [], timeline: [], collapsed: false },
  ] as AssistantReplyBatch[]
  const state = {
    ...createEmptyChatRuntimeState(),
    messages: [message('u1', 'user', 1), message('a1', 'assistant', 2), message('u2', 'user', 3), message('a2', 'assistant', 4)],
    replyBatches,
    pendingEditMessageId: 'u2',
    waiting: true,
  }
  const deps: ChatRuntimeReducerDeps = {
    createId: () => 'generated', now: () => 0, formatAssistantError: error => error, stoppedPlaceholder: () => 'stopped',
  }

  const unrelated = reduceChatRuntimeEvent(state, {
    type: 'message_edited', data: { messageId: 'u1', content: 'other edit' },
  }, deps)
  assert.equal(unrelated, state)
  assert.deepEqual(state.messages.map(item => item.id), ['u1', 'a1', 'u2', 'a2'])

  const confirmed = reduceChatRuntimeEvent(state, {
    type: 'message_edited', data: { messageId: 'u2', content: 'edited', createdAt: new Date(12345).toISOString() },
  }, deps)
  assert.deepEqual(confirmed.messages.map(item => item.id), ['u1', 'a1', 'u2'])
  assert.deepEqual(confirmed.replyBatches.map(item => item.id), ['b1'])
  assert.equal(confirmed.pendingEditMessageId, '')
})

test('message edit action rolls back into the chat composer', () => {
  const messageItemSource = readFileSync(resolve(import.meta.dirname, '../src/components/chat/ChatMessageItem.vue'), 'utf8')
  const homeSource = readFileSync(resolve(import.meta.dirname, '../src/pages/HomePage.vue'), 'utf8')

  assert.match(messageItemSource, /@click="onEditMessage"/)
  assert.match(messageItemSource, /ctx\.rollbackMessageForEdit\(props\.item\.id\)/)
  assert.match(messageItemSource, /:disabled="unref\(ctx\.rollingBackMessage\)"/)
  assert.doesNotMatch(messageItemSource, /<textarea\b|message-edit-box|draftContent/)
  assert.match(homeSource, /await store\.rollbackMessageForEdit\(messageId\)/)
  assert.match(homeSource, /const \{ reference, body \} = parseUserMessageReplyReference\(result\.content\)/)
  assert.match(homeSource, /composer\.inputValue = body[\s\S]*?composer\.setReplyReference\(reference\)[\s\S]*?await nextTick\(\)[\s\S]*?composerRef\.value\?\.focusAtEnd\(\)/)
  assert.match(homeSource, /ui\.isEmptySession && store\.currentSessionId !== rollbackComposerSessionId/)
})

test('rolls back the target user message and every later message or reply batch', () => {
  const messages = [
    message('u1', 'user', 1),
    message('a1', 'assistant', 2),
    message('u2', 'user', 3),
    message('a2', 'assistant', 4),
    message('u3', 'user', 5),
    message('a3', 'assistant', 6),
  ]
  const replyBatches = messages.filter(item => item.role === 'assistant').map(item => ({
    id: item.id, sessionId: item.sessionId, assistantMessageId: item.id,
    toolCalls: [], teamRuns: [], timeline: [], collapsed: false,
  }))
  const result = rollbackMessagesFromUserMessage(messages, replyBatches, 'u2')
  assert.deepEqual(result?.messages, messages.slice(0, 2))
  assert.deepEqual(result?.replyBatches, replyBatches.slice(0, 1))
  assert.equal(result?.removedMessage, messages[2])
  assert.equal(rollbackMessagesFromUserMessage(messages, replyBatches, 'a2'), null)
  assert.equal(rollbackMessagesFromUserMessage(messages, replyBatches, 'missing'), null)
})

test('allows any persisted user message when idle and excludes platform or optimistic messages', () => {
  const idle = { sessionId: 's1', waiting: false, failedUserMessageIds: new Set(['failed']) }
  const first = message('u1', 'user', 1)
  assert.equal(canEditUserMessage(first, idle), true)
  assert.equal(canEditUserMessage(message('u2', 'user', 3), idle), true)
  assert.equal(canEditUserMessage(message('a1', 'assistant', 2), idle), false)
  assert.equal(canEditUserMessage(message('local', 'user'), idle), false)
  assert.equal(canEditUserMessage(message('failed', 'user', 4), idle), false)
  assert.equal(canEditUserMessage(first, { ...idle, waiting: true }), false)
  assert.equal(canEditUserMessage(first, { ...idle, compactedUntilSeq: 1 }), false)
  assert.equal(canEditUserMessage(message('u2', 'user', 3), { ...idle, compactedUntilSeq: 2 }), true)
  assert.equal(canEditUserMessage(first, { ...idle, sessionId: 'im-platform-session' }), false)
  assert.equal(canEditUserMessage({ ...first, sessionId: 'im-platform-session:telegram:chat' }, idle), false)
})

test('reconcilePersistedUserMessages hydrates optimistic user message id and seq immediately', () => {
  const messages = [
    message('u1', 'user', 1),
    message('a1', 'assistant', 2),
    { ...message('client-temp-1', 'user'), content: 'follow-up question' },
    message('a2', 'assistant'),
  ]

  assert.equal(findLatestEditableUserMessageId(messages, false, new Set()), '')

  const changed = reconcilePersistedUserMessages(
    messages,
    [
      { id: 'u1', seq: 1, content: 'u1' },
      { id: 'server-u2', seq: 3, content: 'follow-up question', createdAt: '2026-12-01T00:00:05Z' },
    ],
    new Set(),
  )

  assert.equal(changed, true)
  assert.equal(messages[2]?.id, 'server-u2')
  assert.equal(messages[2]?.seq, 3)
  assert.equal(findLatestEditableUserMessageId(messages, false, new Set()), 'server-u2')
})
