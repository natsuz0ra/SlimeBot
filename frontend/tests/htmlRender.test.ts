import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import type { ToolCallItem, SessionHistoryPayload } from '../src/api/chat'
import {
  HTML_RENDER_SANDBOX, clampHtmlRenderHeight, collectHtmlRenders, htmlRenderThemeCSS, readHtmlRenderHeight,
  loadHtmlRenderSource, prefetchHistoryHtml, readHtmlRenderMetadata, rememberHtmlRenderHeight, rememberedHtmlRenderHeight, wrapHtmlRender,
} from '../src/utils/htmlRender'
import { getReplyRows, splitReplyActivity } from '../src/utils/replyActivity'

const sessionId = 'a1f5cab2-e4a7-4123-8118-7615fce01891'
const id = '37c54d6e-4fcb-4caa-a862-822c199fb981'
const render = { id, sessionId, title: 'Chart', height: 360 }
const metadata = { htmlRender: render }
const tool: ToolCallItem = {
  toolCallId: 'call', toolName: 'html_render', command: 'render', status: 'completed',
  requiresApproval: false, params: { title: 'Chart' }, metadata,
}

test('validates session ownership and accepts only unique completed HTML render results', () => {
  assert.deepEqual(readHtmlRenderMetadata(metadata, sessionId), render)
  for (const value of [undefined, { htmlRender: [] }, { htmlRender: { ...render, id: '../chart' } },
    { htmlRender: { ...render, title: '  ' } }, { htmlRender: { ...render, height: '360' } },
    { htmlRender: { ...render, height: Infinity } }]) {
    assert.equal(readHtmlRenderMetadata(value, sessionId), undefined)
  }
  assert.equal(readHtmlRenderMetadata(metadata, id), undefined)
  const renders = collectHtmlRenders([
    { ...tool, status: 'executing' }, { ...tool, toolName: 'other' }, tool, { ...tool, toolCallId: 'duplicate' },
  ], sessionId)
  assert.deepEqual([...renders], [[tool.toolCallId, render]])
})

test('renders at the result position and keeps the visual visible when reply activity collapses', () => {
  const renders = collectHtmlRenders([tool], sessionId)
  const timeline = [
    { kind: 'tool_start', id: 'start', toolCallId: tool.toolCallId },
    { kind: 'tool_result', id: 'end', toolCallId: tool.toolCallId },
    { kind: 'text', id: 'answer', content: 'Here it is.' },
  ] as const
  const sections = splitReplyActivity([...timeline], renders)
  const rows = getReplyRows(sections, {
    isExpanded: false,
    toolSegments: new Map([['tool-segment:call', { items: [tool], needsApproval: false }]]),
    tools: [tool],
  })
  assert.deepEqual(rows.map(row => [row.id, row.visible]), [
    ['tool-segment:call', false], ['html-render:' + id, true], ['answer', true],
  ])
  assert.equal(splitReplyActivity([], renders).output[0]?.id, 'html-render:' + id)
})

test('both viewport sizes use only the allow-scripts sandbox and srcdoc', () => {
  const card = readFileSync(new URL('../src/components/chat/HtmlRenderCard.vue', import.meta.url), 'utf8')
  const frames = [...card.matchAll(/<iframe\b[^>]+>/g)]
  assert.equal(HTML_RENDER_SANDBOX, 'allow-scripts')
  assert.equal(frames.length, 2)
  for (const [frame] of frames) {
    assert.match(frame, /:sandbox="HTML_RENDER_SANDBOX"/)
    assert.match(frame, /:srcdoc="(?:inline|expanded)Document"/)
    assert.doesNotMatch(frame, /\bsrc=|allow-popups|allow-same-origin|allow-forms|allow-top-navigation/)
  }
  assert.match(card, /event\.source === inlineFrame\.value\?\.contentWindow/)
  assert.match(card, /event\.source === expandedFrame\.value\?\.contentWindow/)
})

test('height messages must match the frame token and are bounded and cached', () => {
  assert.equal(clampHtmlRenderHeight(20), 80)
  assert.equal(clampHtmlRenderHeight(801.2), 802)
  assert.equal(clampHtmlRenderHeight(2400), 2000)
  assert.equal(clampHtmlRenderHeight(Infinity), 360)
  assert.equal(clampHtmlRenderHeight(30000, true), 20000)
  const message = { type: 'sb-html-render-height', token: 'secret', height: 2400 }
  assert.equal(readHtmlRenderHeight(message, 'secret'), 2000)
  assert.equal(readHtmlRenderHeight(message, 'secret', true), 2400)
  assert.equal(readHtmlRenderHeight(message, 'other'), undefined)
  assert.equal(readHtmlRenderHeight({ ...message, height: NaN }, 'secret'), undefined)
  assert.equal(rememberedHtmlRenderHeight(render), 360)
  rememberHtmlRenderHeight(render.id, 800)
  assert.equal(rememberedHtmlRenderHeight(render), 800)
})

test('Electron keeps renderer credentials in the top frame and blocks subframe network requests', () => {
  const main = readFileSync(new URL('../../desktop/main.cjs', import.meta.url), 'utf8')
  const registration = main.match(/  const rendererSubframe = [\s\S]+?callback\(\{ requestHeaders: details\.requestHeaders \}\)\s+\}\)/)?.[0]
  assert.ok(registration)
  const origin = 'http://127.0.0.1:1234'
  type Request = {
    url: string; resourceType: string; webContentsId: number
    requestHeaders: Record<string, string>; initiatorOrigin?: string; frame?: { parent?: object }
  }
  let requestHandler: (details: Request, callback: (result: { cancel: boolean }) => void) => void
  let headerHandler: (details: Request, callback: (result: { requestHeaders: Request['requestHeaders'] }) => void) => void
  runInNewContext(registration, {
    URL, backendOrigin: origin, rendererOrigin: origin, backendToken: 'desktop-token',
    window: { isDestroyed: () => false, webContents: { id: 7 } },
    webSession: { webRequest: {
      onBeforeRequest: (callback: typeof requestHandler) => { requestHandler = callback },
      onBeforeSendHeaders: (callback: typeof headerHandler) => { headerHandler = callback },
    } },
  })
  const request = (extra: Partial<Request>) => {
    const details = { url: origin + '/api/sessions', resourceType: 'xhr', webContentsId: 7, requestHeaders: {}, ...extra }
    let cancelled: boolean | undefined
    let authorization: string | undefined
    requestHandler(details, result => { cancelled = result.cancel })
    headerHandler(details, result => { authorization = result.requestHeaders.Authorization })
    return { cancelled, authorization }
  }
  assert.deepEqual(request({ initiatorOrigin: origin }), { cancelled: false, authorization: 'Bearer desktop-token' })
  assert.deepEqual(request({ initiatorOrigin: 'null' }), { cancelled: true, authorization: undefined })
  assert.deepEqual(request({ frame: { parent: {} } }), { cancelled: true, authorization: undefined })
  assert.deepEqual(request({ resourceType: 'subFrame' }), { cancelled: true, authorization: undefined })
  assert.deepEqual(request({ url: 'data:image/png;base64,AAA', initiatorOrigin: 'null' }), { cancelled: false, authorization: undefined })
})

test('the transparent document exposes theme tokens and lets content override its gutter', () => {
  const theme = htmlRenderThemeCSS({ getPropertyValue: name => name === '--color-warning' ? '#fbbf24' : '' }, true)
  for (const name of ['background', 'foreground', 'muted', 'muted-foreground', 'secondary', 'card', 'popover',
    'border', 'ring', 'primary', 'accent', 'destructive', 'warning', 'success', 'code-background', 'radius', 'font-sans', 'font-mono']) {
    assert.match(theme, new RegExp(';--' + name + ':[^;]+;'))
  }
  assert.match(theme, /--warning:#fbbf24;/)
  const wrapped = wrapHtmlRender('<style>html{padding:0}</style><div>Plot</div>', 'token', theme)
  assert.match(wrapped, /html,body\{background:transparent;margin:0\}/)
  assert.match(wrapped, /html\{[^}]*padding:4px;[\s\S]*body\{display:flow-root\}[\s\S]*html\{padding:0\}/)
})

test('the bridge injects theme and policy before visual scripts and works with fragments', () => {
  const style = { getPropertyValue(name: string) {
    return ({ '--bg-main': ' #123456 ', '--sb-brand': '#ccff00', '--font-mono': 'Consolas', '--text-primary': '</style>' } as Record<string, string>)[name] ?? ''
  } }
  const theme = htmlRenderThemeCSS(style, true)
  assert.match(theme, /color-scheme:dark/)
  assert.match(theme, /--background:#123456;/)
  assert.match(theme, /--sb-background:#123456;/)
  assert.match(theme, /--primary:#ccff00;/)
  assert.match(theme, /--foreground:CanvasText;/)
  assert.match(theme, /--font-mono:Consolas;/)
  const html = '<!DOCTYPE html><html lang="en"><!-- <head> --><head data-original><script>const chart = true</script></head><body>Chart</body></html>'
  const wrapped = wrapHtmlRender(html, 'token', theme)
  assert.match(wrapped, /<head data-original><meta http-equiv="Content-Security-Policy"/)
  assert.match(wrapped, /default-src 'none'; script-src 'unsafe-inline'/)
  assert.ok(wrapped.indexOf(theme) < wrapped.indexOf('const chart = true'))
  assert.match(wrapped, /<body>Chart<\/body>/)
  const fragment = wrapHtmlRender('<h2>Chart</h2>', 'token', htmlRenderThemeCSS(style, false))
  assert.match(fragment, /^<!doctype html><head>/)
  assert.match(fragment, /color-scheme:light/)
  assert.match(fragment, /<\/head><h2>Chart<\/h2>$/)
})

test('bridge shrinks below the viewport and applies a theme update without reloading', () => {
  const script = /<script>([\s\S]*?)<\/script>/.exec(wrapHtmlRender('', 'token', ':root{}'))?.[1]
  assert.ok(script)
  const events = new Map<string, (data?: unknown) => void>()
  const documentEvents = new Map<string, () => void>()
  const themeStyle = { textContent: ':root{}' }
  const classEvents: string[] = []
  const root = {
    scrollHeight: 360,
    getBoundingClientRect: () => ({ height: 88 }),
    classList: {
      add: (name: string) => classEvents.push('+' + name),
      remove: (name: string) => classEvents.push('-' + name),
    },
    get offsetHeight() {
      classEvents.push('flush')
      return 88
    },
  }
  const body = { offsetHeight: 80, scrollHeight: 92, getBoundingClientRect: () => ({ top: 4 }) }
  const messages: unknown[] = []
  const parent = { postMessage: (message: unknown) => messages.push(JSON.parse(JSON.stringify(message))) }
  let measure: (() => void) | undefined
  const context = {
    parent, innerHeight: 360, scrollY: 0,
    addEventListener: (name: string, fn: () => void) => events.set(name, fn),
    requestAnimationFrame: (fn: () => void) => { measure = fn },
    getComputedStyle: (element: unknown) => element === root ? { paddingBottom: '4px' } : { marginBottom: '0px' },
    ResizeObserver: class { observe() {} },
    document: {
      documentElement: root, body,
      currentScript: { previousElementSibling: { previousElementSibling: themeStyle } },
      addEventListener: (name: string, fn: () => void) => documentEvents.set(name, fn),
    },
  }
  runInNewContext(script, context)
  documentEvents.get('DOMContentLoaded')?.()
  measure?.()
  assert.deepEqual(messages, [{ type: 'sb-html-render-height', token: 'token', height: 100 }])
  context.innerHeight = root.scrollHeight = 100
  events.get('resize')?.()
  measure?.()
  assert.equal(messages.length, 1, 'resizing to the reported height must not add the gutter again')
  body.scrollHeight = 80
  events.get('resize')?.()
  measure?.()
  assert.deepEqual(messages[1], { type: 'sb-html-render-height', token: 'token', height: 88 })
  const message = { type: 'sb-html-render-theme', css: ':root{color-scheme:dark}', token: 'token' }
  events.get('message')?.({ source: {}, data: message })
  assert.equal(themeStyle.textContent, ':root{}')
  const acknowledgements: string[] = []
  const port = { postMessage: (value: string) => {
    assert.equal(themeStyle.textContent, message.css)
    acknowledgements.push(value)
  } }
  events.get('message')?.({ source: parent, data: message, ports: [port] })
  assert.deepEqual(classEvents, ['+sb-theme-updating', 'flush', '-sb-theme-updating'])
  assert.deepEqual(acknowledgements, ['applied'])
  assert.equal(themeStyle.textContent, message.css)
  documentEvents.get('pointermove')?.()
  documentEvents.get('pointerleave')?.()
  assert.deepEqual(messages.slice(2), [
    { type: 'sb-html-render-hover', token: 'token', hovered: true },
    { type: 'sb-html-render-hover', token: 'token', hovered: false },
  ])
})

test('history prefetch shares in-flight HTML with the card and retries failures', async () => {
  let calls = 0
  const fetch = async () => {
    if (++calls === 1) throw new Error('offline')
    return '<p>ready</p>'
  }
  const history = {
    messages: [{ id: 'reply' }],
    toolCallsByAssistantMessageId: { reply: [tool] },
  } as unknown as SessionHistoryPayload
  prefetchHistoryHtml(sessionId, history, fetch)
  assert.equal(calls, 1)
  await assert.rejects(loadHtmlRenderSource(sessionId, id, fetch), /offline/)
  assert.equal(await loadHtmlRenderSource(sessionId, id, fetch), '<p>ready</p>')
  assert.equal(await loadHtmlRenderSource(sessionId, id, fetch), '<p>ready</p>')
  assert.equal(calls, 2)
})
