import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

import { dispatchChatSocketMessage } from '../src/api/chatSocket'
import {
  createEmptyChatRuntimeState,
  reduceChatRuntimeChunks,
  reduceChatRuntimeEvent,
  type ChatRuntimeReducerDeps,
  type ChatRuntimeEvent,
  type ChatRuntimeState,
} from '../src/stores/chatSessionReducer'
import { buildReplyBatchesFromHistory, type AssistantReplyBatch } from '../src/utils/replyBatchBuilder'

const fixture = JSON.parse(readFileSync(new URL('../../shared/chat-protocol/fixtures/turn-consistency.json', import.meta.url), 'utf8'))

function testDeps(): ChatRuntimeReducerDeps {
  let id = 0
  return {
    createId: () => `runtime-${++id}`,
    now: () => Date.parse('2026-04-29T01:00:09Z'),
    formatAssistantError: error => error.trim() || 'Unknown error',
    stoppedPlaceholder: () => 'Stopped.',
  }
}

function startRuntime(state = createEmptyChatRuntimeState()): ChatRuntimeState {
  return reduceChatRuntimeEvent(state, {
    type: 'start',
    sessionId: 'session-consistency',
    meta: { turnId: 'turn-1', startedAt: '2026-04-29T01:00:00Z' },
  }, testDeps())
}

test('MCP warnings stay outside message history and clear on dismiss or the next turn', () => {
  const deps = testDeps()
  const sessionId = 'session-consistency'
  const warnings = [{ configId: 'docs', serverName: 'Docs', error: 'connection closed' }]
  const event = { type: 'mcp_warning', warnings } as const
  const idle = createEmptyChatRuntimeState()
  assert.equal(reduceChatRuntimeEvent(idle, event, deps), idle)

  const started = startRuntime()
  const noticed = reduceChatRuntimeEvent(started, event, deps)
  assert.deepEqual(noticed.mcpWarnings, warnings)
  assert.equal(noticed.messages, started.messages)
  assert.equal(noticed.replyBatches, started.replyBatches)
  const done = reduceChatRuntimeEvent(noticed, { type: 'done', sessionId, answer: 'Done.' }, deps)
  assert.deepEqual(done.mcpWarnings, warnings)
  assert.deepEqual(done.messages.map(message => message.content), ['Done.'])
  assert.deepEqual(reduceChatRuntimeEvent(done, { type: 'dismiss_mcp_warning' }, deps).mcpWarnings, [])
  assert.deepEqual(reduceChatRuntimeEvent(done, { type: 'start', sessionId, meta: { turnId: 'turn-2' } }, deps).mcpWarnings, [])
  assert.deepEqual(reduceChatRuntimeEvent(noticed, { type: 'connection_closed' }, deps).mcpWarnings, [])
})

const retryData = { attempt: 2, maxAttempts: 5, delayMs: 2000, reason: 'HTTP 429 Rate Limit' }

test('model retry notices are scoped to the active turn and cleared when streaming resumes', () => {
  const deps = testDeps()
  const data = retryData
  const retry = { type: 'model_retry', data } as const
  const empty = createEmptyChatRuntimeState()
  const active = reduceChatRuntimeEvent(startRuntime(), retry, deps)
  assert.equal(reduceChatRuntimeEvent(empty, retry, deps), empty)
  assert.deepEqual(active.modelRetries, [data])
  assert.deepEqual(reduceChatRuntimeChunks(active, [{ type: 'chunk', chunk: 'result' }], deps).modelRetries, [])

  const sessionId = 'session-consistency'
  const clearEvents: ChatRuntimeEvent[] = [
    { type: 'start', sessionId, meta: { turnId: 'turn-1' } },
    { type: 'thinking_start', data: {} },
    { type: 'thinking_chunk', data: { content: 'resumed' } },
    { type: 'tool_call_start', data: { toolCallId: '1', toolName: 'read', command: '', params: {}, requiresApproval: false } },
    { type: 'done', sessionId },
    { type: 'error', sessionId, error: 'request failed' },
    { type: 'stopping' },
    { type: 'connection_closed' },
  ]
  for (const event of clearEvents) {
    assert.deepEqual(reduceChatRuntimeEvent(active, event, deps).modelRetries, [], event.type)
  }
  const nestedRetry = reduceChatRuntimeEvent(active, { ...retry, data: { ...data, subagentRunId: 'a' } }, deps)
  assert.deepEqual(reduceChatRuntimeEvent(nestedRetry, { type: 'thinking_start', data: { subagentRunId: 'b' } }, deps).modelRetries, nestedRetry.modelRetries)
  assert.deepEqual(reduceChatRuntimeEvent(nestedRetry, { type: 'thinking_start', data: { subagentRunId: 'a' } }, deps).modelRetries, [data])
})

for (const priorRound of [false, true]) {
  test(`rolls back main model thinking and text ${priorRound ? 'after a tool round' : 'in the first step'}`, () => {
    const deps = testDeps()
    let state = startRuntime()
    const apply = (event: ChatRuntimeEvent) => { state = reduceChatRuntimeEvent(state, event, deps) }
    if (priorRound) {
      apply({ type: 'thinking_start', data: {} })
      apply({ type: 'thinking_chunk', data: { content: 'first thought' } })
      apply({ type: 'thinking_done', data: {} })
      apply({ type: 'chunk', chunk: 'keep😀' })
      apply({ type: 'tool_call_start', data: { toolCallId: 'tool', toolName: 'read', command: '', params: {}, requiresApproval: false } })
      apply({ type: 'tool_call_result', data: { toolCallId: 'tool', status: 'completed', output: 'kept result' } })
    }
    const prior = state.replyBatches[0]!
    apply({ type: 'thinking_start', data: {} })
    apply({ type: 'thinking_chunk', data: { content: 'discarded thought' } })
    apply({ type: 'thinking_done', data: {} })
    apply({ type: 'chunk', chunk: '废' })
    apply({ type: 'chunk', chunk: '😀' })
    const beforeRetry = state
    apply({ type: 'model_retry', data: { ...retryData, resetStream: true, discardTextUtf16: 3, discardThinking: true } })
    assert.deepEqual(state.replyBatches[0]!.timeline, prior.timeline)
    assert.deepEqual(state.replyBatches[0]!.toolCalls, prior.toolCalls)
    assert.equal(state.messages.at(-1)?.content, priorRound ? 'keep😀' : '')
    assert.ok(beforeRetry.messages.at(-1)?.content.endsWith('废😀'))
    assert.equal(state.modelRetries[0]?.attempt, 2)
    apply({ type: 'chunk', chunk: 'replacement' })
    assert.equal(state.messages.at(-1)?.content, priorRound ? 'keep😀replacement' : 'replacement')
    assert.deepEqual(state.modelRetries, [])
  })
}

test('rolls back a generating plan and an open thought while retaining earlier narration', () => {
  const deps = testDeps()
  let state = startRuntime()
  const apply = (event: ChatRuntimeEvent) => { state = reduceChatRuntimeEvent(state, event, deps) }
  apply({ type: 'chunk', chunk: 'Narration' })
  apply({ type: 'tool_call_start', data: { toolCallId: 'tool', toolName: 'plan_start', command: '', params: {}, requiresApproval: false } })
  apply({ type: 'plan_start' })
  const prior = state.replyBatches[0]!.timeline
  apply({ type: 'plan_chunk', chunk: '废😀' })
  apply({ type: 'thinking_start', data: {} })
  apply({ type: 'thinking_chunk', data: { content: 'discarded thought' } })
  apply({ type: 'model_retry', data: { ...retryData, resetStream: true, discardTextUtf16: 3, discardThinking: true } })
  assert.deepEqual(state.replyBatches[0]!.timeline, prior)
  assert.equal(state.messages.at(-1)?.content, 'Narration')
  assert.equal(state.planGenerating, true)
  apply({ type: 'plan_chunk', chunk: 'New plan' })
  assert.deepEqual(state.modelRetries, [])
})

test('rolls back only the failed child step and preserves its earlier output', () => {
  const deps = testDeps()
  let state = startRuntime()
  const apply = (event: ChatRuntimeEvent) => { state = reduceChatRuntimeEvent(state, event, deps) }
  const child = { parentToolCallId: 'child', subagentRunId: 'run' }
  apply({ type: 'chunk', chunk: 'Main output' })
  apply({ type: 'tool_call_start', data: { toolCallId: 'child', toolName: 'run_subagent', command: '', params: {}, requiresApproval: false } })
  apply({ type: 'subagent_start', data: { ...child, title: 'Child', task: 'Inspect' } })
  apply({ type: 'thinking_start', data: child })
  apply({ type: 'thinking_chunk', data: { ...child, content: 'first thought' } })
  apply({ type: 'thinking_done', data: child })
  apply({ type: 'subagent_chunk', data: { ...child, content: 'keep😀' } })
  const prior = state.replyBatches[0]!.toolCalls[0]!
  apply({ type: 'thinking_start', data: child })
  apply({ type: 'thinking_chunk', data: { ...child, content: 'failed thought' } })
  apply({ type: 'thinking_done', data: child })
  apply({ type: 'subagent_chunk', data: { ...child, content: '废😀' } })
  apply({ type: 'model_retry', data: { ...retryData, ...child, resetStream: true, discardTextUtf16: 3, discardThinking: true } })
  assert.deepEqual(state.replyBatches[0]!.toolCalls[0], prior)
  assert.equal(state.messages.at(-1)?.content, 'Main output')
  const sibling = { parentToolCallId: 'other', subagentRunId: 'other' }
  apply({ type: 'model_retry', data: { ...retryData, ...sibling } })
  assert.deepEqual(state.modelRetries.map(retry => retry.subagentRunId), ['run', 'other'])
  apply({ type: 'thinking_start', data: sibling })
  assert.equal(state.modelRetries[0]?.subagentRunId, 'run')
  apply({ type: 'subagent_chunk', data: { ...child, content: 'replacement' } })
  assert.deepEqual(state.modelRetries, [])
  assert.equal(state.replyBatches[0]!.toolCalls[0]!.subagentStream, 'keep😀replacement')
})

function reduceFixtureEvents(): ChatRuntimeState {
  let state = createEmptyChatRuntimeState()
  const deps = testDeps()
  const reduce = (event: Parameters<typeof reduceChatRuntimeEvent>[1]) => {
    state = reduceChatRuntimeEvent(state, event, deps)
  }
  for (const event of fixture.events) {
    const accepted = dispatchChatSocketMessage(JSON.stringify(event), {
      onStart: (sessionId, meta) => sessionId && reduce({ type: 'start', sessionId, meta }),
      onChunk: chunk => reduce({ type: 'chunk', chunk }),
      onThinkingStart: data => reduce({ type: 'thinking_start', data }),
      onThinkingChunk: data => reduce({ type: 'thinking_chunk', data }),
      onThinkingDone: data => reduce({ type: 'thinking_done', data }),
      onToolCallStart: data => reduce({ type: 'tool_call_start', data }),
      onToolCallResult: data => reduce({ type: 'tool_call_result', data }),
      onSubagentStart: data => reduce({ type: 'subagent_start', data }),
      onSubagentChunk: data => reduce({ type: 'subagent_chunk', data }),
      onSubagentDone: data => reduce({ type: 'subagent_done', data }),
      onPlanStart: () => reduce({ type: 'plan_start' }),
      onPlanChunk: chunk => reduce({ type: 'plan_chunk', chunk }),
      onPlanBody: content => reduce({ type: 'plan_body', content }),
      onDone: (sessionId, answer, meta) => sessionId && reduce({ type: 'done', sessionId, answer, meta }),
    })
    assert.equal(accepted, true)
  }
  return state
}

function comparableTimeline(batch: AssistantReplyBatch) {
  return batch.timeline.flatMap(entry => {
    if (entry.kind === 'tool_result') return []
    if (entry.kind === 'tool_start') {
      const tool = batch.toolCalls.find(item => item.toolCallId === entry.toolCallId)!
      return [{
        kind: 'tool',
        toolCallId: tool.toolCallId,
        status: tool.status,
        title: tool.subagentTitle,
        thinkings: tool.subagentThinkings?.map(thinking => ({ content: thinking.content, done: thinking.done })),
      }]
    }
    if (entry.kind === 'thinking') {
      return [{ kind: entry.kind, content: entry.content, done: entry.done, durationMs: entry.durationMs }]
    }
    if (entry.kind === 'steering') return [{ kind: entry.kind, messageId: entry.messageId }]
    return [{ kind: entry.kind, content: entry.content }]
  })
}

test('steering anchors an existing user bubble when applied and survives the final projection', () => {
  const deps = testDeps()
  const sessionId = 'session-consistency'
  let state = createEmptyChatRuntimeState()
  const reduce = (event: Parameters<typeof reduceChatRuntimeEvent>[1]) => {
    state = reduceChatRuntimeEvent(state, event, deps)
  }
  reduce({ type: 'start', sessionId, meta: { turnId: 'turn-1' } })
  reduce({ type: 'chunk', chunk: 'Earlier progress.' })
  const data = { messageId: 'steered-1', submissionId: 'input-1', turnId: 'turn-1', content: 'Please continue with tests.' }
  reduce({ type: 'steering', sessionId, data })
  assert.deepEqual(state.replyBatches[0]!.timeline.map(entry => entry.kind), ['text'])
  assert.equal(state.messages.find(message => message.id === data.messageId)?.steeringTurnId, 'turn-1')
  reduce({ type: 'steering_applied', sessionId, data })
  reduce({ type: 'steering', sessionId, data })
  reduce({ type: 'chunk', chunk: 'The tests passed.' })
  const expected = ['text', 'steering', 'text']
  assert.deepEqual(state.replyBatches[0]!.timeline.map(entry => entry.kind), expected)
  const finalTextId = state.replyBatches[0]!.timeline.at(-1)?.id
  const liveAssistantId = state.replyBatches[0]!.assistantMessageId
  reduce({
    type: 'done', sessionId, answer: 'Earlier progress.\n<!-- STEERING:steered-1 -->\nThe tests passed.',
    meta: { assistantMessageId: 'saved-assistant' },
  })
  assert.equal(state.messages.find(message => message.id === liveAssistantId)?.persistedId, 'saved-assistant')
  assert.deepEqual(state.replyBatches[0]!.timeline.map(entry => entry.kind), expected)
  assert.equal(state.replyBatches[0]!.timeline.at(-1)?.id, finalTextId)
  assert.equal(state.messages.filter(message => message.id === 'steered-1').length, 1)
})

test('consecutive guidance remains ordered after an interrupted turn and ignores stale applied events', () => {
  const deps = testDeps()
  const sessionId = 'session-consistency'
  const first = { messageId: 'first', submissionId: 'input-1', turnId: 'turn-1', content: 'Check the tests.' }
  const second = { ...first, messageId: 'second', submissionId: 'input-2', content: 'Start with the fast ones.' }
  const queued = { ...first, messageId: 'queued', submissionId: 'input-3' }
  let state = reduceChatRuntimeEvent(createEmptyChatRuntimeState(), { type: 'start', sessionId, meta: { turnId: 'turn-1' } }, deps)
  const reduce = (event: Parameters<typeof reduceChatRuntimeEvent>[1]) => {
    state = reduceChatRuntimeEvent(state, event, deps)
  }
  reduce({ type: 'chunk', chunk: 'Checking the code.' })
  reduce({ type: 'steering_applied', sessionId, data: first })
  reduce({ type: 'steering', sessionId, data: first })
  reduce({ type: 'steering', sessionId, data: second })
  reduce({ type: 'steering_applied', sessionId, data: second })
  reduce({ type: 'steering_applied', sessionId, data: second })
  reduce({ type: 'steering', sessionId, data: queued })
  const expected = [
    { kind: 'text', content: 'Checking the code.' },
    { kind: 'steering', messageId: 'first' },
    { kind: 'steering', messageId: 'second' },
  ]
  assert.deepEqual(comparableTimeline(state.replyBatches[0]!), expected)
  const answer = 'Checking the code.\n<!-- STEERING:first -->\n<!-- STEERING:second -->\n<!-- STEERING:second -->'
  reduce({ type: 'done', sessionId, answer, meta: { isInterrupted: true } })
  const assistant = state.messages.find(message => message.role === 'assistant')!
  const history = buildReplyBatchesFromHistory(sessionId, {
    messages: [...state.messages.filter(message => message.role === 'user'), { ...assistant, content: answer }],
    toolCallsByAssistantMessageId: {},
  })
  assert.deepEqual(comparableTimeline(state.replyBatches[0]!), expected)
  assert.deepEqual(comparableTimeline(history[0]!), expected)
  assert.deepEqual(state.messages.filter(message => message.role === 'user').map(message => message.id), ['first', 'second', 'queued'])

  reduce({ type: 'start', sessionId, meta: { turnId: 'turn-2' } })
  const beforeStale = state
  reduce({ type: 'steering_applied', sessionId, data: { ...first, messageId: 'stale' } })
  assert.equal(state, beforeStale)
})

test('runtime reducer settles thinking, tool, subagent, plan and completion state', () => {
  const state = reduceFixtureEvents()
  const batch = state.replyBatches[0]!

  assert.equal(state.waiting, false)
  assert.equal(state.streamingStarted, false)
  assert.equal(state.currentBatchId, '')
  assert.equal(state.planGenerating, false)
  assert.deepEqual(batch.timeline.map(entry => entry.kind), [
    'thinking', 'text', 'tool_start', 'tool_result', 'plan', 'text',
  ])
  assert.equal(batch.toolCalls[0]?.status, 'completed')
  assert.equal(batch.toolCalls[0]?.subagentTitle, 'Worker')
  assert.deepEqual(batch.toolCalls[0]?.subagentThinkings?.map(thinking => thinking.content), [
    'First child thought', 'Second child thought',
  ])
  assert.equal(batch.toolCalls[0]?.subagentThinkings?.every(thinking => thinking.done), true)
  assert.equal(batch.timeline.at(-1)?.kind, 'text')
  assert.equal(batch.durationMs, 9000)
})

test('streaming preserves historical messages and untouched error sets', () => {
  const initial = createEmptyChatRuntimeState()
  initial.messages.push(
    { id: 'history-user', sessionId: 'session-consistency', role: 'user', content: 'Question', createdAt: '' },
    { id: 'history-assistant', sessionId: 'session-consistency', role: 'assistant', content: 'Answer', createdAt: '' },
  )
  initial.assistantErrorIds.add('history-assistant')
  initial.failedUserMessageIds.add('history-user')
  const deps = testDeps()
  const started = startRuntime(initial)
  const thinking = reduceChatRuntimeEvent(started, { type: 'thinking_start', data: {} }, deps)
  const withThought = reduceChatRuntimeEvent(thinking, { type: 'thinking_chunk', data: { content: 'A thought' } }, deps)
  const withText = reduceChatRuntimeEvent(withThought, { type: 'chunk', chunk: 'New answer' }, deps)
  const done = reduceChatRuntimeEvent(withText, { type: 'done', sessionId: 'session-consistency', answer: 'Final answer' }, deps)

  assert.equal(thinking.messages, started.messages)
  assert.equal(withThought.messages, started.messages)
  assert.notEqual(withText.messages, withThought.messages)
  assert.notEqual(withText.messages[2], withThought.messages[2])
  assert.equal(withThought.messages[2]!.content, '')
  assert.equal(withText.messages[2]!.content, 'New answer')
  assert.equal(done.messages[2]!.content, 'Final answer')
  for (const state of [started, thinking, withThought, withText, done]) {
    assert.equal(state.messages[0], initial.messages[0])
    assert.equal(state.messages[1], initial.messages[1])
    assert.equal(state.assistantErrorIds, initial.assistantErrorIds)
    assert.equal(state.failedUserMessageIds, initial.failedUserMessageIds)
  }
})

test('runtime reducer records errors without mutating the previous state', () => {
  const previous = startRuntime()
  const deps = testDeps()
  const withText = reduceChatRuntimeEvent(previous, { type: 'chunk', chunk: 'partial' }, deps)
  const withTool = reduceChatRuntimeEvent(withText, {
    type: 'tool_call_start',
    data: { toolCallId: 'tool', toolName: 'file_read', command: 'read', params: {}, requiresApproval: false },
  }, deps)
  const next = reduceChatRuntimeEvent(withTool, {
    type: 'error', sessionId: 'session-consistency', error: 'provider failed',
  }, deps)

  assert.equal(next.messages[0], withTool.messages[0])
  assert.equal(next.messages[0]?.content, 'partial')
  assert.equal(withTool.replyBatches[0]?.toolCalls[0]?.status, 'executing')
  assert.equal(next.replyBatches[0]?.toolCalls[0]?.status, 'error')
  assert.deepEqual(next.replyBatches[0]?.timeline.map(entry => entry.kind), ['text', 'tool_start', 'tool_result', 'notice'])
  const notice = next.replyBatches[0]?.timeline.at(-1)
  assert.equal(notice?.kind === 'notice' && notice.tone, 'error')
  assert.equal(notice?.kind === 'notice' && notice.content, 'provider failed')
  assert.equal(next.replyBatches[0]?.collapsed, false)
  assert.equal(next.assistantErrorIds.has(next.messages[0]!.id), true)
  assert.equal(next.currentBatchId, '')
  assert.equal(next.waiting, false)
})

test('runtime reducer records a standalone failure before a reply starts', () => {
  const next = reduceChatRuntimeEvent(createEmptyChatRuntimeState(), {
    type: 'error', sessionId: 'session-consistency', error: ' ',
  }, testDeps())

  assert.equal(next.replyBatches.length, 0)
  assert.equal(next.messages[0]?.role, 'assistant')
  assert.equal(next.messages[0]?.content, 'Unknown error')
  assert.equal(next.assistantErrorIds.has(next.messages[0]!.id), true)
})

test('runtime reducer keeps plan body separate from done confirmation and reply timing', () => {
  let state = startRuntime()
  const deps = testDeps()
  state = reduceChatRuntimeEvent(state, { type: 'plan_body', content: '# Plan body' }, deps)
  state = reduceChatRuntimeEvent(state, {
    type: 'done', sessionId: 'session-consistency', answer: '',
    meta: { planId: 'plan-1', planBody: '# Plan body', finishedAt: '2026-04-29T01:00:09Z', durationMs: 9000 },
  }, deps)

  assert.deepEqual(state.pendingPlanConfirmation, {
    sessionId: 'session-consistency', planId: 'plan-1', content: '# Plan body',
  })
  assert.deepEqual(state.replyBatches[0]?.timeline.map(entry => entry.kind), ['plan'])
  assert.equal(state.replyBatches[0]?.startedAt, Date.parse('2026-04-29T01:00:00Z'))
  assert.equal(state.replyBatches[0]?.finishedAt, Date.parse('2026-04-29T01:00:09Z'))
  assert.equal(state.replyBatches[0]?.durationMs, 9000)
})

test('live WebSocket reduction matches persisted history projection', () => {
  const live = reduceFixtureEvents().replyBatches[0]!
  const message = {
    id: 'assistant-1', sessionId: fixture.sessionId, role: 'assistant' as const,
    content: fixture.history.content, createdAt: '2026-04-29T01:00:00Z',
  }
  const replayed = buildReplyBatchesFromHistory(fixture.sessionId, {
    messages: [message],
    toolCallsByAssistantMessageId: { [message.id]: fixture.history.toolCalls },
    thinkingByAssistantMessageId: { [message.id]: fixture.history.thinking },
    hasMore: false,
  })[0]!

  assert.deepEqual(comparableTimeline(live), comparableTimeline(replayed))
  assert.deepEqual(comparableTimeline(live).map(entry => entry.kind), [
    'thinking', 'text', 'tool', 'plan', 'text',
  ])
  assert.equal(live.toolCalls[0]?.subagentThinkings?.length, 2)
})

test('tracks root thinking, suspends metrics for approval and uses exact done values', () => {
  let now = 1_000
  const deps = { ...testDeps(), now: () => now }
  const sessionId = 'session-metrics'
  let state = createEmptyChatRuntimeState()
  const reduce = (event: ChatRuntimeEvent) => { state = reduceChatRuntimeEvent(state, event, deps) }
  reduce({ type: 'start', sessionId })
  now = 1_400
  reduce({ type: 'thinking_chunk', data: { content: 'thinking' } })
  now = 2_000
  reduce({ type: 'tool_call_start', data: { toolCallId: 'tool', toolName: 'exec', command: 'run', params: {}, requiresApproval: true } })
  assert.equal(state.replyBatches[0]?.metricsTracker?.elapsed, 600)
  now = 30_000
  reduce({ type: 'thinking_chunk', data: { content: 'nested output', parentToolCallId: 'tool', subagentRunId: 'nested' } })
  assert.equal(state.replyBatches[0]?.metricsTracker?.activeSince, undefined)
  const exact = { ttftMs: 300, generationMs: 1250, outputTokens: 25, tokensPerSecond: 20 }
  reduce({ type: 'done', sessionId, answer: 'done', meta: { metrics: exact } })
  assert.equal(state.replyBatches[0]?.metricsTracker, undefined)
  assert.deepEqual(state.replyBatches[0]?.metrics, exact)
})
