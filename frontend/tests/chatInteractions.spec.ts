import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { computed, createApp, h, nextTick, reactive, ref, withDirectives } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { sessionAPI, type MessageItem, type ToolCallItem } from '../src/api/chat'
import { apiClient } from '../src/api/client'
import AssistantMessageBody from '../src/components/chat/AssistantMessageBody.vue'
import PendingApprovalDock from '../src/components/chat/PendingApprovalDock.vue'
import SecretRequestDrawer from '../src/components/chat/SecretRequestDrawer.vue'
import { parseSecretRequest, type SecretValues } from '../../shared/chat-protocol/secretRequest'
import MessageImagePreviews from '../src/components/chat/MessageImagePreviews.vue'
import { getAssistantMessageImages, renderMarkdown } from '../src/utils/markdown'
import { vMarkdownHighlight } from '../src/utils/markdownHighlight'
import { getUserMessageImages } from '../src/utils/messageFileReferences'
import WebCitationsBar from '../src/components/chat/WebCitationsBar.vue'
import SettingsWebSearchDialog from '../src/components/settings/SettingsWebSearchDialog.vue'
import type { WebSearchMode, WebSearchProvider } from '../src/types/settings'
import type { ReplyTimelineEntry } from '../src/types/chat'
import BackgroundTasksBar from '../src/components/chat/BackgroundTasksBar.vue'
import ChatComposer from '../src/components/chat/ChatComposer.vue'
import ComposerModelMenu from '../src/components/chat/ComposerModelMenu.vue'
import HtmlRenderCard from '../src/components/chat/HtmlRenderCard.vue'
import ChatCollapse from '../src/components/chat/ChatCollapse.vue'
import ContextUsagePopover from '../src/components/chat/ContextUsagePopover.vue'
import SessionSearchBar from '../src/components/chat/SessionSearchBar.vue'
import PlanBlock from '../src/components/chat/PlanBlock.vue'
import { findMessageSearchRanges } from '../src/utils/sessionSearchHighlight'
import ChatMessageList from '../src/components/chat/ChatMessageList.vue'
import MessageSelectionPopover from '../src/components/chat/MessageSelectionPopover.vue'
import { provideChatContext, type ChatMessageContext } from '../src/composables/chat/useChatContext'
import { useResizablePanel } from '../src/composables/home/useResizablePanel'
import { useHomeSessionActions } from '../src/composables/home/useHomeSessionActions'
import { useHomeScroll } from '../src/composables/home/useHomeScroll'
import { i18n } from '../src/i18n'
import { useChatStore } from '../src/stores/chat'
import { createEmptyChatRuntimeState, reduceChatRuntimeEvent, type ChatRuntimeEvent } from '../src/stores/chatSessionReducer'
import type { ComposerReplyReference } from '../src/utils/composerReply'
import { canEditUserMessage } from '../src/utils/messageEditing'
import { getAssistantSelection, getMessageSelection, getMessageSelectionTarget, quotePopoverPosition } from '../src/utils/messageSelection'

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() }))
vi.mock('../src/composables/useToast', () => ({ useToast: () => toast }))
vi.mock('../src/stores/chat', () => ({ useChatStore: vi.fn() }))
vi.mock('../src/composables/chat/useVoiceInput', () => ({
  useVoiceInput: () => ({
    state: voiceState,
    audioLevels: voiceLevels,
    elapsedSeconds: 0,
    cancel: () => { voiceState.value = 'idle' },
    onClick: () => { voiceState.value = voiceState.value === 'idle' ? 'recording' : 'idle' },
  }),
}))
const voiceState = ref<'idle' | 'recording'>('idle')
const voiceLevels = ref(Array<number>(12).fill(0))
const clipboard = { writeText: vi.fn(), readText: vi.fn() }
const mounted = new Set<() => void>()

beforeEach(() => {
  i18n.global.locale.value = 'en-US'
  Object.defineProperty(navigator, 'clipboard', { value: clipboard, configurable: true })
  clipboard.writeText.mockResolvedValue(undefined)
  clipboard.readText.mockResolvedValue('Pasted')
  voiceState.value = 'idle'
  voiceLevels.value = Array<number>(12).fill(0)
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

it('distinguishes plan directories from extensionless files, line links and web links', async () => {
  const findWorkspaceDirectories = vi.fn(async () => new Set(['.github', 'src/lib']))
  const openWorkspaceFile = vi.fn()
  const root = mount({
    setup() {
      provideChatContext({ findWorkspaceDirectories, openWorkspaceFile } as unknown as ChatMessageContext)
      return () => h(PlanBlock, {
        content: '[config](.github) [build](Makefile) [docs](docs/) [line](src/a.ts#L3) [web](https://example.com/) @src/lib',
      })
    },
  })
  await nextTick()
  expect(findWorkspaceDirectories).toHaveBeenCalledWith(['.github', 'Makefile', 'src/lib'], expect.any(AbortSignal))
  const links = [...root.querySelectorAll<HTMLAnchorElement>('a.markdown-file-link')]
  expect(links.filter(link => link.classList.contains('is-directory')).map(link => link.textContent)).toEqual(['config', 'lib'])
  expect(links[2]?.dataset.localFilePath).toBe('docs/')
  links[3]?.click()
  expect(openWorkspaceFile).toHaveBeenCalledWith('src/a.ts', 3, undefined)
})

it('animates repeated returns to the bottom despite late scrollend and media loads', async () => {
  vi.useFakeTimers()
  const store = reactive({ currentSessionId: 'chat', messages: [], replyBatches: [] }) as unknown as ReturnType<typeof useChatStore>
  let scroll!: ReturnType<typeof useHomeScroll>
  mount({
    setup() {
      scroll = useHomeScroll({ store, isEmptySession: ref(false) })
      return () => h('div')
    },
  })
  const el = document.createElement('div')
  let height = 2000
  Object.defineProperties(el, {
    clientHeight: { value: 500 },
    scrollHeight: { get: () => height },
  })
  el.scrollTo = vi.fn(() => { el.scrollTop = height - 500 })
  scroll.setMessagesRef(el)
  await nextTick()
  await vi.advanceTimersByTimeAsync(64)
  for (let round = 1; round <= 4; round++) {
    el.dispatchEvent(new WheelEvent('wheel', { deltaY: -800 }))
    el.scrollTop = 700
    el.dispatchEvent(new Event('scroll'))
    await scroll.scrollToBottomByButton()
    el.dispatchEvent(new Event('scrollend'))
    await vi.advanceTimersByTimeAsync(80)
    expect(el.scrollTop).toBeGreaterThan(700)
    expect(el.scrollTop).toBeLessThan(height - 500)
    if (round === 4) {
      const before = el.scrollTop
      height += 400
      el.dispatchEvent(new Event('load'))
      expect(el.scrollTop).toBe(before)
    }
    await vi.advanceTimersByTimeAsync(500)
    expect(el.scrollTop).toBe(height - 500)
  }

  el.dispatchEvent(new WheelEvent('wheel', { deltaY: -800 }))
  el.scrollTop = 700
  el.dispatchEvent(new Event('scroll'))
  await scroll.scrollToBottomByButton()
  await vi.advanceTimersByTimeAsync(80)
  el.dispatchEvent(new WheelEvent('wheel', { deltaY: -100 }))
  const interrupted = el.scrollTop - 100
  el.scrollTop = interrupted
  el.dispatchEvent(new Event('scroll'))
  await vi.advanceTimersByTimeAsync(500)
  expect(el.scrollTop).toBe(interrupted)
  expect(scroll.showScrollToBottom.value).toBe(true)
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

it('only schedules history code that approaches the viewport', async () => {
  const send = vi.fn()
  let intersect!: (entries: Partial<IntersectionObserverEntry>[]) => void
  vi.stubGlobal('Worker', class {
    postMessage = send
    terminate() {}
  })
  vi.stubGlobal('IntersectionObserver', class {
    constructor(callback: typeof intersect) { intersect = callback }
    observe() {}
    unobserve() {}
    disconnect() {}
  })
  try {
    const root = mount({ render() {
      const innerHTML = renderMarkdown('~~~js\nfirst\n~~~\n~~~js\nlast\n~~~', { deferHighlight: true })
      return withDirectives(h('div', { innerHTML }), [[vMarkdownHighlight, true]])
    } })
    await nextTick()
    const targets = root.querySelectorAll('[data-highlight-lang]')
    expect(send).not.toHaveBeenCalled()
    intersect([{ target: targets[0], isIntersecting: false }, { target: targets[1], isIntersecting: true }])
    expect(send).toHaveBeenCalledExactlyOnceWith({ language: 'js', code: 'last\n' })
  } finally {
    vi.unstubAllGlobals()
  }
})

it('keeps escaped code and controls while cancelling stale history highlights', async () => {
  const workers: FakeWorker[] = []
  class FakeWorker {
    constructor() { workers.push(this) }
    postMessage = vi.fn()
    terminate = vi.fn()
    onmessage!: (event: { data: string }) => void
    onerror!: () => void
  }
  vi.stubGlobal('Worker', FakeWorker)
  try {
    const source = ref('~~~bash\necho "<img>"\n~~~\n~~~js\nstale\n~~~')
    const root = mount({ render() {
      const innerHTML = renderMarkdown(source.value, { deferHighlight: true, codeCopyButton: true, terminalLabel: 'Run' })
      return withDirectives(h('div', { innerHTML }), [[vMarkdownHighlight, true]])
    } })
    await nextTick()
    expect(root.querySelector('img, .hljs-built_in')).toBeNull()
    expect(root.querySelector('.markdown-code-terminal-btn')).toBeTruthy()
    expect(workers[0].postMessage).toHaveBeenCalledWith({ language: 'bash', code: 'echo "<img>"\n' })
    source.value = '~~~js\nconst x = 1\n~~~\n~~~\nplain\n~~~'
    await nextTick()
    expect(workers[0].terminate).toHaveBeenCalledOnce()
    workers[0].onmessage({ data: 'stale' })
    expect(workers[1].postMessage).toHaveBeenCalledExactlyOnceWith({ language: 'js', code: 'const x = 1\n' })
    const copy = root.querySelector('.markdown-code-copy-btn')
    workers[1].onmessage({ data: '<span class="hljs-keyword" onclick="bad()">const</span> x = 1\n' })
    expect(root.querySelector('.hljs-keyword')?.textContent).toBe('const')
    expect(root.querySelector('[onclick]')).toBeNull()
    expect(root.querySelector('code')?.textContent).toBe('const x = 1\n')
    expect(root.querySelector('.markdown-code-copy-btn')).toBe(copy)
    workers[1].onerror()
    expect(root.querySelectorAll('code')[1].textContent).toBe('plain\n')
  } finally {
    vi.unstubAllGlobals()
  }
})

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

it('keeps the inline HTML title accessible and exposes copy and expand without a permanent header', async () => {
  const source = '<p>Chart contents</p>'
  const render = { id: 'inline-chart', title: 'Monthly sales', height: 240 }
  vi.spyOn(sessionAPI, 'getHtmlRender').mockResolvedValue(source)
  const root = mount({ render: () => h(HtmlRenderCard, { sessionId: 'chat', render }) })
  expect(root.querySelector('[role="status"]')?.textContent).toContain(render.title)
  expect(root.querySelector('button')).toBeNull()
  await vi.waitFor(() => expect(root.querySelector('iframe')?.title).toBe(render.title))
  const frame = root.querySelector('iframe')!
  const token = /const token = "([^"]+)"/.exec(frame.srcdoc)?.[1]
  expect(token).toBeTruthy()
  expect(root.querySelector('[role="status"]')).toBeTruthy()
  window.dispatchEvent(new MessageEvent('message', {
    source: frame.contentWindow, data: { type: 'sb-html-render-height', token, height: 240 },
  }))
  await nextTick()
  expect(root.textContent).not.toContain(render.title)
  expect(root.querySelector('[role="status"]')).toBeNull()
  const hover = async (source: Window | null, value: string | undefined, hovered: boolean) => {
    window.dispatchEvent(new MessageEvent('message', {
      source, data: { type: 'sb-html-render-hover', token: value, hovered },
    }))
    await nextTick()
    return frame.closest('.html-render-card')!.classList.contains('frame-hovered')
  }
  expect(await hover(window, token, true)).toBe(false)
  expect(await hover(frame.contentWindow, 'wrong', true)).toBe(false)
  expect(await hover(frame.contentWindow, token, true)).toBe(true)
  window.dispatchEvent(new Event('pointermove'))
  await nextTick()
  expect(frame.closest('.html-render-card')!.classList.contains('frame-hovered')).toBe(false)
  expect(await hover(frame.contentWindow, token, true)).toBe(true)
  expect(await hover(frame.contentWindow, token, false)).toBe(false)
  const copy = getButton(root, 'Copy HTML')!
  copy.focus()
  expect(document.activeElement).toBe(copy)
  copy.click()
  await vi.waitFor(() => expect(getButton(root, 'HTML copied')).toBe(copy))
  expect(clipboard.writeText).toHaveBeenCalledWith(source)
  getButton(root, 'Expand visual')!.click()
  await nextTick()
  const dialog = document.querySelector('[role="dialog"]')!
  expect(dialog.textContent).toContain(render.title)
  expect(dialog.querySelector('iframe')?.title).toBe(render.title)
})

it('keeps a streaming visual compact until the frame reports its first height', async () => {
  const render = { id: 'live-chart', title: 'Chart', height: 1600 }
  vi.spyOn(sessionAPI, 'getHtmlRender').mockResolvedValue('<p>Chart</p>')
  const root = mount({ render: () => h(HtmlRenderCard, { sessionId: 'chat', render, streaming: true }) })
  await vi.waitFor(() => expect(root.querySelector('iframe')).toBeTruthy())
  const frame = root.querySelector('iframe')!
  expect(frame.parentElement!.style.height).toBe('40px')
  expect(frame.style.height).toBe('1600px')
  expect(root.querySelector('[role="status"]')).toBeTruthy()
  const token = /const token = "([^"]+)"/.exec(frame.srcdoc)?.[1]
  window.dispatchEvent(new MessageEvent('message', {
    source: frame.contentWindow, data: { type: 'sb-html-render-height', token, height: 280 },
  }))
  await nextTick()
  expect(root.querySelector('iframe')).toBe(frame)
  expect(frame.style.height).toBe('280px')
  expect(frame.parentElement!.style.height).toBe('280px')
  expect(root.querySelector('[role="status"]')).toBeNull()
})

it('reserves the measured height on return without replaying the live expansion', async () => {
  const fetch = vi.spyOn(sessionAPI, 'getHtmlRender').mockResolvedValue('<p>Cached</p>')
  const visible = ref(true)
  const render = { id: 'return-chart', title: 'Chart', height: 1200 }
  const root = mount({ render: () => visible.value ? h(HtmlRenderCard, { sessionId: 'chat', render }) : null })
  const viewport = () => root.querySelector<HTMLElement>('.html-render-viewport')!
  expect(viewport().style.height).toBe('1200px')
  expect(viewport().classList.contains('live')).toBe(false)
  await vi.waitFor(() => expect(root.querySelector('iframe')).toBeTruthy())
  const frame = root.querySelector('iframe')!
  const token = /const token = "([^"]+)"/.exec(frame.srcdoc)?.[1]
  window.dispatchEvent(new MessageEvent('message', {
    source: frame.contentWindow, data: { type: 'sb-html-render-height', token, height: 980 },
  }))
  await nextTick()
  expect(viewport().style.height).toBe('980px')
  visible.value = false
  await nextTick()
  visible.value = true
  await nextTick()
  expect(fetch).toHaveBeenCalledTimes(1)
  expect(viewport().style.height).toBe('980px')
  expect(viewport().classList.contains('live')).toBe(false)
  expect(root.querySelector('[role="status"]')).toBeTruthy()
})

it('identifies failed HTML renders without exposing unavailable controls', async () => {
  vi.spyOn(sessionAPI, 'getHtmlRender').mockRejectedValue(new Error('missing'))
  const render = { id: 'unavailable', title: 'Weekly costs', height: 240 }
  const root = mount({ render: () => h(HtmlRenderCard, { sessionId: 'chat', render }) })
  await vi.waitFor(() => expect(root.querySelector('[role="status"]')?.textContent).toContain('Could not load Weekly costs'))
  expect(root.querySelector('iframe, button')).toBeNull()
})

it('hides unavailable inferred images and keeps the fallback for explicit file references', async () => {
  const inferred = mount({ render: () => h(MessageImagePreviews, {
    images: getAssistantMessageImages(['./out/missing.png'], 'session'),
  }) })
  const explicit = mount({ render: () => h(MessageImagePreviews, {
    images: getUserMessageImages('@./out/missing.png', 'session'),
  }) })
  inferred.querySelector('img')!.dispatchEvent(new Event('error'))
  explicit.querySelector('img')!.dispatchEvent(new Event('error'))
  await nextTick()
  expect(inferred.querySelector('.message-image-grid')).toBeNull()
  expect(explicit.querySelector('[role="status"]')?.textContent).toContain('Image unavailable: missing.png')
})

it('restores desktop widths after a narrow startup and saves only explicit changes', async () => {
  const setPanelWidth = vi.fn(async () => {})
  vi.stubGlobal('slimebotDesktop', { getPanelWidth: async () => 320, setPanelWidth })
  mounted.add(() => vi.unstubAllGlobals())
  let max = 260
  let panel!: ReturnType<typeof useResizablePanel>
  mount({ setup() {
    panel = useResizablePanel({ storageKey: 'slimebot:rail-width', defaultWidth: 206, minWidth: 180,
      maxWidth: () => max, edge: 'left' })
    return () => h('div')
  } })
  await nextTick()
  expect(panel.width.value).toBe(260)
  max = 360
  window.dispatchEvent(new Event('resize'))
  expect(panel.width.value).toBe(320)
  expect(setPanelWidth).not.toHaveBeenCalled()
  panel.startResize(new PointerEvent('pointerdown', { clientX: 400 }))
  window.dispatchEvent(new PointerEvent('pointermove', { clientX: 430 }))
  window.dispatchEvent(new PointerEvent('pointerup'))
  expect(setPanelWidth).toHaveBeenCalledWith('slimebot:rail-width', 290)
  panel.resetWidth()
  expect(setPanelWidth).toHaveBeenLastCalledWith('slimebot:rail-width', null)
})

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

it('lets a user save required credentials without filling optional fields', async () => {
  const request = parseSecretRequest({
    label: 'Login', reason: 'Connect',
    fields: [{ name: 'user', label: 'User', sensitive: false }, { name: 'pin', label: 'PIN', required: false }],
  })!
  const submitted: SecretValues[] = []
  mount({ render: () => h(SecretRequestDrawer, {
    request, toolCallId: 'login',
    submit: (_id: string, values: SecretValues | null) => { if (values) submitted.push({ ...values }); return true },
  }) })
  await nextTick()
  const form = document.querySelector<HTMLFormElement>('.secret-form')!
  const user = form.querySelector<HTMLInputElement>('[name="user"]')!
  const pin = form.querySelector<HTMLInputElement>('[name="pin"]')!
  const save = form.querySelector<HTMLButtonElement>('[type="submit"]')!
  expect(user.required).toBe(true)
  expect(pin.required).toBe(false)
  expect(pin.type).toBe('password')
  expect(save.disabled).toBe(true)
  user.value = 'demo'
  user.dispatchEvent(new Event('input'))
  await nextTick()
  expect(save.disabled).toBe(false)
  save.click()
  expect(submitted).toEqual([{ user: 'demo' }])
  expect(user.value).toBe('')
})

it('keeps the command approval toggle label aligned beside its icon in both states', async () => {
  const item: ToolCallItem = {
    toolCallId: 'pending', toolName: 'exec', command: 'run', params: { command: 'git status' },
    requiresApproval: true, status: 'pending',
  }
  const root = mount({ render: () => h(PendingApprovalDock, { approvals: [{ item }] }) })
  const toggle = root.querySelector<HTMLButtonElement>('.approval-detail-toggle')!
  expect(toggle.getAttribute('aria-expanded')).toBe('false')
  expect(toggle.querySelector('.control-label')?.textContent).toBe(i18n.global.t('approvalDockMore'))
  toggle.click()
  await nextTick()
  expect(toggle.getAttribute('aria-expanded')).toBe('true')
  expect(toggle.querySelector('.control-label')?.textContent).toBe(i18n.global.t('approvalDockLess'))
  expect(root.querySelector('.approval-args')?.textContent).toContain('git status')
})

it('shows web citations only after the final assistant reply finishes', async () => {
  const streaming = ref(true)
  const failed = ref(false)
  const timeline = ref<ReplyTimelineEntry[]>([
    { id: 'ws-start', kind: 'tool_start', toolCallId: 'ws-1', toolName: 'web_search', command: 'search' },
    { id: 'ws-res', kind: 'tool_result', toolCallId: 'ws-1', toolName: 'web_search', command: 'search', status: 'completed' },
  ])
  const item = reactive<MessageItem>({
    id: 'msg-cite', sessionId: 'session', role: 'assistant',
    content: '', createdAt: '2026-12-28T12:00:00Z',
  })
  const searchTool: ToolCallItem = {
    toolCallId: 'ws-1', toolName: 'web_search', command: 'search', status: 'completed',
    output: JSON.stringify({
      results: [{ title: 'SlimeBot Docs', url: 'https://example.com/docs', content: 'Guide' }],
    }),
  }
  vi.mocked(useChatStore).mockReturnValue({
    replyBatches: [{ id: 'batch-1', assistantMessageId: 'msg-cite', toolCalls: [searchTool] }],
  } as unknown as ReturnType<typeof useChatStore>)
  const root = mount({
    setup() {
      provideChatContext({
        waiting: computed(() => streaming.value), isMessagePlatformSession: computed(() => false),
        forkingSession: computed(() => false), isStreamingMessage: () => streaming.value,
        isReplyToolCollapsed: () => false, getReplyTimeline: () => timeline.value,
        getReplyToolItem: (_msgId: string, id: string) => id === 'ws-1' ? searchTool : undefined,
        getSubagentChildTools: () => [], isEmptyPlaceholder: () => false,
        getReplyElapsedMs: () => undefined, isAssistantErrorMessage: () => failed.value,
      } as unknown as ChatMessageContext)
      return () => h(AssistantMessageBody, { item })
    },
  })
  expect(root.querySelector('.web-citations')).toBeNull()

  timeline.value = [...timeline.value, { id: 'final', kind: 'text', content: 'Final answer.' }]
  item.content = 'Final answer.'
  await nextTick()
  expect(root.querySelector('.web-citations')).toBeNull()

  streaming.value = false
  await nextTick()
  expect(root.querySelector('.web-citations')).not.toBeNull()
  expect(root.querySelectorAll('.web-citations a')).toHaveLength(1)

  // A failed turn can retain progress text after the last search.
  failed.value = true
  await nextTick()
  expect(root.querySelector('.web-citations')).toBeNull()

  // History can carry the error notice without the live error flag.
  failed.value = false
  timeline.value = [
    ...timeline.value.slice(0, 2),
    { id: 'progress', kind: 'text', content: 'Checking the results.' },
    { id: 'failure', kind: 'notice', tone: 'error', content: 'Request failed.' },
  ]
  item.content = 'Checking the results.'
  await nextTick()
  expect(root.textContent).toContain('Checking the results.')
  expect(root.querySelector('.assistant-error-card')?.textContent).toContain('Request failed.')
  expect(root.querySelector('.web-citations')).toBeNull()

  timeline.value = timeline.value.slice(0, 2)
  item.content = ''
  await nextTick()
  expect(root.querySelector('.web-citations')).toBeNull()

  // Intermediate process prose before web_search stays folded in activity and
  // must not trigger web citations when no final answer follows.
  timeline.value = [
    { id: 'intro', kind: 'text', content: 'Let me search for that.' },
    { id: 'ws-start', kind: 'tool_start', toolCallId: 'ws-1', toolName: 'web_search', command: 'search' },
    { id: 'ws-res', kind: 'tool_result', toolCallId: 'ws-1', toolName: 'web_search', command: 'search', status: 'completed' },
  ]
  item.content = 'Let me search for that.'
  await nextTick()
  expect(root.querySelector('.web-citations')).toBeNull()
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

it.each([true, false])('folds reply activity in order and handles end collapse when following latest is %s', async following => {
  vi.stubGlobal('CSS', { supports: () => true })
  const matchMedia = vi.fn(() => ({ matches: true }))
  vi.stubGlobal('matchMedia', matchMedia)
  mounted.add(() => vi.unstubAllGlobals())
  const collapsed = ref(true)
  const searchActive = ref(false)
  const settleToolExpansion = vi.fn()
  const jumpToElement = vi.fn()
  const item: MessageItem = {
    id: 'reply', sessionId: 'session', role: 'assistant', content: 'Answer', createdAt: '2026-12-14T12:34:00Z',
  }
  const tools = new Map<string, ToolCallItem>()
  const timeline: ReplyTimelineEntry[] = []
  for (let index = 0; index < 24; index++) {
    const toolCallId = `tool-${index}`
    tools.set(toolCallId, { toolCallId, toolName: 'exec', command: 'run', params: {}, requiresApproval: false, status: 'completed' })
    timeline.push(
      { id: `thought-${index}`, kind: 'thinking', content: 'Thought', done: true },
      { id: toolCallId, kind: 'tool_start', toolCallId },
      { id: `progress-${index}`, kind: 'text', content: `Progress ${index}` },
    )
  }
  tools.set('pending', { toolCallId: 'pending', toolName: 'exec', command: 'run', params: {}, requiresApproval: true, status: 'pending' })
  timeline.push(
    { id: 'notice', kind: 'notice', content: 'Pinned notice' },
    { id: 'pending', kind: 'tool_start', toolCallId: 'pending' },
    { id: 'after-approval', kind: 'text', content: 'More progress' },
    { id: 'last-thought', kind: 'thinking', content: 'Last thought', done: true },
    { id: 'answer', kind: 'text', content: 'Answer' },
  )
  vi.mocked(useChatStore).mockReturnValue({ replyBatches: [] } as unknown as ReturnType<typeof useChatStore>)

  const root = mount({
    setup() {
      provideChatContext({
        waiting: ref(false), isStreamingMessage: () => false, isEmptyPlaceholder: () => false,
        isReplyToolCollapsed: () => collapsed.value, toggleReplyCollapsed: () => { collapsed.value = !collapsed.value },
        getReplyTimeline: () => timeline, getReplyToolItem: (_id: string, toolId: string) => tools.get(toolId),
        getSubagentChildTools: () => [], getReplyElapsedMs: () => undefined, settleToolExpansion, jumpToElement,
        isFollowingLatest: () => following,
      } as unknown as ChatMessageContext)
      return () => h(AssistantMessageBody, { item, searchActive: searchActive.value })
    },
  })
  const toggle = root.querySelector<HTMLButtonElement>('.reply-collapse-bar')!
  const ids = toggle.getAttribute('aria-controls')!.split(' ')
  expect(ids).toHaveLength(2)
  const [first, last] = ids.map(id => document.getElementById(id)!)
  const notice = root.querySelector('.assistant-context-notice')!
  const approval = root.querySelector('[data-pending-tool-call-id="pending"]')!
  expect(notice.textContent).toBe('Pinned notice')
  expect(approval).not.toBeNull()
  expect(first.hasAttribute('inert')).toBe(true)
  expect(root.querySelectorAll('.assistant-process-text')).toHaveLength(0)

  toggle.click()
  await nextTick()
  expect(matchMedia).toHaveBeenCalledWith('(prefers-reduced-motion: reduce)')
  expect(toggle.getAttribute('aria-expanded')).toBe('true')
  expect(first.hasAttribute('inert')).toBe(false)
  expect(first.querySelectorAll('.assistant-reply-segment')).toHaveLength(48)
  const firstSegment = first.querySelector('.assistant-reply-segment')
  expect(last.querySelectorAll('.thinking-block')).toHaveLength(1)
  expect(first.nextElementSibling?.contains(notice)).toBe(true)
  expect(last.previousElementSibling?.contains(approval)).toBe(true)
  expect(settleToolExpansion).toHaveBeenCalledTimes(1)

  const toolSummary = first.querySelector<HTMLButtonElement>('.reply-tool-segment-summary')!
  toolSummary.click()
  await nextTick()
  expect(toolSummary.getAttribute('aria-expanded')).toBe('true')
  expect(settleToolExpansion).toHaveBeenCalledTimes(2)
  first.querySelector<HTMLButtonElement>('.reply-tool-collapse')!.click()
  await nextTick()
  expect(document.activeElement).toBe(toolSummary)
  if (following) expect(jumpToElement).not.toHaveBeenCalled()
  else expect(jumpToElement).toHaveBeenCalledWith(toolSummary)
  expect(toolSummary.getAttribute('aria-expanded')).toBe('false')

  toggle.click()
  await nextTick()
  expect(first.hasAttribute('inert')).toBe(true)
  expect(first.querySelector('.assistant-reply-segment')).toBe(firstSegment)
  expect(first.querySelector<HTMLElement>('.chat-collapse-clip')?.style.display).toBe('none')
  expect(notice.isConnected && approval.isConnected).toBe(true)
  expect(root.textContent).toContain('Answer')
  expect(settleToolExpansion).toHaveBeenCalledTimes(3)

  searchActive.value = true
  await nextTick()
  expect(toggle.disabled).toBe(true)
  expect(first.querySelectorAll('.assistant-process-text')).toHaveLength(24)
  expect(settleToolExpansion).toHaveBeenCalledTimes(3)
})

it('mounts collapse contents before starting the first animation and reuses the same nodes on reopening', async () => {
  vi.useFakeTimers()
  vi.stubGlobal('CSS', { supports: () => true })
  vi.stubGlobal('matchMedia', () => ({ matches: false }))
  mounted.add(() => vi.unstubAllGlobals())
  const open = ref(false)
  const settled = vi.fn()
  const root = mount({ setup: () => () => h(ChatCollapse, { open: open.value, onSettled: settled }, () =>
    h('button', { type: 'button' }, 'Retained detail')) })
  const collapse = root.querySelector('.chat-collapse')!
  expect(collapse.querySelector('button')).toBeNull()

  open.value = true
  await nextTick()
  await nextTick()
  const button = getButton(collapse, 'Retained detail')!
  const clip = collapse.querySelector<HTMLElement>('.chat-collapse-clip')!
  expect(button).toBeDefined()
  expect(clip.style.display).toBe('none')
  expect(collapse.hasAttribute('inert')).toBe(true)
  expect(settled).not.toHaveBeenCalled()
  vi.advanceTimersToNextFrame()
  await nextTick()
  expect(clip.style.display).toBe('none')
  vi.advanceTimersToNextFrame()
  await nextTick()
  expect(clip.style.display).toBe('')
  expect(clip.classList.contains('chat-collapse-enter-active')).toBe(true)
  expect(collapse.hasAttribute('inert')).toBe(false)
  await vi.runAllTimersAsync()
  expect(settled).toHaveBeenCalledTimes(1)

  open.value = false
  await nextTick()
  expect(collapse.hasAttribute('inert')).toBe(true)
  await vi.runAllTimersAsync()
  expect(clip.style.display).toBe('none')
  expect(collapse.querySelector('button')).toBe(button)
  expect(settled).toHaveBeenCalledTimes(2)

  open.value = true
  await nextTick()
  expect(clip.style.display).toBe('')
  expect(collapse.querySelector('button')).toBe(button)
  await vi.runAllTimersAsync()
  expect(settled).toHaveBeenCalledTimes(3)
})

it('renders the context meter as concentric SVG circles and updates the arc and tone', async () => {
  const usedPercent = ref(0)
  const root = mount({ setup: () => () => h(ContextUsagePopover, {
    modelLabel: 'Test model',
    usage: { sessionId: 'session', modelConfigId: 'model', usedTokens: usedPercent.value, totalTokens: 100,
      usedPercent: usedPercent.value, availablePercent: 100 - usedPercent.value, isCompacted: false },
  }) })
  const indicator = root.querySelector('svg.context-usage-indicator')!
  const [track, arc] = indicator.querySelectorAll('circle')
  expect(indicator.getAttribute('viewBox')).toBe('0 0 16 16')
  expect(indicator.getAttribute('stroke-width')).toBe('2.2')
  for (const attr of ['cx', 'cy', 'r']) expect(track!.getAttribute(attr)).toBe(arc!.getAttribute(attr))
  expect(arc!.getAttribute('pathLength')).toBe('100')
  expect(arc!.getAttribute('stroke-dashoffset')).toBe('100')
  expect(indicator.classList.contains('context-usage-indicator--normal')).toBe(true)

  usedPercent.value = 75
  await nextTick()
  expect(arc!.getAttribute('stroke-dashoffset')).toBe('25')
  expect(indicator.classList.contains('context-usage-indicator--warning')).toBe(true)
  usedPercent.value = 102
  await nextTick()
  expect(arc!.getAttribute('stroke-dashoffset')).toBe('0')
  expect(indicator.classList.contains('context-usage-indicator--danger')).toBe(true)
})

it('hides the edit action on covered messages and reuses the typing row when streaming starts', async () => {
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  })
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  mounted.add(() => vi.unstubAllGlobals())
  const sessionId = 'chat'
  const user: MessageItem = { id: 'user', sessionId, role: 'user', content: 'Question', seq: 1, createdAt: '' }
  const assistant: MessageItem = { id: 'reply', sessionId, role: 'assistant', content: '', createdAt: '' }
  const messages = ref<MessageItem[]>([])
  const pending = ref<MessageItem | null>(null)
  const waiting = ref(false)
  const compactedUntilSeq = ref(0)
  const isStreamingMessage = (id: string) => !pending.value && id === assistant.id && waiting.value
  vi.mocked(useChatStore).mockReturnValue({
    currentSessionId: sessionId, replyBatches: [], learnedSkills: [], contextCompactionActivities: [], isStreamingMessage,
    get pendingAssistantMessage() { return pending.value },
  } as unknown as ReturnType<typeof useChatStore>)
  const root = mount({ setup() {
    provideChatContext({
      waiting, isStreamingMessage, isFailedUserMessage: () => false, isAssistantErrorMessage: () => false,
      isEmptyPlaceholder: isStreamingMessage, isReplyToolCollapsed: () => false,
      getReplyTimeline: () => [], getReplyElapsedMs: () => undefined,
      canEditUserMessage: (message: MessageItem) => canEditUserMessage(message, {
        sessionId, waiting: waiting.value, compactedUntilSeq: compactedUntilSeq.value, failedUserMessageIds: new Set(),
      }),
    } as unknown as ChatMessageContext)
    return () => h(ChatMessageList, {
      messages: messages.value, showScrollToBottom: false, setMessagesRef: () => {},
    })
  } })

  messages.value = [user]
  pending.value = assistant
  waiting.value = true
  await nextTick()
  expect(root.querySelector('[data-message-id="user"]')?.textContent).toContain('Question')
  const typingRow = root.querySelector('[data-message-id="reply"]')!
  const dots = typingRow.querySelector('.assistant-typing-placeholder')
  expect(dots).not.toBeNull()

  messages.value = [user, assistant]
  pending.value = null
  await nextTick()
  expect(root.querySelectorAll('.assistant-typing-placeholder')).toHaveLength(1)
  expect(root.querySelector('.assistant-typing-placeholder')).toBe(dots)

  waiting.value = false
  await nextTick()
  expect(root.querySelector('.assistant-typing-placeholder')).toBeNull()
  expect(getButton(root, 'Edit message')).toBeDefined()
  compactedUntilSeq.value = 1
  await nextTick()
  expect(getButton(root, 'Edit message')).toBeUndefined()
  expect(getButton(root, 'Copy message')).toBeDefined()
  messages.value.push({ ...user, id: 'recent', seq: 3 })
  await nextTick()
  expect(getButton(root.querySelector('[data-message-id="recent"]')!, 'Edit message')).toBeDefined()
  expect(getButton(root.querySelector('[data-message-id="user"]')!, 'Edit message')).toBeUndefined()
})

async function mountComposer(value = 'first second', options: { isStreaming?: boolean; workingDirectory?: string } = {}) {
  const model = ref(value)
  const isStreaming = ref(options.isStreaming ?? false)
  const waitingInteraction = ref(false)
  const pendingFiles = ref<File[]>([])
  const sessionId = ref('chat')
  const replyReference = ref<ComposerReplyReference | null>(null)
  const composer = ref<InstanceType<typeof ChatComposer> | null>(null)
  const root = mount({
    render: () => h(ChatComposer, {
      ref: composer, modelValue: model.value, replyReference: replyReference.value, sessionId: sessionId.value,
      'onUpdate:modelValue': text => { model.value = text }, onClearReplyReference: () => { replyReference.value = null },
      onFilesChange: files => { pendingFiles.value = files },
      selectedModelId: 'model', selectedThinkingLevel: 'off', selectedSubagentModelId: '',
      modelSelectOptions: [], thinkingSelectOptions: [], subagentModelSelectOptions: [], modelOptionsCount: 0,
      sendDisabled: false, sendBlocked: false, stopDisabled: true, isStreaming: isStreaming.value,
      waitingInteraction: waitingInteraction.value,
      pendingFiles: pendingFiles.value, placeholder: 'Write a message', planMode: false, approvalMode: 'standard',
      workingDirectory: options.workingDirectory ?? '', workspaceEditable: false, stopBackgroundTask: async () => false,
      stopBackgroundTasks: () => false,
    }),
  })
  await nextTick()
  await nextTick()
  return { root, model, sessionId, replyReference, composer, pendingFiles, isStreaming, waitingInteraction, editor: root.querySelector<HTMLElement>('[contenteditable]')! }
}

it('prioritizes pending interactions and removes the activity border without remounting the editor', async () => {
  const { root, editor, isStreaming, waitingInteraction } = await mountComposer()
  const shell = root.querySelector<HTMLElement>('.composer-shell')!
  expect(shell.dataset.activity).toBeUndefined()
  for (const [streaming, waiting, expected] of [
    [true, false, 'streaming'], [true, true, 'waiting'], [false, true, 'waiting'],
    [true, false, 'streaming'], [false, false, undefined],
  ] as const) {
    isStreaming.value = streaming
    waitingInteraction.value = waiting
    await nextTick()
    expect(shell.dataset.activity).toBe(expected)
    expect(shell.querySelector('[contenteditable]')).toBe(editor)
  }
})

it('retains the glow for fade-out and cancels cleanup when streaming restarts', async () => {
  const { root, isStreaming } = await mountComposer('', { isStreaming: true })
  const shell = root.querySelector<HTMLElement>('.composer-shell')!
  vi.useFakeTimers()
  isStreaming.value = false
  await nextTick()
  expect(shell.dataset.glow).toBe('streaming')
  isStreaming.value = true
  await nextTick()
  await vi.advanceTimersByTimeAsync(250)
  expect(shell.dataset.glow).toBe('streaming')
  isStreaming.value = false
  await nextTick()
  await vi.advanceTimersByTimeAsync(250)
  expect(shell.dataset.glow).toBeUndefined()
})

it('accepts dropped assets, path references, pasted files and picked files while streaming', async () => {
  const image = new File(['image'], 'drop.png', { type: 'image/png' })
  const workspaceFile = new File(['notes'], 'notes final.md')
  const externalFile = new File(['PDF'], 'manual.pdf')
  const paths = new Map([[image, '/workspace/drop.png'], [workspaceFile, '/workspace/docs/notes final.md'], [externalFile, '/outside/manual.pdf']])
  vi.stubGlobal('slimebotDesktop', { getPathForFile: (file: File) => paths.get(file) ?? '' })
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  })
  mounted.add(() => vi.unstubAllGlobals())
  const { root, model, composer, pendingFiles, isStreaming, editor } = await mountComposer('', { isStreaming: true, workingDirectory: '/workspace' })
  const dropped = [image, workspaceFile, externalFile]
  composer.value!.addDroppedFiles({ files: { length: dropped.length, item: (index: number) => dropped[index] } } as DataTransfer)
  await nextTick()

  expect(pendingFiles.value).toEqual([image])
  expect(model.value).toContain('@"docs/notes final.md" @/outside/manual.pdf')
  expect(root.textContent).toContain('You can send these attachments after the current response finishes')

  const pasted = new File(['paste'], 'paste.png', { type: 'image/png' })
  const pasteEvent = new Event('paste', { bubbles: true, cancelable: true })
  Object.defineProperty(pasteEvent, 'clipboardData', { value: { files: [pasted], getData: () => '' } })
  editor.dispatchEvent(pasteEvent)
  await nextTick()
  expect(pasteEvent.defaultPrevented).toBe(true)

  const input = root.querySelector<HTMLInputElement>('input[type="file"]')!
  const picker = vi.spyOn(input, 'click').mockImplementation(() => {})
  root.querySelector<HTMLButtonElement>('.attach-btn')!.click()
  expect(picker).toHaveBeenCalledOnce()
  const picked = new File(['picked'], 'picked.png', { type: 'image/png' })
  Object.defineProperty(input, 'files', { value: [picked] })
  input.dispatchEvent(new Event('change'))
  await nextTick()
  expect(pendingFiles.value).toEqual([image, pasted, picked])

  isStreaming.value = false
  await nextTick()
  expect(pendingFiles.value).toEqual([image, pasted, picked])
  expect(root.textContent).not.toContain('You can send these attachments after the current response finishes')
})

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
  expect(banner.nextElementSibling?.querySelector(':scope > .input-container')).toBe(root.querySelector('.input-container'))
  composer.value!.focusInput()
  expect(document.activeElement).toBe(editor)
  replyReference.value = { ...replyReference.value, kind: 'quote' }
  await nextTick()
  expect(banner.textContent).toContain('Quoting')
  getButton(banner, 'Remove reference')!.click()
  await nextTick()
  expect(root.querySelector('.composer-reply-reference')).toBeNull()
})

it('opens and collapses the same voice capsule with twelve integer-height waveform bars', async () => {
  const { root } = await mountComposer()
  const trigger = root.querySelector<HTMLButtonElement>('.composer-voice-trigger')!
  const capsule = root.querySelector<HTMLElement>('.composer-voice-expand')!
  expect(capsule.hasAttribute('inert')).toBe(true)
  trigger.click()
  await nextTick()
  expect(capsule.parentElement?.classList.contains('composer-voice-pill')).toBe(true)
  expect(capsule.hasAttribute('inert')).toBe(false)
  const bars = capsule.querySelectorAll<HTMLElement>('.composer-voice-wave > span')
  expect(bars).toHaveLength(12)
  expect(bars[0]?.style.height).toBe('3px')
  voiceLevels.value[0] = 0.56
  await nextTick()
  expect(bars[0]?.style.height).toBe('9px')
  expect(bars[0]?.style.opacity).toBe('0.71')

  capsule.querySelector<HTMLButtonElement>('.composer-voice-cancel')!.click()
  await nextTick()
  expect(capsule.hasAttribute('inert')).toBe(true)
  trigger.click()
  await nextTick()
  expect(root.querySelector('.composer-voice-expand')).toBe(capsule)
  expect(capsule.hasAttribute('inert')).toBe(false)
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
        canEditUserMessage: () => false, isFailedUserMessage: () => false,
        isStreamingMessage: () => false, isReplyToolCollapsed: () => false, isEmptyPlaceholder: () => false,
        getReplyTimeline: () => [{ id: 'answer', kind: 'text', content: 'A prior reply' }],
        getReplyElapsedMs: () => undefined,
      } as unknown as ChatMessageContext)
      return () => h(ChatMessageList, {
        messages, showScrollToBottom: false, setMessagesRef: () => {},
      })
    },
  })
  const assistant = root.querySelector<HTMLElement>('.bubble-markdown p')!
  const user = root.querySelector<HTMLElement>('.user-message-content span')!

  let menu = await openMenu(assistant)
  expect(getButton(menu, 'Copy')!.disabled).toBe(true)
  getButton(menu, 'Select all')!.click()
  expect(document.getSelection()?.toString().trim()).toBe('A prior reply')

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

  const input = document.createElement('input')
  user.append(input)
  const event = new MouseEvent('contextmenu', { bubbles: true, cancelable: true })
  input.dispatchEvent(event)
  expect(event.defaultPrevented).toBe(false)
  expect(document.querySelector('.app-context-menu')).toBeNull()
})

const steeringChange = { messageId: 'guidance', submissionId: 'input', turnId: 'turn', content: 'Run the tests.' }

function mountSteeringSession() {
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  })
  mounted.add(() => vi.unstubAllGlobals())
  let nextId = 0
  const state = ref(createEmptyChatRuntimeState())
  const reduce = (event: ChatRuntimeEvent) => {
    state.value = reduceChatRuntimeEvent(state.value, event, {
      createId: () => `runtime-${++nextId}`, now: () => 0,
      formatAssistantError: error => error, stoppedPlaceholder: () => 'Stopped.',
    })
  }
  const currentBatch = () => state.value.replyBatches.find(batch => batch.id === state.value.currentBatchId)
  const isStreamingMessage = (id: string) => currentBatch()?.assistantMessageId === id
  vi.mocked(useChatStore).mockReturnValue({
    currentSessionId: 'chat', learnedSkills: [], contextCompactionActivities: [], isStreamingMessage,
    get activeTurnId() { return state.value.activeTurnId },
    get messages() { return state.value.messages },
    get replyBatches() { return state.value.replyBatches },
  } as unknown as ReturnType<typeof useChatStore>)
  const root = mount({
    setup() {
      provideChatContext({
        waiting: computed(() => state.value.waiting),
        canEditUserMessage: () => false, isFailedUserMessage: () => false,
        isStreamingMessage, isReplyToolCollapsed: () => false, isEmptyPlaceholder: () => false,
        isAssistantErrorMessage: () => false, getReplyElapsedMs: () => undefined,
        getReplyTimeline: (id: string) => state.value.replyBatches.find(batch => batch.assistantMessageId === id)?.timeline ?? [],
      } as unknown as ChatMessageContext)
      return () => h(ChatMessageList, {
        messages: state.value.messages, showScrollToBottom: false, setMessagesRef: () => {},
      })
    },
  })
  reduce({ type: 'start', sessionId: 'chat', meta: { turnId: steeringChange.turnId } })
  reduce({ type: 'chunk', chunk: 'Working on it.' })
  return {
    root, reduce,
    status: () => root.querySelector('[data-message-id="guidance"] [role="status"]'),
    accept: () => reduce({ type: 'steering', sessionId: 'chat', data: steeringChange }),
  }
}

it('shows pending guidance after acceptance and moves it into the reply without the status when applied', async () => {
  const { root, reduce, status, accept } = mountSteeringSession()
  expect(status()).toBeNull()
  accept()
  await nextTick()
  expect(status()?.textContent?.trim()).toBe('Waiting for AI to receive')
  i18n.global.locale.value = 'zh-CN'
  await nextTick()
  expect(status()?.textContent?.trim()).toBe('等待接收')
  expect(root.querySelector('.assistant-reply-timeline [data-message-id="guidance"]')).toBeNull()

  reduce({ type: 'steering_applied', sessionId: 'chat', data: steeringChange })
  await nextTick()
  expect(status()).toBeNull()
  expect(root.querySelector('.assistant-reply-timeline [data-message-id="guidance"]')?.textContent).toContain(steeringChange.content)
  expect(root.querySelectorAll('[data-message-id="guidance"]')).toHaveLength(1)
})

it.each<[string, ChatRuntimeEvent]>([
  ['completion', { type: 'done', sessionId: 'chat', answer: 'Finished.' }],
  ['interruption', { type: 'done', sessionId: 'chat', meta: { isInterrupted: true } }],
  ['failure', { type: 'error', sessionId: 'chat', error: 'Request failed.' }],
  ['disconnect', { type: 'connection_closed' }],
])('removes the pending guidance status on %s', async (_label, event) => {
  const { root, reduce, status, accept } = mountSteeringSession()
  accept()
  await nextTick()
  expect(status()).not.toBeNull()
  reduce(event)
  await nextTick()
  expect(status()).toBeNull()
  expect(root.querySelector('[data-message-id="guidance"]')?.textContent).toContain(steeringChange.content)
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

it('hides approval checkmark and collapses approval picker on outside click', async () => {
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  })
  const trigger = document.createElement('button')
  document.body.appendChild(trigger)
  try {
    const onClose = vi.fn()
    const onApprovalModeChange = vi.fn()
    mount({
      setup: () => () => h(ComposerModelMenu, {
        id: 'composer-model-test',
        open: true,
        trigger,
        modelSelectOptions: [{ value: 'm1', label: 'Model One', group: 'OpenAI' }],
        selectedModelId: 'm1',
        currentModelLabel: 'Model One',
        thinkingSelectOptions: [{ value: 'off', label: 'Off' }],
        selectedThinkingLevel: 'off',
        currentThinkingLabel: 'Off',
        subagentModelSelectOptions: [],
        selectedSubagentModelId: '',
        planMode: false,
        approvalMode: 'standard',
        onClose,
        onApprovalModeChange,
      }),
    })
    await nextTick()

    const menu = document.getElementById('composer-model-test')!
    expect(menu).not.toBeNull()
    const approvalTrigger = menu.querySelector<HTMLButtonElement>('.approval-trigger')!
    approvalTrigger.click()
    await nextTick()

    const approvalPicker = document.getElementById('composer-model-test-approval')!
    expect(approvalPicker).not.toBeNull()
    expect(approvalTrigger.getAttribute('aria-expanded')).toBe('true')
    expect(approvalPicker.querySelector('.option-check')).toBeNull()

    const searchInput = menu.querySelector<HTMLInputElement>('.model-search input')!
    searchInput.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await nextTick()
    expect(approvalTrigger.getAttribute('aria-expanded')).toBe('false')
    expect(onClose).not.toHaveBeenCalled()

    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await nextTick()
    expect(onClose).toHaveBeenCalledOnce()
  } finally {
    trigger.remove()
    vi.unstubAllGlobals()
  }
})
