import { expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, ref } from 'vue'
import { apiClient } from '../src/api/client'
import { buildReplyBatchesFromHistory } from '../src/utils/replyBatchBuilder'
import type { ToolCallItem } from '../src/api/chat'
import ToolCallCard from '../src/components/chat/ToolCallCard.vue'
import ToolCallInline from '../src/components/chat/ToolCallInline.vue'
import ReplyToolSegment from '../src/components/chat/ReplyToolSegment.vue'
import { provideChatContext, type ChatMessageContext } from '../src/composables/chat/useChatContext'
import { isBatchApprovableTool, isNewManualApproval } from '../src/utils/toolApprovals'
import { i18n } from '../src/i18n'

for (const [name, component] of [['card', ToolCallCard], ['inline', ToolCallInline]] as const) {
  for (const locale of ['zh-CN', 'en-US'] as const) {
    it(name + ' shows the explanation, command and escalation in ' + locale, async () => {
      const item = reactive<ToolCallItem>({
        toolCallId: 'test', toolName: 'exec', command: 'run', requiresApproval: true,
        params: { command: 'touch report', reason: 'Read the report' },
        status: 'reviewing', reviewStatus: 'reviewing',
      })
      const root = document.createElement('div')
      const app = createApp({ render: () => h(component, { item }) })
      i18n.global.locale.value = locale
      app.use(i18n).directive('tooltip', {}).mount(root)
      try {
        expect(root.textContent).toContain(i18n.global.t('toolCallReviewing'))
        expect(root.querySelector('[role="alert"]')).toBeNull()
        Object.assign(item, {
          status: 'pending', reviewStatus: 'needs_user', reviewRisk: 'high', reviewReason: 'Creates a file',
        })
        await nextTick()
        expect(root.textContent).toContain(i18n.global.t('toolCallIntent'))
        expect(root.textContent).toMatch(/Read the report.*touch report.*Creates a file/s)
        const warning = root.querySelector('[role="alert"]')!
        expect(warning.textContent).toContain(i18n.global.t('toolReviewEscalated'))
        expect(warning.textContent).toContain('high')
        expect(warning.classList.contains('severe')).toBe(true)
        expect(warning.nextElementSibling?.querySelectorAll('button')).toHaveLength(2)
        item.status = 'executing'
        // The inline details stay mounted until the collapse transition finishes.
        await expect.poll(() => root.querySelector('[role="alert"]')).toBeNull()
      } finally {
        app.unmount()
        i18n.global.locale.value = 'zh-CN'
      }
    })
  }
}

it('answers questions below the tool group without exposing approval actions or losing input', async () => {
  const questions = [{ id: 'q', question: 'Which city?', options: ['Tokyo'] }]
  const item = reactive<ToolCallItem>({ toolCallId: 'ask', toolName: 'ask_questions', status: 'pending',
    command: 'ask', requiresApproval: true, params: { questions: JSON.stringify(questions) } })
  const root = document.createElement('div')
  const expanded = ref(false)
  document.body.append(root)
  const submitted: string[] = []
  const app = createApp({ setup() {
    provideChatContext({ getSubagentChildTools: () => [] } as unknown as ChatMessageContext)
    return () => h(ReplyToolSegment, {
      messageId: 'reply', items: [item], steps: [{ kind: 'tool', id: 'step', item }], expanded: expanded.value,
      pendingQuestions: item.status === 'pending' ? { toolCallId: 'ask', questions } : null,
      onSubmitAnswers: (id, answers) => { submitted.push(id, answers); item.status = 'completed' },
    })
  } })
  app.use(i18n).directive('tooltip', {}).mount(root)
  try {
    const dock = root.querySelector('.qa-dock')!
    expect(dock.closest('.chat-collapse')).toBeNull()
    const primary = () => dock.querySelector<HTMLButtonElement>('.approval-btn--approve')!
    expect(primary().disabled).toBe(true)
    dock.querySelectorAll<HTMLInputElement>('input[type=radio]')[1]!.click()
    await nextTick()
    const input = dock.querySelector<HTMLInputElement>('input[type=text]')!
    input.value = 'Kyoto'
    input.dispatchEvent(new Event('input'))
    expanded.value = true
    await nextTick()
    expect(root.querySelector('.inline-actions')).toBeNull()
    expect(root.querySelector('.qa-custom-input')).toBe(input)
    primary().click()
    await nextTick()
    expect(dock.querySelector('.qa-confirm-answer')?.textContent).toBe('Kyoto')
    primary().click()
    await nextTick()
    expect(submitted).toEqual(['ask', JSON.stringify([{ questionId: 'q', selectedOption: -1, customAnswer: 'Kyoto' }])])
    expect(root.querySelector('.qa-dock')).toBeNull()
    root.querySelector<HTMLButtonElement>('.inline-tool-row')!.click()
    await nextTick()
    expect(root.textContent).toContain(i18n.global.t('qaMissingAnswer'))
    item.output = JSON.stringify([{ id: 'q', question: 'Which city?', answer: 'Kyoto' }])
    await nextTick()
    expect(root.querySelector('.inline-qa-a')?.textContent).toBe('Kyoto')
  } finally {
    root.remove()
    app.unmount()
  }
})

it('keeps the tool segment collapsed and pages through only pending tools', async () => {
  const complete = reactive<ToolCallItem>({ toolCallId: 'past', toolName: 'exec', command: 'run',
    status: 'completed', requiresApproval: false, params: { command: 'past command' } })
  const parent = reactive<ToolCallItem>({ toolCallId: 'parent', toolName: 'run_subagent', command: 'run',
    status: 'executing', requiresApproval: false, params: {}, subagentTitle: 'Reviewer' })
  const nested = reactive<ToolCallItem>({ toolCallId: 'nested', parentToolCallId: 'parent', toolName: 'exec', command: 'run',
    status: 'pending', requiresApproval: true, params: { command: 'nested command' } })
  const pending = reactive<ToolCallItem>({ toolCallId: 'pending', toolName: 'exec', command: 'run',
    status: 'pending', requiresApproval: true, params: { command: 'current command' } })
  const items = [complete, parent, pending]
  const decisions: Array<[string, boolean]> = []
  const expanded = ref(false)
  const root = document.createElement('div')
  const app = createApp({
    setup() {
      provideChatContext({
        getSubagentChildTools: (_, id) => id === 'parent' ? [nested] : [],
        approveToolCall(id, approved) {
          decisions.push([id, approved])
          const tool = id === nested.toolCallId ? nested : pending
          tool.status = approved ? 'executing' : 'rejected'
        },
      } as ChatMessageContext)
      return () => h(ReplyToolSegment, {
        messageId: 'message', expanded: expanded.value, items,
        steps: items.map(item => ({ kind: 'tool', id: item.toolCallId, item })),
        onToggle: () => { expanded.value = !expanded.value },
      })
    },
  })
  i18n.global.locale.value = 'en-US'
  app.use(i18n).directive('tooltip', {}).mount(root)
  try {
    const summary = root.querySelector<HTMLButtonElement>('.reply-tool-segment-summary')!
    expect(summary.getAttribute('aria-expanded')).toBe('false')
    expect(summary.textContent).toContain('Approval required (2)')
    expect(root.textContent).toContain('Reviewer')
    expect(root.textContent).toContain('nested command')
    expect(root.textContent).not.toContain('past command')
    root.querySelector<HTMLButtonElement>('button[aria-label="Next approval"]')!.click()
    await nextTick()
    expect(root.textContent).toContain('2 / 2')
    expect(root.textContent).toContain('current command')
    summary.click()
    await nextTick()
    expect(summary.getAttribute('aria-expanded')).toBe('true')
    expect(root.querySelector('.approval-dock')).toBeNull()
    summary.click()
    await nextTick()
    const dock = root.querySelector('.approval-dock')!
    const approveAll = Array.from(dock.querySelectorAll('button')).find(button => button.textContent?.trim() === i18n.global.t('toolCallApproveAll'))!
    approveAll.click()
    await nextTick()
    expect(decisions).toEqual([['nested', true], ['pending', true]])
    expect(root.querySelector('.approval-dock')).toBeNull()
    expect(summary.getAttribute('aria-expanded')).toBe('false')
  } finally {
    app.unmount()
    i18n.global.locale.value = 'zh-CN'
  }
})

it('renders PendingQuestionDock from pending item params when questions is an array or store state is absent', async () => {
  const item = reactive<ToolCallItem>({
    toolCallId: 'qa-array-1',
    toolName: 'ask_questions',
    command: 'ask',
    status: 'pending',
    requiresApproval: true,
    params: {
      questions: [{ id: 'q1', question: 'Target platform?', options: ['iOS', 'Android'] }],
    },
  })
  const root = document.createElement('div')
  document.body.appendChild(root)
  const app = createApp({
    setup() {
      provideChatContext({
        getSubagentChildTools: () => [],
        approveToolCall: () => {},
      } as unknown as ChatMessageContext)
      return () => h(ReplyToolSegment, {
        messageId: 'message',
        expanded: true,
        items: [item],
        steps: [{ kind: 'tool', id: item.toolCallId, item }],
        pendingQuestions: null,
      })
    },
  })
  app.use(i18n).directive('tooltip', {}).mount(root)
  try {
    expect(root.querySelector('.qa-dock')).not.toBeNull()
    expect(root.textContent).toContain('Target platform?')
    expect(root.textContent).toContain('iOS')
  } finally {
    root.remove()
    app.unmount()
  }
})

it('auto-advances on option select or custom Enter and shows submit on every step once all answered', async () => {
  const questions = [
    { id: 'q1', question: 'Primary goal?', options: ['Productivity', 'Media'], option_descriptions: ['Notes & tasks', 'Audio & video'] },
    { id: 'q2', question: 'Platform?', options: ['Desktop', 'Mobile'] },
    { id: 'q3', question: 'Theme?', options: ['Light', 'Dark'] },
  ]
  const item = reactive<ToolCallItem>({
    toolCallId: 'qa-multi',
    toolName: 'ask_questions',
    command: 'ask',
    status: 'pending',
    requiresApproval: true,
    params: { questions: JSON.stringify(questions) },
  })
  const submitted: string[] = []
  const root = document.createElement('div')
  document.body.appendChild(root)
  const app = createApp({
    setup() {
      provideChatContext({ getSubagentChildTools: () => [] } as unknown as ChatMessageContext)
      return () => h(ReplyToolSegment, {
        messageId: 'message',
        expanded: false,
        items: [item],
        steps: [{ kind: 'tool', id: item.toolCallId, item }],
        pendingQuestions: { toolCallId: item.toolCallId, questions },
        onSubmitAnswers: (id, answers) => { submitted.push(id, answers) },
      })
    },
  })
  app.use(i18n).directive('tooltip', {}).mount(root)
  try {
    const dock = root.querySelector('.qa-dock')!
    expect(dock.textContent).toContain('Primary goal?')
    expect(dock.textContent).toContain('Notes & tasks')
    expect(dock.textContent).not.toContain('Platform?')
    // Selecting a preset option auto-advances to question 2.
    dock.querySelectorAll<HTMLInputElement>('input[type=radio]')[0]!.click()
    await nextTick()
    expect(dock.textContent).toContain('Platform?')
    // Selecting custom input + typing + pressing Enter advances to question 3.
    dock.querySelectorAll<HTMLInputElement>('input[type=radio]')[2]!.click()
    await nextTick()
    const input = dock.querySelector<HTMLInputElement>('.qa-custom-input')!
    input.value = 'Web'
    input.dispatchEvent(new Event('input'))
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await nextTick()
    expect(dock.textContent).toContain('Theme?')
    // Answering question 3 completes all answers.
    dock.querySelectorAll<HTMLInputElement>('input[type=radio]')[1]!.click()
    await nextTick()
    // Navigate back to middle question (2/3): Prev, Next, and Submit all appear together.
    dock.querySelectorAll<HTMLButtonElement>('.qa-dot')[1]!.click()
    await nextTick()
    expect(dock.textContent).toContain('Platform?')
    const rightButtons = Array.from(dock.querySelectorAll<HTMLButtonElement>('.qa-footer-right button'))
    expect(rightButtons).toHaveLength(3)
    expect(rightButtons[0]!.textContent?.trim()).toBe(i18n.global.t('qaPrevQuestion'))
    expect(rightButtons[1]!.textContent?.trim()).toBe(i18n.global.t('qaNextQuestion'))
    expect(rightButtons[2]!.textContent?.trim()).toBe(i18n.global.t('qaSubmit'))
    // Submit from middle question goes to confirmation, then submits all answers.
    rightButtons[2]!.click()
    await nextTick()
    expect(Array.from(dock.querySelectorAll('.qa-confirm-answer'), el => el.textContent)).toEqual(['Productivity', 'Web', 'Dark'])
    dock.querySelector<HTMLButtonElement>('.approval-btn--approve')!.click()
    await nextTick()
    expect(submitted).toEqual(['qa-multi', JSON.stringify([
      { questionId: 'q1', selectedOption: 0, customAnswer: '' },
      { questionId: 'q2', selectedOption: -1, customAnswer: 'Web' },
      { questionId: 'q3', selectedOption: 1, customAnswer: '' },
    ])])
  } finally {
    root.remove()
    app.unmount()
  }
})

it('triggers manual approval notification for pending ask_questions without including it in batch approvals', () => {
  const qaTool: ToolCallItem = {
    toolCallId: 'qa-notify',
    toolName: 'ask_questions',
    command: 'ask',
    status: 'pending',
    requiresApproval: true,
    params: { questions: JSON.stringify([{ id: 'q1', question: 'Ready?', options: ['Yes'] }]) },
  }
  expect(isBatchApprovableTool(qaTool)).toBe(false)
  expect(isNewManualApproval(undefined, qaTool)).toBe(true)
  expect(isNewManualApproval(qaTool, qaTool)).toBe(false)
})

it('loads deferred history output only on expansion and shares retries across inline and inspector views', async () => {
  const [batch] = buildReplyBatchesFromHistory('session/one', {
    messages: [{ id: 'msg?', sessionId: 'session/one', role: 'assistant', content: '', createdAt: '' }],
    thinkingByAssistantMessageId: {}, hasMore: false,
    toolCallsByAssistantMessageId: {
      'msg?': [{ toolCallId: 'call#', toolName: 'exec', command: 'run', params: { command: 'pwd' },
        status: 'completed', requiresApproval: false, outputDeferred: true }],
    },
  })
  const item = batch!.toolCalls[0]!
  const pending = Promise.withResolvers<never>()
  const get = vi.spyOn(apiClient, 'get').mockReturnValueOnce(pending.promise).mockResolvedValueOnce({
    data: { output: JSON.stringify({ stdout: 'loaded text', stderr: '', exit_code: 0,
      duration_ms: 5, working_directory: '/', shell: 'sh', truncated: false, timed_out: false }) },
  })
  const root = document.createElement('div')
  const app = createApp({ render: () => [h(ToolCallCard, { item }), h(ToolCallInline, { item })] })
  app.use(i18n).directive('tooltip', {}).mount(root)
  try {
    const details = root.querySelector('details')!
    const row = root.querySelector<HTMLButtonElement>('.inline-tool-row')!
    expect(get).not.toHaveBeenCalled()
    details.open = true
    await expect.poll(() => get.mock.calls.length).toBe(1)
    expect(get).toHaveBeenCalledWith('/api/sessions/session%2Fone/messages/msg%3F/tools/call%23/output')
    row.click()
    await expect.poll(() => root.querySelector('.inline-output')?.textContent).toContain(i18n.global.t('loading'))
    expect(get).toHaveBeenCalledTimes(1)
    pending.reject(new Error('offline'))
    await expect.poll(() => root.querySelectorAll('[role="alert"]').length).toBe(2)
    details.querySelector('button')!.click()
    await expect.poll(() => root.querySelector('.inline-exec-pre')?.textContent).toBe('loaded text')
    expect(details.querySelector('.tool-exec-pre')?.textContent).toBe('loaded text')
    row.click()
    await nextTick()
    row.click()
    await nextTick()
    expect(get).toHaveBeenCalledTimes(2)
    expect(item.output).toBeUndefined()
  } finally {
    app.unmount()
    get.mockRestore()
  }
})
