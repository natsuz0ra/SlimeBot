import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { computed, createApp, h, nextTick, reactive, ref } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { sessionAPI, type MessageItem } from '../src/api/chat'
import { apiClient } from '../src/api/client'
import AssistantMessageBody from '../src/components/chat/AssistantMessageBody.vue'
import WebCitationsBar from '../src/components/chat/WebCitationsBar.vue'
import SettingsWebSearchDialog from '../src/components/settings/SettingsWebSearchDialog.vue'
import type { WebSearchMode, WebSearchProvider } from '../src/types/settings'
import BackgroundTasksBar from '../src/components/chat/BackgroundTasksBar.vue'
import ChatComposer from '../src/components/chat/ChatComposer.vue'
import SessionSearchBar from '../src/components/chat/SessionSearchBar.vue'
import { findMessageSearchRanges } from '../src/utils/sessionSearchHighlight'
import ChatMessageList from '../src/components/chat/ChatMessageList.vue'
import MessageSelectionPopover from '../src/components/chat/MessageSelectionPopover.vue'
import { provideChatContext, type ChatMessageContext } from '../src/composables/chat/useChatContext'
import { useHomeSessionActions } from '../src/composables/home/useHomeSessionActions'
import { i18n } from '../src/i18n'
import { useChatStore } from '../src/stores/chat'
import type { ComposerReplyReference } from '../src/utils/composerReply'
import { getAssistantSelection, getMessageSelection, getMessageSelectionTarget, quotePopoverPosition } from '../src/utils/messageSelection'

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() }))
vi.mock('../src/composables/useToast', () => ({ useToast: () => toast }))
vi.mock('../src/stores/chat', () => ({ useChatStore: vi.fn() }))
vi.mock('../src/composables/chat/useVoiceInput', () => ({
  useVoiceInput: () => ({ state: 'idle', cancel: vi.fn() }),
}))
vi.mock('../src/components/chat/ChatMessageItem.vue', () => ({
  default: {
    props: ['item'],
    render() {
      return h('div', { class: this.item.role === 'assistant' ? 'assistant-message-item' : 'user-message-item' }, [
        h('div', { class: this.item.role === 'assistant' ? 'bubble-markdown' : 'user-message-content' }, this.item.content),
        h('input'),
      ])
    },
  },
}))

const clipboard = { writeText: vi.fn(), readText: vi.fn() }
const mounted = new Set<() => void>()

beforeEach(() => {
  i18n.global.locale.value = 'en-US'
  Object.defineProperty(navigator, 'clipboard', { value: clipboard, configurable: true })
  clipboard.writeText.mockResolvedValue(undefined)
  clipboard.readText.mockResolvedValue('Pasted')
})

afterEach(() => {
  mounted.forEach(unmount => unmount())
  mounted.clear()
  document.getSelection()?.removeAllRanges()
  Reflect.deleteProperty(navigator, 'clipboard')
  localStorage.clear()
  vi.restoreAllMocks()
  vi.clearAllMocks()
  vi.useRealTimers()
})

function mount(setup: Parameters<typeof createApp>[0], install?: (app: ReturnType<typeof createApp>) => void) {
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp(setup).use(i18n).directive('tooltip', {})
  install?.(app)
  app.mount(container)
  mounted.add(() => {
    app.unmount()
    container.remove()
  })
  return container
}

function select(startNode: Node, start: number, endNode: Node, end: number) {
  const range = document.createRange()
  range.setStart(startNode, start)
  range.setEnd(endNode, end)
  const selection = document.getSelection()!
  selection.removeAllRanges()
  selection.addRange(range)
  return selection
}

function getButton(container: ParentNode, name: string) {
  return Array.from(container.querySelectorAll('button')).find(button =>
    button.getAttribute('aria-label') === name || button.textContent?.trim().startsWith(name))
}

it('shows four web sources and expands the remaining external links', async () => {
  const sources = Array.from({ length: 6 }, (_, n) => ({
    title: `Report ${n + 1}`,
    url: `https://example.com/${n + 1}`,
    domain: 'example.com',
    content: 'Summary from the provider.',
  }))
  const container = mount({ render: () => h(WebCitationsBar, { sources }) })
  expect(container.querySelector('section')?.getAttribute('aria-label')).toBe('Sources (6)')
  expect(container.querySelectorAll('a')).toHaveLength(4)
  const button = getButton(container, 'Show 2 more')!
  button.click()
  await nextTick()
  expect(container.querySelectorAll('a')).toHaveLength(6)
  const last = container.querySelector<HTMLAnchorElement>('a[href="https://example.com/6"]')!
  expect(last.target).toBe('_blank')
  expect(last.rel).toContain('noopener')
  expect(button.getAttribute('aria-expanded')).toBe('true')
  button.click()
  await nextTick()
  expect(container.querySelectorAll('a')).toHaveLength(4)
})

it('displays search modes and saved provider key reuse in the web search dialog', async () => {
  const state = reactive({
    mode: 'auto' as WebSearchMode,
    provider: 'auto' as WebSearchProvider,
    apiKeys: { tavily: '', deepseek: '', zhipu: '', kimi: '' },
  })
  mount({ render: () => h(SettingsWebSearchDialog, {
    visible: true,
    saving: false,
    status: {
      resolvedProvider: 'deepseek',
      usingModelKey: true,
      availableProviders: [{ provider: 'deepseek', ready: true, usingModelKey: true, hasModelKey: true }],
    },
    ...state,
    'onUpdate:mode': (mode: WebSearchMode) => { state.mode = mode },
    'onUpdate:provider': (provider: WebSearchProvider) => { state.provider = provider },
    'onUpdate:apiKeys': (apiKeys: typeof state.apiKeys) => { state.apiKeys = apiKeys },
  }) })
  await nextTick()
  const dialog = document.querySelector('[role="dialog"]')!
  const tavilyKey = dialog.querySelector<HTMLInputElement>('#settings-web-search-key-tavily')!
  const deepseekKey = dialog.querySelector<HTMLInputElement>('#settings-web-search-key-deepseek')!
  expect(tavilyKey.value).toBe('')
  expect(tavilyKey.placeholder).toBe('tvly-…')
  expect(deepseekKey.placeholder).toContain('reuse saved model API key')
  expect(dialog.textContent).toContain('Reuses model key')
  dialog.querySelector<HTMLInputElement>('input[value="tool_only"]')!.click()
  expect(state.mode).toBe('tool_only')
  expect(dialog.querySelector('select')).toBeNull()
  const trigger = dialog.querySelector<HTMLButtonElement>('button[aria-haspopup="listbox"]')!
  trigger.click()
  await nextTick()
  const deepseekOption = Array.from(document.querySelectorAll<HTMLElement>('[role="option"]'))
    .find(option => option.textContent?.trim() === 'DeepSeek')!
  deepseekOption.click()
  await nextTick()
  expect(state.provider).toBe('deepseek')
})

it('places copy, fork and reply immediately before the timestamp of a collapsed completed response', async () => {
  vi.useFakeTimers()
  const streaming = ref(false)
  const empty = ref(false)
  const readOnly = computed(() => readOnlyValue.value)
  const readOnlyValue = ref(false)
  const forking = ref(false)
  const forkFromMessage = vi.fn(async () => {})
  const replyToMessage = vi.fn()
  const item = reactive<MessageItem>({
    id: 'live', persistedId: 'saved', sessionId: 'session', role: 'assistant',
    content: '<!-- THINKING:t -->\nAnswer', createdAt: '2026-12-14T12:34:00Z',
  })
  vi.mocked(useChatStore).mockReturnValue({ replyBatches: [] } as unknown as ReturnType<typeof useChatStore>)
  const root = mount({
    setup() {
      provideChatContext({
        waiting: computed(() => false), isMessagePlatformSession: readOnly, forkingSession: computed(() => forking.value),
        forkFromMessage, replyToMessage, isStreamingMessage: () => streaming.value, isReplyToolCollapsed: () => true,
        getReplyTimeline: () => empty.value ? [] : [{ id: 'thinking', kind: 'thinking', content: 'Thinking', done: true }],
        isEmptyPlaceholder: () => empty.value, getReplyElapsedMs: () => undefined,
        isAssistantErrorMessage: () => false,
      } as unknown as ChatMessageContext)
      return () => h(AssistantMessageBody, { item })
    },
  })
  const group = root.querySelector('.assistant-message-meta')!
  expect(Array.from(group.querySelectorAll('button, time'), node => node.getAttribute('aria-label') ?? node.tagName)).toEqual([
    'Copy message', 'Fork session from here', 'Reply to this response', 'TIME',
  ])
  expect(group.firstElementChild?.nextElementSibling?.tagName).toBe('TIME')
  expect(root.querySelector('.reply-collapse-timestamp')).toBeNull()

  getButton(group, 'Copy message')!.click()
  await vi.advanceTimersByTimeAsync(0)
  expect(clipboard.writeText).toHaveBeenCalledWith('Answer')
  expect(toast.success).toHaveBeenCalledWith('Copied')
  expect(group.querySelector('.lucide-check')).not.toBeNull()
  await vi.advanceTimersByTimeAsync(1500)
  expect(group.querySelector('.lucide-copy')).not.toBeNull()

  getButton(group, 'Fork session from here')!.click()
  getButton(group, 'Reply to this response')!.click()
  expect(forkFromMessage).toHaveBeenCalledWith('saved')
  expect(replyToMessage).toHaveBeenCalledWith(item)

  readOnlyValue.value = true
  forking.value = true
  await nextTick()
  expect(getButton(group, 'Reply to this response')).toBeUndefined()
  expect(getButton(group, 'Fork session from here')).toBeUndefined()
  forking.value = false
  delete item.persistedId
  await nextTick()
  expect(getButton(group, 'Fork session from here')).toBeUndefined()
  item.seq = 1
  await nextTick()
  expect(getButton(group, 'Fork session from here')).toBeDefined()
  streaming.value = true
  await nextTick()
  expect(root.querySelector('.assistant-message-actions')).toBeNull()
  streaming.value = false
  empty.value = true
  await nextTick()
  expect(root.querySelector('.assistant-message-meta')).toBeNull()
})

async function mountComposer(value = 'first second') {
  const model = ref(value)
  const sessionId = ref('chat')
  const replyReference = ref<ComposerReplyReference | null>(null)
  const composer = ref<InstanceType<typeof ChatComposer> | null>(null)
  const root = mount({
    render: () => h(ChatComposer, {
      ref: composer, modelValue: model.value, replyReference: replyReference.value, sessionId: sessionId.value,
      'onUpdate:modelValue': text => { model.value = text }, onClearReplyReference: () => { replyReference.value = null },
      selectedModelId: 'model', selectedThinkingLevel: 'off', selectedSubagentModelId: '',
      modelSelectOptions: [], thinkingSelectOptions: [], subagentModelSelectOptions: [], modelOptionsCount: 0,
      sendDisabled: false, sendBlocked: false, stopDisabled: true, isStreaming: false,
      pendingFiles: [], placeholder: 'Write a message', planMode: false, approvalMode: 'standard',
      workingDirectory: '', workspaceEditable: false, stopBackgroundTask: async () => false,
      stopBackgroundTasks: () => false,
    }),
  })
  await nextTick()
  await nextTick()
  return { root, model, sessionId, replyReference, composer, editor: root.querySelector<HTMLElement>('[contenteditable]')! }
}

function firstTextNode(editor: HTMLElement): Node {
  return editor.querySelector('p')?.firstChild ?? editor.firstChild!
}

async function openMenu(editor: HTMLElement, x = 40, y = 50) {
  const event = new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 2 })
  editor.dispatchEvent(event)
  await nextTick()
  expect(event.defaultPrevented).toBe(true)
  const menu = document.querySelector<HTMLElement>('.app-context-menu')!
  expect(menu).not.toBeNull()
  return menu
}

it('keeps the background drawer open when using the task context menu', async () => {
  const stopTask = vi.fn(async () => true)
  const tasks = ref([
    { taskId: 'one', processId: 'pid-1', status: 'running' },
    { taskId: 'two', processId: 'pid-2', status: 'running', command: 'echo ' + 'word '.repeat(60) + 'end' },
  ])
  const root = mount({ render: () => h(BackgroundTasksBar, { tasks: tasks.value, stopTask, stopAll: () => false }) })
  root.querySelector<HTMLButtonElement>('.bg-tasks-trigger')!.click()
  await nextTick()
  const rows = root.querySelectorAll<HTMLElement>('.bg-tasks-item')
  const menu = await openMenu(rows[1])
  const danger = menu.querySelector('.app-context-menu-item--danger')
  expect(danger).toBe(getButton(menu, 'Stop'))
  expect(danger?.textContent?.trim()).toBe('Stop')
  expect(danger?.querySelector('svg')?.getAttribute('stroke')).toBe('currentColor')
  expect(getButton(menu, 'Copy')!.classList.contains('app-context-menu-item--danger')).toBe(false)
  getButton(menu, 'Copy')!.click()
  await nextTick()
  expect(clipboard.writeText).toHaveBeenCalledWith(tasks.value[1].command)
  expect(root.querySelector('.bg-tasks-popover')).not.toBeNull()
  expect(document.querySelector('.app-context-menu')).toBeNull()
  getButton(await openMenu(rows[1]), 'Stop')!.click()
  await nextTick()
  expect(stopTask).toHaveBeenCalledExactlyOnceWith('two')
  expect(getButton(await openMenu(rows[1]), 'Stop')!.disabled).toBe(true)
  tasks.value.pop()
  await nextTick()
  expect(document.querySelector('.app-context-menu')).toBeNull()
  getButton(await openMenu(rows[0]), 'Copy')!.click()
  expect(clipboard.writeText).toHaveBeenLastCalledWith('pid-1')
})

it('shows reply and quote references directly above the composer and dismisses them', async () => {
  const { root, replyReference, composer, editor } = await mountComposer()
  replyReference.value = { kind: 'reply', messageId: 'm', preview: 'A previous reply', content: 'A previous reply' }
  await nextTick()
  const banner = root.querySelector('.composer-reply-reference')!
  expect(banner.textContent).toContain('Replying to')
  expect(banner.textContent).toContain('A previous reply')
  expect(banner.nextElementSibling?.classList.contains('input-container')).toBe(true)
  composer.value!.focusInput()
  expect(document.activeElement).toBe(editor)
  replyReference.value = { ...replyReference.value, kind: 'quote' }
  await nextTick()
  expect(banner.textContent).toContain('Quoting')
  getButton(banner, 'Remove reference')!.click()
  await nextTick()
  expect(root.querySelector('.composer-reply-reference')).toBeNull()
})

it('cuts, copies, pastes and selects all using the captured composer range', async () => {
  const { model, editor } = await mountComposer()
  editor.focus()
  select(firstTextNode(editor), 0, firstTextNode(editor), 5)
  let menu = await openMenu(editor, window.innerWidth, window.innerHeight)
  expect(parseInt(menu.style.left, 10)).toBeLessThan(window.innerWidth)
  expect(parseInt(menu.style.top, 10)).toBeLessThan(window.innerHeight)
  const copy = getButton(menu, 'Copy')!
  const press = new MouseEvent('mousedown', { bubbles: true, cancelable: true })
  copy.dispatchEvent(press)
  expect(press.defaultPrevented).toBe(true)
  select(firstTextNode(editor), 6, firstTextNode(editor), 12)
  copy.click()
  await nextTick()
  expect(clipboard.writeText).toHaveBeenLastCalledWith('first')
  expect(model.value).toBe('first second')

  menu = await openMenu(editor)
  getButton(menu, 'Cut')!.click()
  await expect.poll(() => model.value).toBe('first ')
  expect(clipboard.writeText).toHaveBeenLastCalledWith('second')
  expect(document.activeElement).toBe(editor)

  menu = await openMenu(editor)
  expect(getButton(menu, 'Cut')!.disabled).toBe(true)
  expect(getButton(menu, 'Copy')!.disabled).toBe(true)
  getButton(menu, 'Paste')!.click()
  await expect.poll(() => model.value).toBe('first Pasted')

  menu = await openMenu(editor)
  getButton(menu, 'Select all')!.click()
  expect(document.getSelection()?.toString()).toBe('first Pasted')
  expect(document.activeElement).toBe(editor)
  await nextTick()
  expect(document.querySelector('.app-context-menu')).toBeNull()
})

it('restores the menu selection and uses native desktop paste without browser clipboard access', async () => {
  const { editor } = await mountComposer()
  const paste = vi.fn(async () => ({ focus: document.activeElement, selection: document.getSelection()?.toString() }))
  vi.stubGlobal('slimebotDesktop', { paste })
  try {
    editor.focus()
    select(firstTextNode(editor), 0, firstTextNode(editor), 5)
    const menu = await openMenu(editor)
    select(firstTextNode(editor), 6, firstTextNode(editor), 12)
    getButton(menu, 'Paste')!.click()
    expect(paste).toHaveBeenCalledTimes(1)
    const result = await paste.mock.results[0].value
    expect(result.focus).toBe(editor)
    expect(result.selection).toBe('first')
    expect(clipboard.readText).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
  } finally {
    vi.unstubAllGlobals()
  }
})

it('preserves the composer on clipboard errors, ignores stale paste and closes on Escape or outside clicks', async () => {
  const { model, editor, sessionId } = await mountComposer()
  select(firstTextNode(editor), 0, firstTextNode(editor), 5)
  let menu = await openMenu(editor)
  clipboard.writeText.mockRejectedValueOnce(new Error('denied'))
  getButton(menu, 'Cut')!.click()
  await nextTick()
  await nextTick()
  expect(model.value).toBe('first second')
  expect(toast.error).toHaveBeenCalledWith('Copy failed')

  clipboard.readText.mockRejectedValueOnce(new Error('denied'))
  menu = await openMenu(editor)
  getButton(menu, 'Paste')!.click()
  await nextTick()
  expect(toast.error).toHaveBeenCalledWith('Could not read the clipboard')

  let resolve!: (text: string) => void
  clipboard.readText.mockReturnValueOnce(new Promise<string>(done => { resolve = done }))
  menu = await openMenu(editor)
  getButton(menu, 'Paste')!.click()
  sessionId.value = 'another'
  await nextTick()
  resolve('stale content')
  await nextTick()
  expect(model.value).toBe('first second')

  await openMenu(editor)
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  await nextTick()
  expect(document.querySelector('.app-context-menu')).toBeNull()
  await openMenu(editor)
  document.body.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
  await nextTick()
  expect(document.querySelector('.app-context-menu')).toBeNull()
})

function selectionFixture() {
  const root = document.createElement('section')
  root.innerHTML = `
    <div data-message-id="assistant"><div class="assistant-message-item">
      <div class="bubble-markdown"><p>First answer</p><button>Copy code</button></div>
      <div class="bubble-markdown"><p>Second answer</p></div>
    </div></div>
    <div data-message-id="user"><div class="user-message-item"><div class="user-message-content">Question</div></div></div>`
  document.body.append(root)
  mounted.add(() => root.remove())
  return {
    root, first: root.querySelector('p')!.firstChild!, second: root.querySelectorAll('p')[1]!.firstChild!,
    control: root.querySelector('button')!.firstChild!, user: root.querySelector('.user-message-content')!,
  }
}

it('resolves only ranges in one assistant message and omits controls between text segments', () => {
  const { root, first, second, control, user } = selectionFixture()
  const inside = select(first, 0, second, 6)
  expect(getAssistantSelection(root, inside)).toMatchObject({ messageId: 'assistant', text: 'First answer\n\nSecond' })
  expect(getAssistantSelection(root, select(first, 0, control, 4))).toBeNull()
  expect(getAssistantSelection(root, select(first, 0, user.firstChild!, 4))).toBeNull()
  const userSelection = select(user.firstChild!, 0, user.firstChild!, 8)
  expect(getAssistantSelection(root, userSelection)).toBeNull()
  expect(getMessageSelection(root, userSelection)?.text).toBe('Question')
  expect(getMessageSelectionTarget(root, user)).toBe(user)
  expect(getMessageSelectionTarget(root, root)).toBe(root)
  expect(getMessageSelection(root, select(first, 0, first, 0))).toBeNull()
})

it('positions the quote control within the viewport and flips it near the top', () => {
  const size = { width: 90, height: 28 }
  const viewport = { width: 320, height: 240, top: 32 }
  expect(quotePopoverPosition({ left: 0, width: 10, top: 38, bottom: 45 }, size, viewport)).toEqual({ x: 8, y: 53 })
  expect(quotePopoverPosition({ left: 300, width: 10, top: 220, bottom: 232 }, size, viewport)).toEqual({ x: 222, y: 184 })
  expect(quotePopoverPosition({ left: 122, width: 40, top: 120, bottom: 140 }, size, viewport)).toEqual({ x: 97, y: 84 })
})

it('quotes a text selection and dismisses the popover on scroll, Escape or read-only state', async () => {
  const { root, first } = selectionFixture()
  vi.spyOn(root, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 450, 360))
  Object.defineProperty(Range.prototype, 'getBoundingClientRect', {
    configurable: true, value: () => new DOMRect(50, 100, 120, 16),
  })
  mounted.add(() => Reflect.deleteProperty(Range.prototype, 'getBoundingClientRect'))
  const onQuote = vi.fn()
  const disabled = ref(false)
  mount({ render: () => h(MessageSelectionPopover, { root, disabled: disabled.value, onQuote }) })
  const activePopover = () => {
    const el = document.querySelector<HTMLButtonElement>('.message-selection-popover')
    return el && !el.classList.contains('selection-popover-leave-active') ? el : null
  }
  async function showSelection() {
    select(first, 0, first, 5)
    document.dispatchEvent(new Event('selectionchange'))
    await nextTick()
    await nextTick()
    return activePopover()
  }
  const quote = (await showSelection())!
  expect(quote.textContent).toContain('Quote')
  quote.click()
  expect(onQuote).toHaveBeenCalledWith('assistant', 'First')
  expect(document.getSelection()?.isCollapsed).toBe(true)
  await nextTick()
  expect(await showSelection()).not.toBeNull()
  root.dispatchEvent(new Event('scroll'))
  await nextTick()
  expect(activePopover()).toBeNull()
  expect(await showSelection()).not.toBeNull()
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  await nextTick()
  expect(activePopover()).toBeNull()
  disabled.value = true
  await nextTick()
  expect(await showSelection()).toBeNull()
})

it('offers read-only chat copy, scoped Select All and quoting only in editable chats', async () => {
  const readOnly = ref(false)
  const onQuote = vi.fn()
  const messages: MessageItem[] = [
    { id: 'assistant', sessionId: 'chat', role: 'assistant', content: 'A prior reply', createdAt: '' },
    { id: 'user', sessionId: 'chat', role: 'user', content: 'A question', createdAt: '' },
  ]
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  })
  mounted.add(() => vi.unstubAllGlobals())
  vi.mocked(useChatStore).mockReturnValue({
    currentSessionId: 'chat', replyBatches: [], learnedSkills: [], contextCompactionActivities: [],
    isStreamingMessage: () => false,
  } as unknown as ReturnType<typeof useChatStore>)
  const root = mount({
    setup() {
      provideChatContext({
        isMessagePlatformSession: computed(() => readOnly.value), quoteMessageSelection: onQuote,
      } as unknown as ChatMessageContext)
      return () => h(ChatMessageList, {
        messages, showScrollToBottom: false, loadingOlderHistory: false, setMessagesRef: () => {},
      })
    },
  })
  const assistant = root.querySelector<HTMLElement>('.bubble-markdown')!
  const user = root.querySelector<HTMLElement>('.user-message-content')!

  let menu = await openMenu(assistant)
  expect(getButton(menu, 'Copy')!.disabled).toBe(true)
  getButton(menu, 'Select all')!.click()
  expect(document.getSelection()?.toString()).toBe('A prior reply')

  select(assistant.firstChild!, 2, assistant.firstChild!, 7)
  menu = await openMenu(assistant)
  getButton(menu, 'Quote')!.click()
  expect(onQuote).toHaveBeenCalledWith('assistant', 'prior')
  expect(document.getSelection()?.isCollapsed).toBe(true)

  readOnly.value = true
  select(assistant.firstChild!, 0, assistant.firstChild!, 1)
  menu = await openMenu(assistant)
  expect(getButton(menu, 'Quote')).toBeUndefined()
  getButton(menu, 'Copy')!.click()
  expect(clipboard.writeText).toHaveBeenCalledWith('A')

  menu = await openMenu(user)
  getButton(menu, 'Select all')!.click()
  expect(document.getSelection()?.toString()).toBe('A question')
  await nextTick()

  const event = new MouseEvent('contextmenu', { bubbles: true, cancelable: true })
  root.querySelector('input')!.dispatchEvent(event)
  expect(event.defaultPrevented).toBe(false)
  expect(document.querySelector('.app-context-menu')).toBeNull()
})

it('posts an encoded session ID and optional fork body', async () => {
  const response = { id: 'forked', name: 'Fork', updatedAt: 'now' }
  const post = vi.spyOn(apiClient, 'post').mockResolvedValue({ data: response })
  await expect(sessionAPI.fork('platform:id/a', { upToMessageId: 'message', name: 'Fork' })).resolves.toEqual(response)
  expect(post).toHaveBeenNthCalledWith(1, '/api/sessions/platform%3Aid%2Fa/fork', { upToMessageId: 'message', name: 'Fork' })
  await sessionAPI.fork('session')
  expect(post).toHaveBeenNthCalledWith(2, '/api/sessions/session/fork', undefined)
})

it('forks from sidebar and reply through one action and clears sent composer references', async () => {
  const source = { id: 'source', name: 'Original', updatedAt: 'now' }
  const forked = { id: 'forked', name: 'Original (Fork)', updatedAt: 'now' }
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/tasks', name: 'tasks', component: {} }] })
  await router.push('/tasks')
  const inputValue = ref('')
  const activeSessionMenu = ref<{ id: string; x: number; y: number } | null>({ id: source.id, x: 1, y: 2 })
  const store = reactive({
    sessions: [source, forked], currentSessionId: source.id, hasMoreSessions: false, waiting: false, focusedMessageId: '',
    loadSessions: vi.fn(async () => {}), setChatViewActive: vi.fn(), connectSocket: vi.fn(),
    selectSession: vi.fn(async (id: string) => { store.currentSessionId = id }),
    refreshContextUsage: vi.fn(async () => {}),
    sendMessage: vi.fn(async (..._args: unknown[]) => true),
  })
  let actions!: ReturnType<typeof useHomeSessionActions>
  mount({
    setup() {
      actions = useHomeSessionActions({
        t: (key, params) => i18n.global.t(key, params ?? {}),
        toast: toast as unknown as Parameters<typeof useHomeSessionActions>[0]['toast'],
        store: store as unknown as ReturnType<typeof useChatStore>,
        uiState: { inputValue, activeSessionMenu, pendingFiles: ref([]), drawerOpen: ref(false), loading: ref(false),
          renameVisible: ref(false), renameValue: ref(''), renameTargetId: ref(''), topMenuVisible: ref(false),
          deleteConfirmVisible: ref(false), deleteTargetId: ref('') },
        modelState: { selectedModelId: ref('model'), thinkingLevel: ref('off'), subagentModelId: ref(''),
          refreshModelOptions: async () => {} },
        scrollState: { autoStickToBottom: ref(true), scrollMessagesToBottom: vi.fn(),
          queueScrollMessagesToBottom: vi.fn(), scrollToMessage: async () => {} },
        sendDisabled: ref(false),
      })
      return () => h('div')
    },
  }, app => { app.use(router) })
  await nextTick()
  const fork = vi.spyOn(sessionAPI, 'fork').mockResolvedValue(forked)
  await actions.forkSession(source.id)
  expect(fork).toHaveBeenNthCalledWith(1, source.id, { name: 'Original (Fork)' })
  expect(activeSessionMenu.value).toBeNull()
  expect(store.loadSessions).toHaveBeenCalledWith(true)
  expect(store.selectSession).toHaveBeenCalledWith(forked.id)

  await actions.forkSession(source.id, 'assistant')
  expect(fork).toHaveBeenNthCalledWith(2, source.id, { upToMessageId: 'assistant', name: 'Original (Fork)' })
  expect(toast.success).toHaveBeenCalledWith('Session forked')
  fork.mockRejectedValueOnce(new Error('network'))
  await actions.forkSession(source.id)
  expect(toast.error).toHaveBeenCalledWith('Could not fork the session')
  expect(actions.forkingSession.value).toBe(false)

  actions.setReplyReference({ kind: 'quote', messageId: 'assistant', content: 'Prior answer', preview: 'Prior answer' })
  inputValue.value = 'Follow up'
  store.sendMessage.mockResolvedValueOnce(false)
  await actions.sendMessage()
  expect(actions.replyReference.value?.messageId).toBe('assistant')
  await actions.sendMessage()
  expect(store.sendMessage).toHaveBeenLastCalledWith(
    '<!-- REPLY_REF:{"kind":"quote","messageId":"assistant","preview":"Prior answer","content":"Prior answer"} -->\nFollow up',
    'model',
    [],
    'off',
    '',
  )
  expect(actions.replyReference.value).toBeNull()
  expect(inputValue.value).toBe('')
})

it('debounces session search and navigates every occurrence across messages', async () => {
  vi.useFakeTimers()
  const first = { messageId: 'old', seq: 1, role: 'user' as const, snippet: '猫 猫', matchCount: 2, createdAt: '' }
  const second = { messageId: 'new', seq: 201, role: 'assistant' as const, snippet: '猫', matchCount: 1, createdAt: '' }
  const search = vi.spyOn(sessionAPI, 'findContent').mockResolvedValue({ matches: [first, second], total: 3 })
  const openMatch = vi.fn(async () => {})
  const close = vi.fn()
  const root = mount({ setup: () => () => h(SessionSearchBar, {
    sessionId: 'session', mode: 'rail', openMatch, onClose: close,
  }) })
  const input = root.querySelector('input')!
  input.value = '猫'
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await vi.advanceTimersByTimeAsync(199)
  expect(search).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(1)
  expect(search).toHaveBeenCalledWith('session', '猫', expect.any(AbortSignal))
  expect(openMatch).toHaveBeenLastCalledWith(second, '猫', 0, expect.any(Function))

  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
  expect(openMatch).toHaveBeenLastCalledWith(first, '猫', 1, expect.any(Function))
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }))
  expect(openMatch).toHaveBeenLastCalledWith(first, '猫', 0, expect.any(Function))
  await nextTick()
  expect(root.querySelector('.session-find-count')?.textContent?.trim()).toBe('1/3')
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
  expect(openMatch).toHaveBeenLastCalledWith(first, '猫', 1, expect.any(Function))
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
  expect(close).toHaveBeenCalledOnce()
})

it('finds literal Unicode ranges across Markdown nodes without changing their markup', () => {
  const message = document.createElement('article')
  message.dataset.messageId = 'msg'
  message.innerHTML = '<div class="assistant-reply-segment--text"><div class="bubble-markdown"><code>ä.+</code><strong>中</strong> Ä.+中 <button>Ä.+中</button></div></div>'
  const before = message.innerHTML
  expect(findMessageSearchRanges(message, 'Ä.+中').map(range => range.toString())).toEqual(['ä.+中', 'Ä.+中'])
  expect(message.innerHTML).toBe(before)
})
