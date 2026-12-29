import assert from 'node:assert/strict'
import { after, before, beforeEach, test, type TestContext } from 'node:test'
import { createPinia, setActivePinia } from 'pinia'
import { createRenderer, nextTick, ssrContextKey, watch, type ComponentOptions } from 'vue'
import { createServer, type ViteDevServer } from 'vite'
import { placeReplyCompactions } from '../src/utils/contextCompactionTimeline'

let server: ViteDevServer
let useChatStore: typeof import('../src/stores/chat').useChatStore
let sessionAPI: typeof import('../src/api/chat').sessionAPI
let toastState: typeof import('../src/composables/useToast').toastState
const histories = new Map<string, import('../src/api/chat').SessionHistoryPayload>()

class MockWebSocket {
  static OPEN = 1
  static instances: MockWebSocket[] = []
  readyState = 0
  closed = false
  sent: Record<string, unknown>[] = []
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  constructor(_url: string) { MockWebSocket.instances.push(this) }
  open() { this.readyState = 1; this.onopen?.() }
  send(data: string) { this.sent.push(JSON.parse(data)) }
  close() { this.closed = true; this.readyState = 3; this.onclose?.() }
  emit(type: string, sessionId: string, data: Record<string, unknown> = {}) {
    if (type === 'done') histories.set(sessionId, {
      messages: [
        { id: `user-db-${sessionId}`, sessionId, role: 'user', content: 'persisted user', seq: 1, createdAt: '' },
        { id: `assistant-db-${sessionId}`, sessionId, role: 'assistant', content: String(data.answer || ''), seq: 2, createdAt: '' },
      ], toolCallsByAssistantMessageId: {}, hasMore: false,
    })
    const timing = type === 'start' ? { turnId: 'turn-' + sessionId, startedAt: '2026-04-29T01:02:03Z' } : {}
    this.onmessage?.({ data: JSON.stringify({ type, sessionId, ...timing, ...data }) })
  }
}

before(async () => {
  // Vite resolves the app's aliases and import.meta.env, so these tests exercise the actual store and socket dispatcher.
  server = await createServer({ server: { middlewareMode: true, ws: false }, appType: 'custom' })
  ;({ useChatStore } = await server.ssrLoadModule('/src/stores/chat.ts'))
  ;({ sessionAPI } = await server.ssrLoadModule('/src/api/chat.ts'))
  ;({ toastState } = await server.ssrLoadModule('/src/composables/useToast.ts'))
})
after(async () => { await server.close() })
beforeEach(() => {
  const storage = new Map<string, string>()
  const sessionStorage = new Map<string, string>()
  storage.set('slimebot:auth:token', 'test-token')
  Object.assign(globalThis, {
    WebSocket: MockWebSocket,
    location: { protocol: 'http:', host: 'test.local' },
    document: { visibilityState: 'visible' },
    window: {
      slimebotDesktop: {},
      localStorage: { getItem: (key: string) => storage.get(key) || null, setItem: (key: string, value: string) => storage.set(key, value), removeItem: (key: string) => storage.delete(key) },
      sessionStorage: { getItem: (key: string) => sessionStorage.get(key) ?? null, setItem: (key: string, value: string) => sessionStorage.set(key, value), removeItem: (key: string) => sessionStorage.delete(key) },
      setInterval: () => 1, clearInterval: () => {}, setTimeout: () => 2, clearTimeout: () => {},
    },
  })
  Object.assign(globalThis, { localStorage: window.localStorage })
  MockWebSocket.instances = []
  histories.clear()
  sessionAPI.get = async (id) => ({ id, name: id, updatedAt: '' })
  sessionAPI.list = async () => ({ sessions: ['a', 'b'].map(id => ({ id, name: id, updatedAt: '' })), hasMore: false })
  sessionAPI.history = async (id) => histories.get(id) || { messages: [], toolCallsByAssistantMessageId: {}, hasMore: false }
  sessionAPI.create = async () => ({ id: 'new', name: 'new', updatedAt: '' })
  setActivePinia(createPinia())
})

async function select(store: ReturnType<typeof useChatStore>, id: string) {
  try { await store.selectSession(id) } catch (error) { throw (error as Error).cause || error }
  const socket = MockWebSocket.instances.at(-1)!
  socket.open()
  return socket
}

test('model retry events affect only their own active session', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')
  const retry = { attempt: 1, maxAttempts: 5, delayMs: 2000, reason: 'HTTP 429 Rate Limit' }
  socket.emit('start', 'a')
  socket.emit('model_retry', 'b', retry)
  assert.equal(store.modelRetry, null)
  socket.emit('model_retry', 'a', retry)
  assert.deepEqual(store.modelRetry, retry)
  socket.emit('chunk', 'a', { content: 'resumed' })
  assert.equal(store.modelRetry, null)
  socket.emit('model_retry', 'a', { ...retry, attempt: 2 })
  assert.equal(store.modelRetry?.attempt, 2)
  socket.emit('stopping', 'a')
  assert.equal(store.modelRetry, null)
})

test('live questions and manual approvals notify once after reduction and ignore replay or background sessions', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  store.setChatViewActive(true)
  const socket = await select(store, 'a')
  const notifications: string[] = []
  const stop = watch(() => store.liveManualApproval, value => {
    if (value) {
      if (value.toolCallId === 'question') {
        assert.equal(store.pendingQuestions?.toolCallId, value.toolCallId)
      } else {
        assert.ok(store.pendingApprovalToolCallIds.includes(value.toolCallId))
      }
      notifications.push(value.toolCallId)
    }
  }, { flush: 'sync' })
  t.after(stop)
  const live = new Date().toISOString()
  const manual = { toolName: 'exec', requiresApproval: true }
  socket.emit('start', 'a')
  socket.emit('tool_call_start', 'a', { ...manual, toolCallId: 'replayed', startedAt: '2026-04-29T01:02:03Z' })
  socket.emit('tool_call_start', 'a', { ...manual, toolCallId: 'secret', toolName: 'request_secret', startedAt: live })
  const question = {
    ...manual, toolCallId: 'question', toolName: 'ask_questions', startedAt: live,
    params: { questions: JSON.stringify([{ id: 'q', question: 'Continue?', options: ['yes'] }]) },
  }
  socket.emit('tool_call_start', 'a', question)
  socket.emit('tool_call_start', 'a', question)
  socket.emit('tool_call_start', 'a', { ...manual, toolCallId: 'team', teamRunId: 'team-run', startedAt: live })
  socket.emit('tool_call_start', 'a', { ...manual, toolCallId: 'manual', startedAt: live })
  socket.emit('tool_call_start', 'a', { ...manual, toolCallId: 'manual', startedAt: live })
  socket.emit('tool_call_start', 'a', { ...manual, toolCallId: 'review', reviewStatus: 'reviewing', startedAt: live })
  socket.emit('tool_call_review', 'a', { ...manual, toolCallId: 'review', reviewStatus: 'needs_user' })
  socket.emit('tool_call_approval_required', 'a', { ...manual, toolCallId: 'review', reviewStatus: 'needs_user', requiredAt: live })
  socket.emit('tool_call_approval_required', 'a', { ...manual, toolCallId: 'review', reviewStatus: 'needs_user', requiredAt: live })
  assert.deepEqual(notifications, ['question', 'manual', 'review'])
  await select(store, 'b')
  socket.emit('tool_call_start', 'a', { ...manual, toolCallId: 'background', startedAt: live })
  await store.selectSession('a')
  assert.deepEqual(notifications, ['question', 'manual', 'review'])
})

test('model retry flushes queued animation frame chunks before rolling them back', async t => {
  const frames = new Map<number, FrameRequestCallback>()
  const { requestAnimationFrame, cancelAnimationFrame } = globalThis
  Object.assign(globalThis, {
    requestAnimationFrame: (callback: FrameRequestCallback) => {
      frames.set(1, callback)
      return 1
    },
    cancelAnimationFrame: (id: number) => frames.delete(id),
  })
  t.after(() => Object.assign(globalThis, { requestAnimationFrame, cancelAnimationFrame }))
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')
  socket.emit('start', 'a')
  socket.emit('chunk', 'a', { content: 'keep😀' })
  socket.emit('tool_call_start', 'a', { toolCallId: 'tool', toolName: 'read', requiresApproval: false })
  socket.emit('tool_call_result', 'a', { toolCallId: 'tool', status: 'completed', output: 'result' })
  socket.emit('thinking_start', 'a')
  socket.emit('thinking_chunk', 'a', { content: 'failed thought' })
  socket.emit('chunk', 'a', { content: '废' })
  socket.emit('chunk', 'a', { content: '😀' })
  assert.equal(frames.size, 1)
  assert.equal(store.messages.at(-1)?.content, 'keep😀')
  socket.emit('model_retry', 'a', {
    attempt: 1, maxAttempts: 5, delayMs: 1000, reason: 'Connection closed early',
    resetStream: true, discardTextUtf16: 3, discardThinking: true,
  })
  assert.equal(frames.size, 0)
  assert.equal(store.messages.at(-1)?.content, 'keep😀')
  assert.deepEqual(store.replyBatches[0]?.timeline.map(entry => entry.kind), ['text', 'tool_start', 'tool_result'])
  assert.equal(store.modelRetry?.attempt, 1)
  socket.emit('chunk', 'a', { content: 'replacement' })
  assert.equal(store.messages.at(-1)?.content, 'keep😀replacement')
  assert.equal(store.modelRetry, null)
})

test('session broadcasts reconcile local prompts, add remote prompts and reload after a remote rollback', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  const socket = await select(store, 'a')
  await store.sendMessage('same prompt', 'model')
  const submissionId = socket.sent.at(-1)?.submissionId
  assert.ok(submissionId)
  const createdAt = '2026-04-29T01:02:03Z'
  const local = { messageId: 'saved-local', submissionId, content: 'same prompt', seq: 1, createdAt }
  socket.emit('user_message', 'a', local)
  socket.emit('user_message', 'a', local)
  socket.emit('user_message', 'a', {
    messageId: 'saved-remote', content: 'same prompt', seq: 2, createdAt,
    attachments: [{ id: 'image', name: 'image.png', ext: 'png', sizeBytes: 5, mimeType: 'image/png', iconType: 'image', contentHash: 'hash' }],
  })
  socket.emit('user_message', 'b', { ...local, messageId: 'other-session' })
  assert.deepEqual(store.messages.map(item => item.id), ['saved-local', 'saved-remote'])
  assert.equal(store.messages[0]?.createdAt, createdAt)
  assert.equal(store.messages[1]?.attachments?.[0]?.previewUrl, '/api/sessions/a/attachments/image')
  assert.ok(store.historyNavItems.some(item => item.id === 'saved-remote'))
  socket.emit('start', 'a')
  socket.emit('start', 'a')
  assert.equal(store.replyBatches.length, 1)
  socket.emit('tool_call_start', 'a', {
    toolCallId: 'question', toolName: 'ask_questions', requiresApproval: true,
    params: { questions: JSON.stringify([{ id: 'q', question: 'Continue?', options: ['yes'] }]) },
  })
  assert.equal(store.pendingQuestions?.toolCallId, 'question')
  socket.emit('tool_call_result', 'a', { toolCallId: 'question', status: 'completed' })
  assert.equal(store.pendingQuestions, null)
  socket.emit('done', 'a', { answer: 'answer', planId: 'plan', planBody: '# Plan' })
  assert.equal(store.pendingPlanConfirmation?.planId, 'plan')
  socket.emit('plan_status', 'b', { planId: 'plan', status: 'approved' })
  assert.equal(store.pendingPlanConfirmation?.planId, 'plan')
  socket.emit('plan_status', 'a', { planId: 'plan', status: 'approved' })
  assert.equal(store.pendingPlanConfirmation, null)

  const kept = { id: 'saved-local', sessionId: 'a', role: 'user', content: 'same prompt', seq: 1, createdAt } as const
  histories.set('a', { messages: [kept], toolCallsByAssistantMessageId: {}, hasMore: false })
  socket.emit('session_sync', 'b', { reason: 'rollback' })
  assert.equal(store.messages.length, 3)
  socket.emit('session_sync', 'a', { reason: 'rollback' })
  await new Promise<void>(resolve => setImmediate(resolve))
  assert.deepEqual(store.messages.map(item => item.id), ['saved-local'])
  assert.equal(store.replyBatches.length, 0)
})

test('reconnecting replays an active foreground turn into its original assistant bubble', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  let retry: (() => void) | undefined
  Object.assign(window, { setTimeout: (callback: () => void) => { retry = callback; return 1 } })
  const original = await select(store, 'a')
  const user = { messageId: 'user-live', content: 'Live prompt', seq: 1, createdAt: '2026-04-29T01:00:00Z' }
  original.emit('user_message', 'a', user)
  original.emit('start', 'a')
  original.emit('chunk', 'a', { content: 'partial' })
  const assistantId = store.messages.at(-1)?.id
  original.close()

  assert.ok(retry)
  retry()
  const reconnected = MockWebSocket.instances.at(-1)!
  reconnected.open()
  reconnected.emit('user_message', 'a', user)
  reconnected.emit('start', 'a')
  reconnected.emit('chunk', 'a', { content: 'partial and complete' })
  assert.deepEqual(store.messages.map(item => item.id), ['user-live', assistantId])
  assert.equal(store.messages.at(-1)?.content, 'partial and complete')
  assert.equal(store.replyBatches.length, 1)
})

for (const cached of [false, true]) {
  test(`selecting a ${cached ? 'cached' : 'new'} session loads history before remote replay`, async t => {
    const store = useChatStore()
    t.after(() => store.disconnectSocket())
    t.mock.method(sessionAPI, 'historyNav', async () => [])
    if (cached) await select(store, 'a')
    await select(store, 'b')
    const socketCount = MockWebSocket.instances.length
    const createdAt = '2026-04-29T01:00:00Z'
    const prior = { id: 'prior', sessionId: 'a', role: 'assistant', content: 'Prior answer', seq: 1, createdAt } as const
    const missed = { ...prior, id: 'missed', content: 'Answer saved before subscribing', seq: 2 }
    const prompt = { ...prior, id: 'live', role: 'user', content: 'Remote prompt', seq: 3 } as const
    let resolveHistory!: (history: import('../src/api/chat').SessionHistoryPayload) => void
    t.mock.method(sessionAPI, 'history', () => new Promise(resolve => { resolveHistory = resolve }))
    const selecting = store.selectSession('a')
    await new Promise(resolve => setImmediate(resolve))
    assert.equal(store.currentSessionId, 'b')
    assert.equal(MockWebSocket.instances.length, socketCount)
    resolveHistory({ messages: [prior], toolCallsByAssistantMessageId: {}, hasMore: false })
    await selecting
    const socket = MockWebSocket.instances.at(-1)!
    socket.open()
    socket.emit('background_tasks', 'a', { tasks: [] })
    socket.emit('user_message', 'a', { messageId: prompt.id, content: prompt.content, seq: prompt.seq, createdAt })
    socket.emit('start', 'a')
    socket.emit('chunk', 'a', { content: 'Remote partial answer' })
    resolveHistory({ messages: [missed, prompt], toolCallsByAssistantMessageId: {}, hasMore: false })
    await new Promise(resolve => setImmediate(resolve))
    assert.deepEqual(store.messages.map(message => message.content), ['Prior answer', missed.content, 'Remote prompt', 'Remote partial answer'])
    assert.deepEqual(store.replyBatches.map(batch => batch.assistantMessageId), [prior.id, missed.id, store.messages.at(-1)?.id])
    assert.equal(store.waiting, true)
  })
}

test('replays steering onto a bubble already loaded from history after refresh or reconnect', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  let retry!: () => void
  Object.assign(window, { setTimeout: (callback: () => void) => { retry = callback; return 1 } })
  const guidance = { id: 'guide', sessionId: 'a', role: 'user', content: 'Run the tests.', seq: 2, createdAt: '' } as const
  histories.set('a', { messages: [guidance], toolCallsByAssistantMessageId: {}, hasMore: false })
  const change = { messageId: guidance.id, content: guidance.content, turnId: 'turn-a', submissionId: 'steer-1' }
  const original = await select(store, 'a')
  original.emit('start', 'a')
  original.emit('steer_accepted', 'a', { change })
  assert.equal(store.messages.find(message => message.id === guidance.id)?.steeringTurnId, change.turnId)
  original.close()
  assert.equal(store.activeTurnId, '')
  assert.equal(store.messages.find(message => message.id === guidance.id)?.steeringTurnId, undefined)

  retry()
  const reconnected = MockWebSocket.instances.at(-1)!
  reconnected.open()
  reconnected.emit('background_tasks', 'a', { tasks: [] })
  reconnected.emit('start', 'a')
  reconnected.emit('steer_accepted', 'a', { change })
  assert.equal(store.messages.find(message => message.id === guidance.id)?.steeringTurnId, change.turnId)
  reconnected.emit('steer_applied', 'a', { change })
  // The acceptance can arrive again after application when the sender retries.
  reconnected.emit('steer_accepted', 'a', { change })
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(store.messages.filter(message => message.id === guidance.id).length, 1)
  assert.equal(store.messages.find(message => message.id === guidance.id)?.steeringTurnId, undefined)
  assert.deepEqual(store.replyBatches[0]?.timeline, [{ id: 'steering:guide', kind: 'steering', messageId: 'guide' }])
})

test('a turn that ends while the desktop connection is suspended leaves no pending guidance on resume', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  const original = await select(store, 'a')
  const guidance = { id: 'guide', sessionId: 'a', role: 'user', content: 'Run the tests.', seq: 2, createdAt: '' } as const
  original.emit('start', 'a')
  original.emit('steer_accepted', 'a', {
    change: { messageId: guidance.id, content: guidance.content, turnId: 'turn-a', submissionId: 'steer-1' },
  })
  assert.equal(store.messages.find(message => message.id === guidance.id)?.steeringTurnId, 'turn-a')
  store.setAppClosing(true)

  const answer = { ...guidance, id: 'answer', role: 'assistant' as const, content: 'Finished.', seq: 3 }
  histories.set('a', { messages: [guidance, answer], toolCallsByAssistantMessageId: {}, hasMore: false })
  store.setAppClosing(false)
  const resumed = MockWebSocket.instances.at(-1)!
  resumed.open()
  resumed.emit('background_tasks', 'a', { tasks: [] })
  await new Promise(resolve => setImmediate(resolve))

  assert.equal(store.activeTurnId, '')
  assert.equal(store.waiting, false)
  assert.deepEqual(store.messages.map(message => [message.id, message.steeringTurnId]), [
    [guidance.id, undefined], [answer.id, undefined],
  ])
})

test('reconnect restores missing history while a replayed turn is still streaming', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  let retry!: () => void
  Object.assign(window, { setTimeout: (callback: () => void) => { retry = callback; return 1 } })
  const original = await select(store, 'a')
  const createdAt = '2026-04-29T01:00:00Z'
  const prompt = { id: 'live', sessionId: 'a', role: 'user', content: 'Remote prompt', seq: 3, createdAt } as const
  const userEvent = { messageId: prompt.id, content: prompt.content, seq: prompt.seq, createdAt }
  original.emit('user_message', 'a', userEvent)
  original.emit('start', 'a')
  original.emit('chunk', 'a', { content: 'Original partial answer' })
  const assistantId = store.messages.at(-1)?.id
  original.close()
  retry()

  let resolveHistory!: (history: import('../src/api/chat').SessionHistoryPayload) => void
  t.mock.method(sessionAPI, 'history', () => new Promise(resolve => { resolveHistory = resolve }))
  const socket = MockWebSocket.instances.at(-1)!
  socket.open()
  socket.emit('background_tasks', 'a', { tasks: [] })
  socket.emit('user_message', 'a', userEvent)
  socket.emit('start', 'a')
  socket.emit('chunk', 'a', { content: 'Replayed partial answer' })
  const priorPrompt = { ...prompt, id: 'prior-prompt', content: 'Earlier question', seq: 1 }
  const priorReply = { ...prompt, id: 'prior-reply', role: 'assistant' as const, content: 'Earlier answer', seq: 2 }
  resolveHistory({ messages: [priorPrompt, priorReply, prompt], toolCallsByAssistantMessageId: {}, hasMore: false })
  await new Promise(resolve => setImmediate(resolve))

  assert.deepEqual(store.messages.map(message => message.id), [priorPrompt.id, priorReply.id, prompt.id, assistantId])
  assert.equal(store.messages.at(-1)?.content, 'Replayed partial answer')
  assert.equal(store.waiting, true)
  assert.deepEqual(store.replyBatches.map(batch => batch.assistantMessageId), [priorReply.id, assistantId])
  socket.emit('chunk', 'a', { content: ' continues' })
  assert.equal(store.messages.at(-1)?.content, 'Replayed partial answer continues')
})

async function mountNetworkNotice(t: TestContext, store: ReturnType<typeof useChatStore>) {
  const { useHomeNetworkNotice } = await server.ssrLoadModule('/src/composables/home/useHomeNetworkNotice.ts') as typeof import('../src/composables/home/useHomeNetworkNotice')
  const { i18n } = await server.ssrLoadModule('/src/i18n.ts') as typeof import('../src/i18n')
  const warning = t.mock.fn<(message: string) => void>()
  let badge = ''
  const renderer = createRenderer({
    createComment: () => ({}), createElement: () => ({}),
    createText: text => { badge = text; return {} },
    setText: (_node, text) => { badge = text }, setElementText: () => {},
    insert: () => {}, remove: () => {}, patchProp: () => {},
    parentNode: () => null, nextSibling: () => null,
  })
  const app = renderer.createApp({
    setup() {
      const { networkStatusText } = useHomeNetworkNotice({
        store,
        t: key => i18n.global.t(key),
        toast: { warning, info: () => {}, success: () => {}, error: () => {} },
      })
      return () => networkStatusText.value
    },
  })
  app.mount({})
  t.after(() => app.unmount())
  return { warning, badge: () => badge }
}

test('app closing clears the core service notice timer and suspends sockets until recovery', async t => {
  const timers = new Map<number, () => void>()
  let timerId = 0
  t.mock.method(window, 'setTimeout', (callback: () => void) => {
    timers.set(++timerId, callback)
    return timerId
  })
  t.mock.method(window, 'clearTimeout', (id: number) => timers.delete(id))
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const { badge, warning } = await mountNetworkNotice(t, store)

  store.connectSocket()
  await nextTick()
  assert.equal(timers.size, 1)
  const pendingNotice = [...timers.values()][0]!
  store.setAppClosing(true)
  assert.equal(timers.size, 0)
  assert.equal(MockWebSocket.instances[0]?.closed, true)
  store.connectSocket()
  pendingNotice()
  await nextTick()
  assert.equal(MockWebSocket.instances.length, 1)
  assert.equal(badge(), '')
  assert.equal(warning.mock.callCount(), 0)

  store.setAppClosing(false)
  const resumed = MockWebSocket.instances[1]!
  resumed.open()
  await nextTick()
  resumed.close()
  await nextTick()
  assert.equal(badge(), '核心服务重连中')
  assert.deepEqual(warning.mock.calls.map(call => call.arguments), [['核心服务连接中断，正在尝试重连…']])

  store.setAppClosing(true)
  await nextTick()
  assert.equal(badge(), '')
  assert.equal(warning.mock.callCount(), 1)
  assert.equal(timers.size, 0)
})

test('a ready update opens confirmation and an installer rejection resumes chat', async t => {
  const { i18n } = await server.ssrLoadModule('/src/i18n.ts') as typeof import('../src/i18n')
  const { default: settingsTab } = await server.ssrLoadModule('/src/components/settings/SettingsUpdateTab.vue')
  const { default: installDialog } = await server.ssrLoadModule('/src/components/settings/UpdateInstallDialog.vue')
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')
  const pending = Promise.withResolvers<never>()
  const updateApply = t.mock.fn((target?: string) => {
    assert.equal(target, 'v2.2.3')
    assert.equal(store.appClosing, true)
    assert.equal(socket.closed, true)
    return pending.promise
  })
  Object.assign(window.slimebotDesktop!, {
    platform: 'win32',
    updateCheck: async () => ({ current: 'v2.2.2', latest: 'v2.2.3', updateAvailable: true, canApply: true }),
    updateJob: async () => ({ phase: 'ready', target: 'v2.2.3' }),
    updateApply,
  })
  const renderer = createRenderer({
    createComment: () => ({}), createElement: () => ({}), createText: () => ({}),
    setText: () => {}, setElementText: () => {}, insert: () => {}, remove: () => {},
    patchProp: () => {}, parentNode: () => null, nextSibling: () => null,
  })
  function mountSetup(component: ComponentOptions, props?: Record<string, unknown>) {
    const app = renderer.createApp({ ...component, render: () => null }, props)
    app.use(i18n)
    app.provide(ssrContextKey, {})
    const instance = app.mount({})
    t.after(() => app.unmount())
    return instance.$.setupState
  }
  const settings = mountSetup(settingsTab)
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(settings.installDialogVisible, false)
  await settings.runPrimaryUpdateAction()
  assert.equal(settings.installDialogVisible, true)
  assert.equal(updateApply.mock.callCount(), 0)
  assert.equal(store.appClosing, false)

  const dialog = mountSetup(installDialog, { visible: true, current: 'v2.2.2', latest: 'v2.2.3' })
  assert.equal(dialog.submitting, false)
  const applying = dialog.installUpdate()
  assert.equal(dialog.submitting, true)
  await dialog.installUpdate()
  assert.equal(updateApply.mock.callCount(), 1)
  pending.reject(new Error('Could not start installer'))
  await applying
  assert.equal(dialog.submitting, false)
  assert.equal(dialog.errorMessage, i18n.global.t('updateApplyFailed'))
  assert.equal(store.appClosing, false)
  assert.equal(MockWebSocket.instances.length, 2)
})

test('jumping to older history and back to latest keeps the session connected without a network notice', async t => {
  const store = useChatStore()
  const { warning, badge } = await mountNetworkNotice(t, store)
  const older = { id: 'older', sessionId: 'a', role: 'user', content: 'Older message', seq: 1, createdAt: '2026-01-01T00:00:00Z' } as const
  const following = { ...older, id: 'following', content: 'Following message', seq: 2, createdAt: '2026-01-01T00:00:01Z' }
  const latest = { ...older, id: 'latest', content: 'Latest message', seq: 3, createdAt: '2026-01-01T00:00:02Z' }
  t.mock.method(sessionAPI, 'historyNav', async () => [older, following, latest])
  sessionAPI.history = async (_id, query) => {
    let messages = [latest]
    if (query?.beforeSeq) messages = [older]
    if (query?.afterSeq) messages = [following]
    return { messages, toolCallsByAssistantMessageId: {}, hasMore: !query?.beforeSeq }
  }
  const socket = await select(store, 'a')
  await nextTick()
  const statusChanges: string[] = []
  const stopWatching = watch(() => store.connectionStatus, status => statusChanges.push(status), { flush: 'sync' })
  t.after(() => {
    stopWatching()
    store.disconnectSocket()
  })
  assert.deepEqual(store.messages.map(message => message.id), [latest.id])

  await store.selectSession('a', {
    sessionId: 'a', sessionName: 'a', messageId: older.id, snippet: older.content,
    createdAt: older.createdAt, seq: older.seq,
  })
  assert.deepEqual(store.messages.map(message => message.id), [older.id, following.id])
  assert.equal(store.focusedMessageId, older.id)
  assert.equal(store.hasNewerHistory, true)
  assert.equal(store.connectionStatus, 'connected')
  assert.equal(badge(), '')
  assert.equal(warning.mock.callCount(), 0)

  await store.selectSession('a')
  assert.deepEqual(store.messages.map(message => message.id), [latest.id])
  assert.equal(store.hasNewerHistory, false)
  assert.equal(socket.closed, false)
  assert.deepEqual(MockWebSocket.instances, [socket])
  assert.deepEqual(socket.sent, [{ type: 'watch_session', sessionId: 'a' }])
  assert.deepEqual(statusChanges, [])
  assert.equal(badge(), '')
  assert.equal(warning.mock.callCount(), 0)

  socket.close()
  await nextTick()
  assert.equal(badge(), '核心服务重连中')
  assert.deepEqual(warning.mock.calls.map(call => call.arguments), [['核心服务连接中断，正在尝试重连…']])
})

for (const last of [false, true]) {
  test(`deleting the ${last ? 'last' : 'current'} session discards old socket callbacks and connects the draft quietly`, async t => {
    const store = useChatStore()
    const timers = new Map<number, { callback: () => void; delay: number }>()
    let timerId = 0
    Object.assign(window, {
      setTimeout(callback: () => void, delay: number) {
        timers.set(++timerId, { callback, delay })
        return timerId
      },
      clearTimeout(id: number) { timers.delete(id) },
    })
    const { warning, badge } = await mountNetworkNotice(t, store)
    t.after(() => store.disconnectSocket())
    t.mock.method(sessionAPI, 'remove', async () => ({}))
    const a = await select(store, 'a')
    store.sessions = (last ? ['a'] : ['a', 'b']).map(id => ({ id, name: id, updatedAt: '' }))
    await nextTick()
    const stale = a.onclose!

    await store.deleteSession('a')
    await nextTick()
    assert.equal(store.currentSessionId, undefined)
    assert.equal(a.closed, true)
    assert.deepEqual(store.sessions.map(session => session.id), last ? [] : ['b'])
    assert.equal(badge(), '')
    const oldNotice = [...timers.values()].find(timer => timer.delay === 1500)?.callback
    assert.ok(oldNotice)
    const draft = MockWebSocket.instances.at(-1)!
    draft.open()
    await nextTick()
    stale()
    oldNotice()
    assert.equal(timers.size, 0)
    assert.equal(warning.mock.callCount(), 0)
    assert.equal(store.connectionStatus, 'connected')

    draft.close()
    await nextTick()
    assert.equal(badge(), '核心服务重连中')
    assert.equal(warning.mock.callCount(), 1)
    const retry = [...timers.values()].find(timer => timer.delay === 1000)?.callback
    assert.ok(retry)
    retry()
    MockWebSocket.instances.at(-1)!.open()
    await nextTick()
    assert.equal(badge(), '')
    assert.equal(store.connectionStatus, 'connected')
  })
}

test('deleting a non-current session keeps the current socket and cancels the deleted session retry', async t => {
  const store = useChatStore()
  const { warning, badge } = await mountNetworkNotice(t, store)
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'remove', async () => ({}))
  const a = await select(store, 'a')
  await store.sendMessage('keep A running', 'model')
  const b = await select(store, 'b')
  await nextTick()

  let retry: (() => void) | undefined
  Object.assign(window, { setTimeout(callback: () => void) { retry = callback; return 1 } })
  a.close()
  assert.ok(retry)
  await store.deleteSession('a')
  retry()
  await nextTick()
  assert.deepEqual(MockWebSocket.instances, [a, b])
  assert.equal(store.currentSessionId, 'b')
  assert.equal(store.connectionStatus, 'connected')
  assert.equal(b.closed, false)
  assert.equal(badge(), '')
  assert.equal(warning.mock.callCount(), 0)
})

test('switching to a different session releases the previous idle socket', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const a = await select(store, 'a')
  const b = await select(store, 'b')
  assert.notEqual(a, b)
  assert.equal(a.closed, true)
  assert.equal(b.closed, false)
  assert.deepEqual(b.sent, [{ type: 'watch_session', sessionId: 'b' }])
})

test('a missing platform history preserves its connection until opening a new draft', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const id = 'im-platform-session'
  const socket = await select(store, id)
  sessionAPI.history = async () => { throw new Error('missing history') }

  await store.selectSession(id)
  assert.equal(store.currentSessionId, id)
  assert.equal(store.connectionStatus, 'connected')
  assert.equal(socket.closed, false)
  assert.deepEqual(MockWebSocket.instances, [socket])

  store.resetToNewSession()
  assert.equal(store.currentSessionId, undefined)
  assert.equal(socket.closed, true)
})

test('stream chunks render once per frame and flush in wire order at event boundaries', async t => {
  const frames = new Map<number, FrameRequestCallback>()
  let frameId = 0
  const { requestAnimationFrame, cancelAnimationFrame } = globalThis
  Object.assign(globalThis, {
    requestAnimationFrame: (callback: FrameRequestCallback) => {
      frames.set(++frameId, callback)
      return frameId
    },
    cancelAnimationFrame: (id: number) => { frames.delete(id) },
  })
  t.after(() => Object.assign(globalThis, { requestAnimationFrame, cancelAnimationFrame }))

  const store = useChatStore()
  const socket = await select(store, 'a')
  socket.emit('start', 'a')
  socket.emit('thinking_start', 'a')
  const messages = store.messages
  let batchChanges = 0
  const unwatch = watch(() => store.replyBatches, () => { batchChanges++ }, { flush: 'sync' })
  t.after(unwatch)
  t.after(() => store.disconnectSocket())

  socket.emit('thinking_chunk', 'a', { content: 'First ' })
  socket.emit('thinking_chunk', 'a', { content: 'thought' })
  assert.equal(batchChanges, 0)
  assert.equal(frames.size, 1)
  const [id, renderFrame] = [...frames][0]!
  frames.delete(id)
  renderFrame(0)
  assert.equal(batchChanges, 1)
  assert.equal(store.messages, messages)
  const renderedThought = store.replyBatches[0]!.timeline[0]
  assert.equal(renderedThought?.kind, 'thinking')
  assert.equal(renderedThought.content, 'First thought')

  socket.emit('thinking_chunk', 'a', { content: ' continued' })
  socket.emit('chunk', 'a', { content: 'Answer' })
  socket.emit('thinking_chunk', 'a', { content: 'too late' })
  socket.emit('tool_call_start', 'a', { toolCallId: 'parent-a', toolName: 'subagent' })
  const [thought, answer, toolStart] = store.replyBatches[0]!.timeline
  assert.equal(frames.size, 0)
  assert.equal(thought?.kind, 'thinking')
  assert.equal(thought.content, 'First thought continued')
  assert.equal(thought.done, true)
  assert.equal(answer?.kind, 'text')
  assert.equal(answer.content, 'Answer')
  assert.equal(toolStart?.kind, 'tool_start')

  socket.emit('tool_call_start', 'a', { toolCallId: 'parent-b', toolName: 'subagent' })
  const workerA = { parentToolCallId: 'parent-a', subagentRunId: 'worker-a' }
  const workerB = { parentToolCallId: 'parent-b', subagentRunId: 'worker-b' }
  socket.emit('thinking_start', 'a', workerA)
  socket.emit('thinking_start', 'a', workerB)
  socket.emit('thinking_chunk', 'a', { ...workerA, content: 'Worker ' })
  socket.emit('thinking_chunk', 'a', { ...workerB, content: 'Other worker' })
  socket.emit('thinking_chunk', 'a', { ...workerA, content: 'A' })
  socket.emit('thinking_done', 'a', workerA)
  const [toolA, toolB] = store.replyBatches[0]!.toolCalls
  assert.equal(frames.size, 0)
  assert.equal(toolA?.subagentThinking?.content, 'Worker A')
  assert.equal(toolA?.subagentThinking?.done, true)
  assert.equal(toolB?.subagentThinking?.content, 'Other worker')
  assert.equal(toolB?.subagentThinking?.done, false)

  socket.emit('subagent_chunk', 'a', { ...workerB, content: 'Child output' })
  socket.emit('plan_start', 'a')
  assert.equal(store.replyBatches[0]!.toolCalls[1]?.subagentStream, 'Child output')
  socket.emit('plan_chunk', 'a', { content: 'Draft ' })
  socket.emit('plan_chunk', 'a', { content: 'plan' })
  socket.emit('chunk', 'a', { content: ' ending' })
  socket.emit('done', 'a')
  assert.equal(frames.size, 0)
  assert.equal(store.messages.at(-1)?.content, 'Answer ending')
  const [plan, ending] = store.replyBatches[0]!.timeline
    .filter(entry => entry.kind === 'plan' || entry.kind === 'text')
    .slice(-2)
  assert.equal(plan?.kind, 'plan')
  assert.equal(plan.content, 'Draft plan')
  assert.equal(ending?.kind, 'text')
  assert.equal(ending.content, ' ending')
})

test('starting a draft from a project remembers that directory for the next draft', () => {
  const store = useChatStore()
  localStorage.setItem('slimebot:last-working-directory', 'G:/previous-project')
  store.resetToNewSession('G:/current-project')
  assert.equal(store.currentWorkingDirectory, 'G:/current-project')
  assert.equal(localStorage.getItem('slimebot:last-working-directory'), 'G:/current-project')
  store.resetToNewSession()
  assert.equal(store.currentWorkingDirectory, 'G:/current-project')
})

test('reopening a draft keeps its WebSocket and updates the working directory', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const sessionSocket = await select(store, 'a')
  store.resetToNewSession('G:/first-project')
  const draftSocket = MockWebSocket.instances.at(-1)!
  assert.equal(sessionSocket.closed, true)
  assert.equal(store.currentSessionId, undefined)
  assert.equal(store.currentWorkingDirectory, 'G:/first-project')

  store.resetToNewSession()
  assert.equal(store.connectionStatus, 'reconnecting')
  assert.deepEqual(MockWebSocket.instances, [sessionSocket, draftSocket])
  draftSocket.open()

  const statusChanges: string[] = []
  const unwatch = watch(() => store.connectionStatus, status => statusChanges.push(status), { flush: 'sync' })
  t.after(unwatch)
  store.resetToNewSession()
  assert.equal(store.connectionStatus, 'connected')
  assert.equal(store.currentWorkingDirectory, 'G:/first-project')
  store.resetToNewSession('G:/second-project')
  assert.equal(store.connectionStatus, 'connected')
  assert.equal(store.currentWorkingDirectory, 'G:/second-project')
  store.resetToNewSession()
  assert.equal(store.currentWorkingDirectory, 'G:/second-project')
  assert.equal(localStorage.getItem('slimebot:last-working-directory'), 'G:/second-project')
  assert.equal(draftSocket.closed, false)
  assert.deepEqual(MockWebSocket.instances, [sessionSocket, draftSocket])
  assert.deepEqual(statusChanges, [])
})

const contextUsage = {
  sessionId: 'a', modelConfigId: 'model', usedTokens: 120, totalTokens: 1000,
  usedPercent: 12, availablePercent: 88, isCompacted: false, state: 'ready',
} as const
const compactedUsage = {
  ...contextUsage, isCompacted: true, compactedAt: '2026-04-29T01:02:03.123456789Z',
}

test('manual context compaction stays with its session while navigating', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  await select(store, 'a')
  let finishCompaction!: (result: import('../src/api/chat').ContextCompactionResult) => void
  t.mock.method(sessionAPI, 'compactContext', () => new Promise(resolve => { finishCompaction = resolve }))
  const compacting = store.compactContext('model')
  assert.equal(store.contextCompacting, true)
  assert.equal(store.contextCompactionActivities[0]?.afterMessageId, undefined)
  assert.equal(store.contextCompactionActivities[0]?.state, 'compacting')
  await select(store, 'b')
  assert.deepEqual(store.contextCompactionActivities, [])
  await select(store, 'a')
  assert.equal(store.contextCompactionActivities[0]?.state, 'compacting')
  await select(store, 'b')
  finishCompaction({ ...compactedUsage, compacted: true })
  assert.equal(await compacting, true)
  assert.equal(store.contextUsage, null)
  assert.deepEqual(store.contextCompactionActivities, [])
  await select(store, 'a')
  t.mock.method(sessionAPI, 'contextUsage', async () => compactedUsage)
  await store.refreshContextUsage('model')
  assert.equal(store.contextCompacting, false)
  assert.equal(store.contextUsage?.sessionId, 'a')
  assert.equal(store.contextUsage?.usedTokens, 120)
})

for (const { first, compactedAt } of [
  { first: 'http', compactedAt: compactedUsage.compactedAt },
  { first: 'websocket', compactedAt: compactedUsage.compactedAt },
  { first: 'http' },
  { first: 'websocket' },
]) {
  const timestamp = compactedAt ? 'with a timestamp' : 'without a timestamp'
  test(`manual context compaction renders one completed activity when ${first} finishes first ${timestamp}`, async t => {
    const store = useChatStore()
    t.after(() => store.disconnectSocket())
    histories.set('a', {
      messages: [{ id: 'latest', sessionId: 'a', role: 'user', content: 'Hello', createdAt: '' }],
      toolCallsByAssistantMessageId: {}, hasMore: false,
    })
    const socket = await select(store, 'a')
    let finish!: (result: import('../src/api/chat').ContextCompactionResult) => void
    t.mock.method(sessionAPI, 'compactContext', () => new Promise(resolve => { finish = resolve }))
    const request = store.compactContext('model')
    const started = { ...store.contextCompactionActivities[0] }
    assert.equal(started.state, 'compacting')
    assert.equal(started.afterMessageId, 'latest')

    const usage = { ...compactedUsage, compactedAt }
    const finishByWebSocket = () => {
      socket.emit('context_usage', 'a', usage)
      socket.emit('context_compacted', 'a', { usage })
    }
    if (first === 'websocket') finishByWebSocket()
    finish({ ...usage, compacted: true })
    assert.equal(await request, true)
    if (first === 'http') finishByWebSocket()

    assert.deepEqual(store.contextCompactionActivities, [{
      ...started, state: 'completed', compactedAt,
    }])
  })
}

for (const outcome of ['noop', 'failed'] as const) {
  test(`manual context compaction removes the activity on ${outcome}`, async t => {
    const store = useChatStore()
    t.after(() => store.disconnectSocket())
    await select(store, 'a')
    toastState.items.splice(0)
    t.mock.method(sessionAPI, 'compactContext', async () => {
      if (outcome === 'failed') throw new Error('request failed')
      return { ...contextUsage, compacted: false }
    })

    const request = store.compactContext('model')
    assert.equal(store.contextCompactionActivities[0]?.state, 'compacting')
    assert.equal(await request, false)
    assert.deepEqual(store.contextCompactionActivities, [])
    assert.equal(toastState.items.at(-1)?.type, outcome === 'noop' ? 'info' : 'error')
    assert.equal(store.contextCompacting, false)
  })
}

test('automatic compaction before assistant output follows the user message through a history reload', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')
  await store.sendMessage('Hello', 'model')
  socket.emit('start', 'a')
  socket.emit('context_usage', 'a', { ...contextUsage, state: 'compacting' })
  socket.emit('context_usage', 'a', { ...contextUsage, state: 'compacting' })
  assert.equal(store.contextCompactionActivities.length, 1)
  const started = { ...store.contextCompactionActivities[0] }
  assert.equal(started.state, 'compacting')
  assert.equal(started.afterMessageId, store.messages.at(-2)?.id)
  assert.equal(started.replyPosition, undefined)
  socket.emit('user_message', 'a', {
    messageId: 'user-db-a', submissionId: store.messages.at(-2)?.clientSubmissionId,
    content: 'Hello', seq: 1, createdAt: '2026-04-29T01:02:02Z',
  })
  socket.emit('context_compacted', 'a', { usage: compactedUsage })
  socket.emit('done', 'a', { answer: 'Hello', assistantMessageId: 'assistant-db-a' })
  await store.selectSession('a')

  assert.deepEqual(store.contextCompactionActivities, [{
    ...started, afterMessageId: 'user-db-a', state: 'completed', compactedAt: compactedUsage.compactedAt,
  }])
  assert.equal(store.messages.at(-2)?.id, 'user-db-a')
  socket.emit('context_compacted', 'a', { usage: {
    ...compactedUsage, compactedAt: '2026-04-29T02:02:03Z', compactionReason: 'idle',
  } })
  assert.equal(store.contextCompactionActivities.length, 2)
  assert.equal(store.contextCompactionActivities[1]?.state, 'completed')
  assert.equal(store.contextCompactionActivities[1]?.afterMessageId, store.messages.at(-1)?.id)
})

test('compaction completion without a start can precede the first assistant output', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')
  await store.sendMessage('Hello', 'model')
  socket.emit('start', 'a')
  socket.emit('context_compacted', 'a', { usage: compactedUsage })
  assert.equal(store.contextCompactionActivities[0]?.afterMessageId, store.messages.at(-2)?.id)
  assert.equal(store.contextCompactionActivities[0]?.replyPosition, undefined)
})

test('automatic compaction between streamed chunks keeps its place after the assistant message is saved', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')
  await store.sendMessage('Hello', 'model')
  socket.emit('start', 'a')
  const liveId = store.messages.at(-1)!.id
  socket.emit('chunk', 'a', { content: 'Before. ' })
  socket.emit('context_usage', 'a', { ...contextUsage, state: 'compacting' })
  assert.equal(store.contextCompactionActivities[0]?.afterMessageId, liveId)
  const projectedReply = () => placeReplyCompactions(store.replyBatches.at(-1)!.timeline, store.contextCompactionActivities, store.messages.at(-1)!)
    .map(entry => 'content' in entry ? entry.content.trim() : entry.kind === 'context_compaction' ? entry.state : entry.kind)
  assert.deepEqual(projectedReply(), ['Before.', 'compacting'])

  socket.emit('context_usage', 'a', compactedUsage)
  socket.emit('context_compacted', 'a', { usage: compactedUsage })
  socket.emit('chunk', 'a', { content: 'After.' })
  assert.deepEqual(projectedReply(), ['Before.', 'completed', 'After.'])
  socket.emit('done', 'a', { answer: 'Before. After.', assistantMessageId: 'assistant-db-a' })
  assert.equal(store.contextCompactionActivities[0]?.afterMessageId, 'assistant-db-a')
  assert.deepEqual(projectedReply(), ['Before.', 'completed', 'After.'])

  await store.selectSession('a')
  assert.equal(store.messages.at(-1)?.id, 'assistant-db-a')
  assert.deepEqual(projectedReply(), ['Before.', 'completed', 'After.'])

  store.disconnectSocket()
  setActivePinia(createPinia())
  const refreshedStore = useChatStore()
  t.after(() => refreshedStore.disconnectSocket())
  await select(refreshedStore, 'a')
  const restored = placeReplyCompactions(refreshedStore.replyBatches.at(-1)!.timeline, refreshedStore.contextCompactionActivities, refreshedStore.messages.at(-1)!)
  assert.deepEqual(restored.map(entry => entry.kind), ['text', 'context_compaction', 'text'])
  assert.deepEqual(refreshedStore.contextCompactionActivities, store.contextCompactionActivities)
})

test('automatic compaction follows parallel tools even if history lists their results in a different order', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')
  await store.sendMessage('Hello', 'model')
  socket.emit('start', 'a')
  socket.emit('tool_call_start', 'a', { toolCallId: 'read-id', toolName: 'read', requiresApproval: false })
  socket.emit('tool_call_start', 'a', { toolCallId: 'second-read-id', toolName: 'read', requiresApproval: false })
  socket.emit('tool_call_result', 'a', { toolCallId: 'second-read-id', status: 'completed', output: 'second result' })
  socket.emit('tool_call_result', 'a', { toolCallId: 'read-id', status: 'completed', output: 'result' })
  socket.emit('context_usage', 'a', { ...contextUsage, state: 'compacting' })
  socket.emit('context_compacted', 'a', { usage: compactedUsage })
  socket.emit('done', 'a', { answer: '<!-- TOOL_CALL:read-id -->\n<!-- TOOL_CALL:second-read-id -->\nAnswer.', assistantMessageId: 'assistant-db-a' })
  const reply = placeReplyCompactions(store.replyBatches.at(-1)!.timeline, store.contextCompactionActivities, store.messages.at(-1)!)
  assert.deepEqual(reply.map(entry => entry.kind), ['tool_start', 'tool_result', 'tool_start', 'tool_result', 'context_compaction', 'text'])
})

for (const end of ['context_usage', 'done', 'error'] as const) {
  test(`automatic context compaction clears an unfinished activity on ${end}`, async t => {
    const store = useChatStore()
    t.after(() => store.disconnectSocket())
    const socket = await select(store, 'a')
    await store.sendMessage('Hello', 'model')
    socket.emit('start', 'a')
    socket.emit('context_usage', 'a', { ...contextUsage, state: 'compacting' })
    assert.equal(store.contextCompactionActivities[0]?.state, 'compacting')
    const payloads = { context_usage: { ...contextUsage, state: 'cooldown' }, done: { answer: 'Hello' }, error: { error: 'failed' } }
    socket.emit(end, 'a', payloads[end])
    assert.deepEqual(store.contextCompactionActivities, [])
    assert.notEqual(store.contextUsage?.state, 'compacting')
  })
}

test('background chunks and completion stay with their session; reading clears the unread dot', async () => {
  const store = useChatStore()
  store.setChatViewActive(true)
  const a = await select(store, 'a')
  assert.equal(await store.sendMessage('hello A', 'model'), true)
  a.emit('start', 'a')
  a.emit('chunk', 'a', { content: 'first ' })
  const b = await select(store, 'b')
  assert.equal(a.closed, false)
  assert.equal(store.waiting, false)
  assert.deepEqual([...store.runningSessionIds], ['a'])
  a.emit('chunk', 'a', { content: 'second' })
  assert.equal(store.messages.length, 0)
  a.emit('done', 'a', { answer: 'first second' })
  assert.equal(store.runningSessionIds.has('a'), false)
  assert.equal(store.unreadSessionIds.has('a'), true)
  assert.equal(a.closed, true)
  assert.equal(b.closed, false)
  await store.selectSession('a')
  MockWebSocket.instances.at(-1)!.open()
  assert.equal(store.messages.at(-1)?.content, 'first second')
  assert.equal(store.unreadSessionIds.has('a'), false)
  store.disconnectSocket()
})

test('parallel sessions have independent stop commands and reactive state', async () => {
  const store = useChatStore()
  store.setChatViewActive(true)
  const a = await select(store, 'a')
  await store.sendMessage('A', 'model')
  a.emit('start', 'a')
  const b = await select(store, 'b')
  await store.sendMessage('B', 'model')
  b.emit('start', 'b')
  assert.deepEqual([...store.runningSessionIds].sort(), ['a', 'b'])
  let activeMessageChanges = 0
  const unwatch = watch(() => store.messages.at(-1)?.content, () => { activeMessageChanges++ }, { flush: 'sync' })
  a.emit('chunk', 'a', { content: 'background answer' })
  assert.equal(activeMessageChanges, 0)
  assert.equal(store.stopCurrentResponse(), true)
  assert.equal(b.sent.at(-1)?.type, 'stop')
  assert.equal(b.sent.at(-1)?.sessionId, 'b')
  assert.equal(a.sent.some(item => item.type === 'stop'), false)
  b.emit('done', 'b', { answer: 'stopped', isInterrupted: true })
  assert.equal(store.unreadSessionIds.has('b'), false)
  assert.equal(store.runningSessionIds.has('a'), true)
  await store.selectSession('a')
  assert.equal(store.waiting, true)
  assert.equal(store.messages.at(-1)?.content, 'background answer')
  assert.equal(a.closed, false)
  unwatch()
  store.disconnectSocket()
})

test('background questions, approvals, todos and plans survive navigation', async () => {
  const store = useChatStore()
  store.setChatViewActive(true)
  const a = await select(store, 'a')
  await store.sendMessage('A', 'model')
  a.emit('start', 'a')
  await select(store, 'b')
  a.emit('tool_call_start', 'a', { toolCallId: 'question', toolName: 'ask_questions', params: { questions: JSON.stringify([{ id: 'q', question: 'Continue?', options: ['yes'] }]) }, requiresApproval: true })
  a.emit('tool_call_start', 'a', { toolCallId: 'shell', toolName: 'shell', requiresApproval: true })
  a.emit('todo_update', 'a', { items: [{ id: 'todo', content: 'work', status: 'in_progress' }], note: 'note' })
  await store.selectSession('a')
  assert.equal(store.pendingQuestions?.toolCallId, 'question')
  assert.equal(store.runtimeTodos.length, 1)
  assert.deepEqual(store.pendingApprovalToolCallIds, ['shell'])
  store.submitQuestionAnswers('question', 'yes')
  assert.equal(a.sent.at(-1)?.type, 'tool_approve')
  assert.equal(a.sent.at(-1)?.sessionId, 'a')
  assert.equal(a.sent.at(-1)?.answers, 'yes')
  await store.selectSession('b')
  a.emit('done', 'a', { answer: 'plan', planId: 'plan-a', planBody: '# Plan A' })
  await store.selectSession('a')
  MockWebSocket.instances.at(-1)!.open()
  assert.equal(store.pendingPlanConfirmation?.planId, 'plan-a')
  store.approvePlan('model', 'execute')
  assert.equal(store.waiting, true)
  assert.equal(MockWebSocket.instances.at(-1)!.sent.at(-1)?.type, 'plan_approve')
  store.disconnectSocket()
})

test('opening a new draft and navigating away retain the running channel', async () => {
  const store = useChatStore()
  store.setChatViewActive(true)
  const a = await select(store, 'a')
  await store.sendMessage('A', 'model')
  a.emit('start', 'a')
  store.resetToNewSession()
  assert.equal(a.closed, false)
  assert.equal(store.waiting, false)
  assert.equal(store.currentSessionId, undefined)
  await store.selectSession('a')
  store.setChatViewActive(false)
  a.emit('done', 'a', { answer: 'done while viewing tasks' })
  assert.equal(store.unreadSessionIds.has('a'), true)
  store.setChatViewActive(true)
  assert.equal(store.unreadSessionIds.has('a'), false)
  store.disconnectSocket()
})

test('background errors become unread and cannot clear another session’s running state', async () => {
  const store = useChatStore()
  const a = await select(store, 'a')
  await store.sendMessage('A', 'model')
  a.emit('start', 'a')
  const b = await select(store, 'b')
  await store.sendMessage('B', 'model')
  b.emit('start', 'b')
  a.emit('error', 'a', { error: 'provider failed' })
  assert.equal(store.waiting, true)
  assert.equal(store.runningSessionIds.has('a'), false)
  assert.equal(store.unreadSessionIds.has('a'), true)
  await store.selectSession('a')
  assert.equal(store.messages.at(-1)?.content, '')
  assert.deepEqual(store.replyBatches.at(-1)?.timeline.map(({ kind }) => kind), ['notice'])
  const notice = store.replyBatches.at(-1)?.timeline.at(-1)
  assert.equal(notice?.kind === 'notice' && notice.tone, 'error')
  assert.equal(notice?.kind === 'notice' && notice.content, 'provider failed')
  assert.equal(store.isAssistantErrorMessage(store.messages.at(-1)!.id), true)
  store.disconnectSocket()
})

for (const started of [false, true]) {
  test(`continuing a conversation retains the error ${started ? 'after partial streaming' : 'before streaming'}`, async t => {
    const store = useChatStore()
    t.after(() => store.disconnectSocket())
    const socket = await select(store, 'a')
    await store.sendMessage('First question', 'model')
    if (started) {
      socket.emit('start', 'a')
      socket.emit('chunk', 'a', { content: 'Partial reply' })
    }
    socket.emit('error', 'a', { error: 'provider failed' })
    const failed = store.messages.at(-1)!
    const failedBatch = store.replyBatches.find(batch => batch.assistantMessageId === failed.id)

    assert.equal(failed.content, started ? 'Partial reply' : 'provider failed')
    if (started) {
      assert.deepEqual(failedBatch?.timeline.map(entry => entry.kind), ['text', 'notice'])
      const notice = failedBatch?.timeline.at(-1)
      assert.equal(notice?.kind === 'notice' && notice.tone, 'error')
      assert.equal(notice?.kind === 'notice' && notice.content, 'provider failed')
    } else {
      assert.equal(failedBatch, undefined)
    }

    assert.equal(await store.sendMessage('Follow-up', 'model'), true)
    assert.equal(socket.sent.at(-1)?.content, 'Follow-up')
    socket.emit('start', 'a')
    socket.emit('done', 'a', { answer: 'Next reply' })

    assert.equal(store.messages.find(message => message.id === failed.id), failed)
    assert.equal(store.replyBatches.find(batch => batch.assistantMessageId === failed.id), failedBatch)
    assert.equal(store.isAssistantErrorMessage(failed.id), true)
    assert.equal(store.messages.at(-1)?.content, 'Next reply')
  })
}

test('a send with attachments stays bound to its session while upload awaits', async () => {
  const store = useChatStore()
  const a = await select(store, 'a')
  let finishUpload!: (response: { items: [] }) => void
  sessionAPI.uploadAttachments = () => new Promise(resolve => { finishUpload = resolve })
  const sending = store.sendMessage('file for A', 'model', [{} as File])
  await new Promise(resolve => setImmediate(resolve))
  await select(store, 'b')
  finishUpload({ items: [] })
  assert.equal(await sending, true)
  assert.equal(a.sent.at(-1)?.sessionId, 'a')
  assert.equal(store.messages.length, 0)
  await store.selectSession('a')
  assert.equal(store.messages.at(-1)?.content, 'file for A')
  store.disconnectSocket()
})

test('file references can steer an active turn and pending uploads send with the next turn', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')
  await store.sendMessage('Start', 'model')
  socket.emit('start', 'a')

  const references = '@"docs/notes final.md" @/outside/manual.pdf'
  assert.equal(await store.sendMessage(references, 'model'), true)
  assert.equal(socket.sent.at(-1)?.type, 'steer')
  assert.equal(socket.sent.at(-1)?.content, references)
  assert.equal(store.messages.some(message => message.content === references), false)

  const photo = new File(['image'], 'drop.png', { type: 'image/png' })
  const upload = t.mock.method(sessionAPI, 'uploadAttachments', async () => ({ items: [{
    id: 'upload-id', name: 'drop.png', ext: 'png', sizeBytes: photo.size, mimeType: photo.type, iconType: 'image',
  }] }))
  assert.equal(await store.sendMessage('Next', 'model', [photo]), false)
  assert.equal(upload.mock.callCount(), 0)

  socket.emit('done', 'a', { answer: 'Done' })
  assert.equal(await store.sendMessage(references, 'model', [photo]), true)
  assert.deepEqual(upload.mock.calls[0]?.arguments, ['a', [photo]])
  assert.equal(socket.sent.at(-1)?.type, 'chat')
  assert.deepEqual(socket.sent.at(-1)?.attachmentIds, ['upload-id'])
  assert.equal(socket.sent.at(-1)?.content, references)
})

test('a newly created session adopts the already connected draft channel', async () => {
  const store = useChatStore()
  store.connectSocket()
  const draft = MockWebSocket.instances.at(-1)!
  draft.open()
  assert.equal(await store.sendMessage('first turn', 'model'), true)
  assert.equal(store.currentSessionId, 'new')
  assert.equal(MockWebSocket.instances.length, 1)
  assert.equal(draft.closed, false)
  assert.equal(draft.sent.at(-1)?.sessionId, 'new')
  const optimisticReply = store.pendingAssistantMessage
  assert.equal(optimisticReply?.sessionId, 'new')
  assert.equal(store.messages.at(-1)?.content, 'first turn')
  draft.emit('start', 'new')
  assert.equal(store.pendingAssistantMessage, null)
  assert.equal(store.messages.at(-1)?.id, optimisticReply?.id)
  assert.equal(store.runningSessionIds.has('new'), true)
  store.disconnectSocket()
})

test('navigation during creation cannot send a draft’s message to a different session', async () => {
  const store = useChatStore()
  store.connectSocket()
  MockWebSocket.instances.at(-1)!.open()
  let finishCreation!: (item: import('../src/api/chat').SessionItem) => void
  sessionAPI.create = () => new Promise(resolve => { finishCreation = resolve })
  const sending = store.sendMessage('draft message', 'model')
  await new Promise(resolve => setImmediate(resolve))
  const b = await select(store, 'b')
  finishCreation({ id: 'new', name: 'new', updatedAt: '' })
  assert.equal(await sending, false)
  assert.equal(store.currentSessionId, 'b')
  assert.deepEqual(b.sent, [{ type: 'watch_session', sessionId: 'b' }])
  store.disconnectSocket()
})

test('completion loads persisted message IDs when returning, so editing remains available', async () => {
  const store = useChatStore()
  store.setChatViewActive(true)
  const a = await select(store, 'a')
  await store.sendMessage('A', 'model')
  a.emit('start', 'a')
  await select(store, 'b')
  a.emit('done', 'a', { answer: 'saved answer' })
  await select(store, 'a')
  assert.equal(store.messages.at(-1)?.id, 'assistant-db-a')
  assert.equal(store.latestEditableUserMessageId, 'user-db-a')
  assert.equal(await store.sendEditedMessage('user-db-a', 'edited A', 'model'), true)
  assert.equal(MockWebSocket.instances.at(-1)?.sent.at(-1)?.sessionId, 'a')
  store.disconnectSocket()
})

test('editing keeps local history until message_edited confirms the backend prune', async () => {
  const store = useChatStore()
  histories.set('a', {
    messages: [
      { id: 'u1', sessionId: 'a', role: 'user', content: 'first', seq: 1, createdAt: '2026-01-01T00:00:00Z' },
      { id: 'a1', sessionId: 'a', role: 'assistant', content: 'first answer', seq: 2, createdAt: '2026-01-01T00:00:01Z' },
      { id: 'u2', sessionId: 'a', role: 'user', content: 'before edit', seq: 3, createdAt: '2026-01-01T00:00:02Z' },
      { id: 'a2', sessionId: 'a', role: 'assistant', content: 'answer to prune', seq: 4, createdAt: '2026-01-01T00:00:03Z' },
    ],
    toolCallsByAssistantMessageId: {}, hasMore: false,
  })
  const socket = await select(store, 'a')
  const before = store.messages.map(message => message.id)

  assert.equal(await store.sendEditedMessage('u2', 'after edit', 'model'), true)
  const optimisticReply = store.pendingAssistantMessage
  assert.ok(optimisticReply)
  assert.deepEqual(store.messages.map(message => message.id), before)
  assert.equal(store.messages.find(message => message.id === 'u2')?.content, 'before edit')

  socket.emit('message_edited', 'a', { messageId: 'u2', content: 'after edit', createdAt: '2026-01-01T00:00:04Z' })
  assert.deepEqual(store.messages.map(message => message.id), ['u1', 'a1', 'u2'])
  assert.equal(store.messages.at(-1)?.content, 'after edit')
  assert.deepEqual(store.replyBatches.map(batch => batch.assistantMessageId), ['a1'])
  assert.equal(store.pendingAssistantMessage?.id, optimisticReply.id)
  socket.emit('start', 'a')
  assert.equal(store.pendingAssistantMessage, null)
  assert.equal(store.messages.at(-1)?.id, optimisticReply.id)
  store.disconnectSocket()
})

test('history and live compaction block both edit paths only through the covered sequence', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  for (const id of ['a', 'b']) {
    histories.set(id, {
      messages: [{ id: `u-${id}`, sessionId: id, role: 'user', content: 'question', seq: 1, createdAt: '2026-01-01T00:00:00Z' }],
      compactedUntilSeq: id === 'a' ? 1 : 0, toolCallsByAssistantMessageId: {}, thinkingByAssistantMessageId: {}, hasMore: false,
    })
  }
  const rollback = t.mock.method(sessionAPI, 'rollbackMessage', async () => ({
    messageId: 'recent-a', seq: 3, content: 'a newer question',
  }))
  const a = await select(store, 'a')
  assert.equal(store.latestEditableUserMessageId, '')
  assert.equal(store.isEditableUserMessage(store.messages[0]!), false)
  assert.equal(await store.sendEditedMessage('u-a', 'edit', 'model'), false)
  assert.equal(await store.rollbackMessageForEdit('u-a'), null)
  assert.equal(a.sent.some(message => message.type === 'chat_edit'), false)
  assert.equal(rollback.mock.callCount(), 0)
  a.emit('user_message', 'a', {
    messageId: 'recent-a', seq: 3, content: 'a newer question', createdAt: '2026-01-01T00:00:02Z',
  })
  assert.equal(store.latestEditableUserMessageId, 'recent-a')
  assert.deepEqual(await store.rollbackMessageForEdit('recent-a'), { content: 'a newer question' })
  assert.equal(rollback.mock.callCount(), 1)
  assert.equal(store.latestEditableUserMessageId, '')

  const b = await select(store, 'b')
  assert.equal(store.isEditableUserMessage(store.messages[0]!), true)
  b.emit('context_compacted', 'b', { usage: { usedTokens: 20, totalTokens: 100, isCompacted: true, compactedUntilSeq: 1 } })
  assert.equal(store.isEditableUserMessage(store.messages[0]!), false)
  assert.equal(await store.sendEditedMessage('u-b', 'edit', 'model'), false)
  b.emit('user_message', 'b', {
    messageId: 'recent-b', seq: 3, content: 'a newer question', createdAt: '2026-01-01T00:00:02Z',
  })
  assert.equal(store.isEditableUserMessage(store.messages.at(-1)!), true)
  b.emit('context_usage', 'b', { usedTokens: 20, totalTokens: 100, isCompacted: true, compactedUntilSeq: 3 })
  assert.equal(await store.sendEditedMessage('recent-b', 'edit', 'model'), false)
  b.emit('user_message', 'b', {
    messageId: 'latest-b', seq: 5, content: 'latest question', createdAt: '2026-01-01T00:00:04Z',
  })
  assert.equal(store.isEditableUserMessage(store.messages.at(-1)!), true)
  assert.equal(await store.sendEditedMessage('latest-b', 'edit', 'model'), true)
})

test('the pending assistant row clears on pre-start failure, stop completion and disconnect', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const socket = await select(store, 'a')

  assert.equal(await store.sendMessage('Fails before start', 'model'), true)
  assert.ok(store.pendingAssistantMessage)
  socket.emit('error', 'a', { error: 'Request failed' })
  assert.equal(store.pendingAssistantMessage, null)
  assert.equal(store.waiting, false)

  assert.equal(await store.sendMessage('Stop this request', 'model'), true)
  assert.ok(store.pendingAssistantMessage)
  assert.equal(store.stopCurrentResponse(), true)
  socket.emit('done', 'a', { isInterrupted: true })
  assert.equal(store.pendingAssistantMessage, null)

  assert.equal(await store.sendMessage('Disconnect this request', 'model'), true)
  assert.ok(store.pendingAssistantMessage)
  socket.close()
  assert.equal(store.pendingAssistantMessage, null)
  assert.equal(store.waiting, false)
})

test('rolling back the latest user message waits for HTTP and ignores stale history pages', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const messages = [
    { id: 'u1', sessionId: 'a', role: 'user', content: 'first', seq: 1, createdAt: '2026-01-01T00:00:00Z' },
    { id: 'a1', sessionId: 'a', role: 'assistant', content: 'first answer', seq: 2, createdAt: '2026-01-01T00:00:01Z' },
    { id: 'u2', sessionId: 'a', role: 'user', content: 'Review @docs/a.txt', seq: 3, createdAt: '2026-01-01T00:00:02Z' },
    { id: 'a2', sessionId: 'a', role: 'assistant', content: 'answer to prune', seq: 4, createdAt: '2026-01-01T00:00:03Z' },
  ] as const
  type History = import('../src/api/chat').SessionHistoryPayload
  let finishStaleHistory!: (history: History) => void
  sessionAPI.history = async (_id, query) => query?.afterSeq
    ? new Promise(resolve => { finishStaleHistory = resolve })
    : { messages: [...messages], toolCallsByAssistantMessageId: {}, hasMore: false }
  const historyNav = t.mock.method(sessionAPI, 'historyNav', async () => messages.filter(item => item.role === 'user'))
  const socket = await select(store, 'a')
  store.focusedMessageId = 'u2'
  store.promptSuggestion = 'discarded suggestion'
  const paging = store.loadNewMessagesForSession('a')
  let finishRollback!: (value: { messageId: string; seq: number; content: string }) => void
  const rollback = t.mock.method(sessionAPI, 'rollbackMessage', () => new Promise(resolve => { finishRollback = resolve }))

  assert.equal(store.isEditableUserMessage(messages[0]), false)
  assert.equal(store.isEditableUserMessage(messages[2]), true)
  const editing = store.rollbackMessageForEdit('u2')
  assert.equal(store.rollingBackMessage, true)
  assert.deepEqual(store.messages.map(item => item.id), messages.map(item => item.id))
  assert.equal(await store.rollbackMessageForEdit('u1'), null)
  assert.equal(await store.sendMessage('concurrent message', 'model'), false)
  assert.equal(rollback.mock.callCount(), 1)
  assert.deepEqual(rollback.mock.calls[0]?.arguments, ['a', 'u2'])

  historyNav.mock.mockImplementation(async () => [messages[0]])
  finishRollback({ messageId: 'u2', seq: 3, content: messages[2].content })
  assert.deepEqual(await editing, { content: messages[2].content })
  finishStaleHistory({ messages: [messages[3]], hasMore: true, toolCallsByAssistantMessageId: {} })
  assert.equal(await paging, false)
  assert.deepEqual(store.messages.map(item => item.id), ['u1', 'a1'])
  assert.deepEqual(store.replyBatches.map(item => item.assistantMessageId), ['a1'])
  assert.deepEqual(store.historyNavItems.map(item => item.id), ['u1'])
  assert.equal(store.focusedMessageId, '')
  assert.equal(store.hasNewerHistory, false)
  assert.equal(store.loadingNewerMessages, false)
  assert.equal(store.promptSuggestion, '')
  assert.equal(store.rollingBackMessage, false)
  assert.deepEqual(socket.sent, [{ type: 'watch_session', sessionId: 'a' }])
})

test('rolling back the first message of a loaded page restores earlier history', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const earlier = { id: 'u1', sessionId: 'a', role: 'user', content: 'older', seq: 1, createdAt: '' } as const
  const target = { ...earlier, id: 'u2', content: 'edit me', seq: 2 }
  histories.set('a', { messages: [target], toolCallsByAssistantMessageId: {}, hasMore: true })
  t.mock.method(sessionAPI, 'historyNav', async () => [earlier])
  t.mock.method(sessionAPI, 'rollbackMessage', async () => {
    histories.set('a', { messages: [earlier], toolCallsByAssistantMessageId: {}, hasMore: false })
    return { messageId: target.id, content: target.content, seq: target.seq }
  })

  await select(store, 'a')
  assert.deepEqual(await store.rollbackMessageForEdit(target.id), { content: target.content })
  assert.deepEqual(store.messages.map(item => item.id), [earlier.id])
  assert.equal(store.hasMoreHistory, false)
})

test('creating the first session adopts its draft browser before selecting the new runtime', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const events: string[] = []
  window.slimebotDesktop = { browser: {
    async adoptDraft(id: string) {
      events.push(`adopt:${id}:${store.currentSessionId ?? 'draft'}`)
    },
  } }
  assert.equal(await store.createSession(), 'new')
  assert.deepEqual(events, ['adopt:new:draft'])
  assert.equal(store.currentSessionId, 'new')
})

test('switching history while draft adoption is pending does not install a stale session', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  const { promise: adoptionStarted, resolve: startAdoption } = Promise.withResolvers<void>()
  const { promise: adoption, resolve: finishAdoption } = Promise.withResolvers<void>()
  const close = t.mock.fn(async (_id: string) => {})
  window.slimebotDesktop = { browser: {
    adoptDraft: () => { startAdoption(); return adoption },
    close,
  } }
  const creating = store.createSession()
  await adoptionStarted
  store.resetToNewSession()
  finishAdoption()
  assert.equal(await creating, undefined)
  assert.deepEqual(close.mock.calls.map(call => call.arguments), [['new']])
  assert.equal(store.currentSessionId, undefined)
  assert.equal(store.creatingSession, false)
})

test('completion while the browser is hidden remains unread until it becomes visible', async () => {
  const store = useChatStore()
  store.setChatViewActive(true)
  const a = await select(store, 'a')
  await store.sendMessage('A', 'model')
  a.emit('start', 'a')
  Object.assign(document, { visibilityState: 'hidden' })
  a.emit('done', 'a', { answer: 'hidden result' })
  assert.equal(store.unreadSessionIds.has('a'), true)
  store.markSessionRead('a')
  assert.equal(store.unreadSessionIds.has('a'), true)
  Object.assign(document, { visibilityState: 'visible' })
  store.markSessionRead('a')
  assert.equal(store.unreadSessionIds.has('a'), false)
  store.disconnectSocket()
})

test('repeat sends are blocked before the server acknowledges start', async () => {
  const store = useChatStore()
  const a = await select(store, 'a')
  assert.equal(await store.sendMessage('first', 'model'), true)
  assert.equal(await store.sendMessage('second', 'model'), false)
  assert.equal(a.sent.filter(item => item.type === 'chat').length, 1)
  store.disconnectSocket()
})

test('logout closes all channels and opening a clean draft does not reconnect', async () => {
  const store = useChatStore()
  const a = await select(store, 'a')
  await store.sendMessage('A', 'model')
  a.emit('start', 'a')
  const b = await select(store, 'b')
  await store.sendMessage('B', 'model')
  b.emit('start', 'b')
  store.disconnectSocket()
  const count = MockWebSocket.instances.length
  store.resetToNewSession()
  assert.equal(a.closed, true)
  assert.equal(b.closed, true)
  assert.equal(MockWebSocket.instances.length, count)
  assert.equal(store.runningSessionIds.size, 0)
  assert.equal(store.unreadSessionIds.size, 0)
})

test('desktop notifications send live approvals and completions once, skipping replay and Stop', async t => {
  const { JSDOM } = await import('jsdom')
  const dom = new JSDOM()
  const original = Object.getOwnPropertyDescriptor(globalThis, 'DOMParser')
  Object.defineProperty(globalThis, 'DOMParser', { configurable: true, value: dom.window.DOMParser })
  t.after(() => {
    dom.window.close()
    if (original) Object.defineProperty(globalThis, 'DOMParser', original)
    else Reflect.deleteProperty(globalThis, 'DOMParser')
  })
  const notify = t.mock.fn(async (_notice: unknown) => true)
  Object.assign(window.slimebotDesktop!, { notify })
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  const socket = await select(store, 'a')
  const finishedAt = new Date().toISOString()
  const approval = { toolCallId: 'tool', requiresApproval: true, toolName: 'exec', command: 'run', params: { command: 'pwd' } }
  socket.emit('start', 'a')
  socket.emit('tool_call_start', 'a', { ...approval, toolCallId: 'old', startedAt: '2026-04-29T01:02:03Z' })
  socket.emit('tool_call_start', 'a', { ...approval, startedAt: finishedAt })
  socket.emit('tool_call_approval_required', 'a', { ...approval, requiredAt: finishedAt })
  socket.emit('done', 'a', { answer: '**Reply** with text', finishedAt })
  socket.emit('done', 'a', { answer: '**Reply** with text', finishedAt })
  socket.emit('start', 'a')
  socket.emit('done', 'a', { answer: 'stopped', finishedAt, isInterrupted: true, isStopPlaceholder: true })
  const emitted = notify.mock.calls.map(call => call.arguments[0] as DesktopNotification)
  assert.deepEqual(emitted.map(({ sessionId, kind }) => ({ sessionId, kind })), [
    { sessionId: 'a', kind: 'approval' },
    { sessionId: 'a', kind: 'completion' },
  ])
  assert.match(emitted[0]?.body ?? '', /pwd/)
  assert.equal(emitted[1]?.body, 'Reply with text')
})

test('opening a session uses aggregated metadata and aborts a superseded request', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  const get = t.mock.method(sessionAPI, 'get')
  let aborted = false
  sessionAPI.history = async (id, query, signal) => {
    assert.equal(query?.includeSession, true)
    assert.ok(signal)
    if (id === 'slow') return new Promise((_, reject) => {
      signal.addEventListener('abort', () => { aborted = true; reject(signal.reason) })
    })
    return {
      session: { id, name: 'Latest', updatedAt: '' },
      messages: [], toolCallsByAssistantMessageId: {}, thinkingByAssistantMessageId: {}, hasMore: false,
    }
  }
  const old = store.selectSession('slow')
  assert.equal(await store.selectSession('new'), true)
  assert.equal(await old, false)
  assert.equal(aborted, true)
  assert.equal(get.mock.callCount(), 0)
  assert.equal(store.currentSessionId, 'new')
  assert.equal(store.searchSelection?.name, 'Latest')
})

test('cold history paints six rows before idle fill and cancels queued work on navigation', async t => {
  const store = useChatStore()
  t.after(() => store.disconnectSocket())
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  const frames: FrameRequestCallback[] = []
  const idle = new Map<number, () => void>()
  let token = 0
  Object.assign(globalThis, { requestAnimationFrame: (fn: FrameRequestCallback) => frames.push(fn) })
  t.after(() => { Reflect.deleteProperty(globalThis, 'requestAnimationFrame') })
  Object.assign(window, {
    requestIdleCallback: (fn: () => void) => { idle.set(++token, fn); return token },
    cancelIdleCallback: (id: number) => idle.delete(id),
  })
  const requests: number[] = []
  sessionAPI.history = async (id, query) => {
    assert.equal(query?.compactTools, true)
    const count = query!.limit!
    requests.push(count)
    const first = (query?.beforeSeq ?? 31) - count
    return {
      session: { id, name: id, updatedAt: '' },
      messages: Array.from({ length: count }, (_, i) => ({
        id: id + (first + i), sessionId: id, seq: first + i,
        role: 'assistant' as const, content: 'answer', createdAt: '2026-04-29T01:00:00Z',
      })),
      toolCallsByAssistantMessageId: {}, thinkingByAssistantMessageId: {}, hasMore: true,
    }
  }
  async function paint(id: string) {
    await store.selectSession(id)
    await nextTick()
    assert.equal(store.messages.length, 6)
    assert.equal(store.recentHistoryFill, 'pending')
    assert.equal(idle.size, 0)
    frames.shift()!(0)
    frames.shift()!(16)
    assert.equal(idle.size, 1)
  }
  await paint('a')
  assert.deepEqual(requests, [6])
  for (let page = 0; page < 2; page++) {
    const fn = idle.get(token)!
    idle.delete(token)
    fn()
    await new Promise(resolve => setImmediate(resolve))
  }
  assert.deepEqual(requests, [6, 7, 7])
  assert.deepEqual(store.messages.map(m => m.seq), Array.from({ length: 20 }, (_, i) => i + 11))
  assert.equal(store.replyBatches.length, 20)
  assert.equal(idle.size, 0)
  assert.equal(store.recentHistoryFill, 'complete')
  await paint('b')
  store.resetToNewSession()
  assert.equal(store.recentHistoryFill, 'idle')
  assert.equal(idle.size, 0)
})

test('cold history skips idle backfill when the first page already fills the viewport', async t => {
  const store = useChatStore()
  t.after(() => {
    store.setHistoryViewportNeedsFill(null)
    store.disconnectSocket()
  })
  t.mock.method(sessionAPI, 'historyNav', async () => [])
  const frames: FrameRequestCallback[] = []
  let idleCalls = 0
  Object.assign(globalThis, { requestAnimationFrame: (fn: FrameRequestCallback) => frames.push(fn) })
  t.after(() => { Reflect.deleteProperty(globalThis, 'requestAnimationFrame') })
  Object.assign(window, {
    requestIdleCallback: () => ++idleCalls,
    cancelIdleCallback: () => {},
  })
  const requests: number[] = []
  sessionAPI.history = async (id, query) => {
    const count = query!.limit!
    requests.push(count)
    return {
      session: { id, name: id, updatedAt: '' },
      messages: Array.from({ length: count }, (_, i) => ({
        id: `${id}-${i + 25}`, sessionId: id, seq: i + 25,
        role: 'assistant' as const, content: 'tall reply', createdAt: '2026-04-29T01:00:00Z',
      })),
      toolCallsByAssistantMessageId: {}, thinkingByAssistantMessageId: {}, hasMore: true,
    }
  }
  store.setHistoryViewportNeedsFill(() => false)
  await store.selectSession('tall')
  await nextTick()
  frames.shift()!(0)
  frames.shift()!(16)
  assert.deepEqual(requests, [6])
  assert.equal(idleCalls, 0)
  assert.equal(store.recentHistoryFill, 'complete')
})
