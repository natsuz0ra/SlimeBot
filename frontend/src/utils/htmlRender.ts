import type { SessionHistoryPayload, ToolCallItem } from '../api/chat'

export const HTML_RENDER_SANDBOX = 'allow-scripts'
export const HTML_RENDER_DEFAULT_HEIGHT = 360

export interface HtmlRender {
  id: string
  sessionId: string
  title: string
  height: number
}

const idPattern = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/
const measuredContentHeights = new Map<string, number>()
const cachedHtmlSources = new Map<string, string>()

export function clampHtmlRenderHeight(height: number, expanded = false): number {
  if (!Number.isFinite(height)) return HTML_RENDER_DEFAULT_HEIGHT
  return Math.max(80, Math.min(expanded ? 20_000 : 2000, Math.ceil(height)))
}

export function readHtmlRenderMetadata(metadata: unknown, sessionId: string): HtmlRender | undefined {
  if (!metadata || typeof metadata !== 'object' || !('htmlRender' in metadata)) return
  const render = metadata.htmlRender
  if (!render || typeof render !== 'object') return
  const { id, sessionId: owner, title, height } = render as Record<string, unknown>
  if (typeof id !== 'string' || !idPattern.test(id) || owner !== sessionId || !idPattern.test(sessionId)
    || typeof title !== 'string' || !title.trim() || Array.from(title).length > 200
    || typeof height !== 'number' || !Number.isFinite(height)) return
  return { id, sessionId, title: title.trim(), height: clampHtmlRenderHeight(height) }
}

export function collectHtmlRenders(tools: readonly ToolCallItem[], sessionId: string): Map<string, HtmlRender> {
  const renders = new Map<string, HtmlRender>()
  const seen = new Set<string>()
  for (const tool of tools) {
    if (tool.toolName !== 'html_render' || tool.status !== 'completed') continue
    const render = readHtmlRenderMetadata(tool.metadata, sessionId)
    if (!render || seen.has(render.id)) continue
    seen.add(render.id)
    renders.set(tool.toolCallId, render)
  }
  return renders
}

export function rememberedHtmlRenderHeight(render: Pick<HtmlRender, 'id' | 'height'>): number {
  return measuredContentHeights.get(render.id) ?? clampHtmlRenderHeight(render.height)
}

export function rememberHtmlRenderHeight(id: string, height: number) {
  measuredContentHeights.delete(id)
  measuredContentHeights.set(id, height)
  if (measuredContentHeights.size > 200) {
    const oldest = measuredContentHeights.keys().next().value
    if (oldest !== undefined) measuredContentHeights.delete(oldest)
  }
}

export function rememberedHtmlRenderSource(sessionId: string, id: string): string | undefined {
  return cachedHtmlSources.get(`${sessionId}:${id}`)
}

type FetchSource = (sessionId: string, id: string) => Promise<string>
const pendingSources = new Map<string, Promise<string>>()

export function loadHtmlRenderSource(sessionId: string, id: string, fetchSource: FetchSource) {
  const cached = rememberedHtmlRenderSource(sessionId, id)
  if (cached !== undefined) return Promise.resolve(cached)
  const key = `${sessionId}:${id}`
  const pending = pendingSources.get(key)
  if (pending) return pending
  const request = fetchSource(sessionId, id).then(source => {
    rememberHtmlRenderSource(sessionId, id, source)
    return source
  }).finally(() => pendingSources.delete(key))
  pendingSources.set(key, request)
  return request
}

// Start the newest visuals before Vue mounts the timeline. Never block text on HTML.
export function prefetchHistoryHtml(sessionId: string, history: SessionHistoryPayload, fetchSource: FetchSource) {
  const ids = new Set<string>()
  for (let i = history.messages.length - 1; i >= 0; i--) {
    const tools = history.toolCallsByAssistantMessageId?.[history.messages[i]!.id]
    if (!tools) continue
    for (let j = tools.length - 1; j >= 0; j--) {
      const tool = tools[j]!
      if (tool.toolName !== 'html_render' || tool.status !== 'completed' || tool.parentToolCallId) continue
      const render = readHtmlRenderMetadata(tool.metadata, sessionId)
      if (!render || ids.has(render.id) || rememberedHtmlRenderSource(sessionId, render.id) !== undefined) continue
      ids.add(render.id)
      void loadHtmlRenderSource(sessionId, render.id, fetchSource).catch(() => {})
      if (ids.size === 2) return
    }
  }
}

export function rememberHtmlRenderSource(sessionId: string, id: string, source: string) {
  const key = `${sessionId}:${id}`
  cachedHtmlSources.delete(key)
  cachedHtmlSources.set(key, source)
  if (cachedHtmlSources.size > 50) {
    const oldest = cachedHtmlSources.keys().next().value
    if (oldest !== undefined) cachedHtmlSources.delete(oldest)
  }
}

export function readHtmlRenderHeight(data: unknown, token: string, expanded = false): number | undefined {
  if (!data || typeof data !== 'object') return
  const message = data as Record<string, unknown>
  if (message.type !== 'sb-html-render-height' || message.token !== token
    || typeof message.height !== 'number' || !Number.isFinite(message.height) || message.height <= 0) return
  return clampHtmlRenderHeight(message.height, expanded)
}

const safeHtmlRenderImageSrc = /^data:image\/(?:png|jpe?g|gif|webp|avif|bmp);base64,[a-z0-9+/=\s]+$/i

export function readHtmlRenderImageClick(data: unknown, token: string): { src: string; alt: string } | undefined {
  if (!data || typeof data !== 'object') return
  const message = data as Record<string, unknown>
  if (message.type !== 'sb-html-render-image' || message.token !== token || typeof message.src !== 'string') return
  const src = message.src.trim()
  if (!safeHtmlRenderImageSrc.test(src)) return
  const alt = typeof message.alt === 'string' ? message.alt.trim().slice(0, 200) : ''
  return { src, alt }
}

const themeTokens = [
  ['background', '--bg-main', 'Canvas'],
  ['foreground', '--text-primary', 'CanvasText'],
  ['muted', '--text-secondary', 'GrayText'],
  ['muted-foreground', '--text-muted', 'GrayText'],
  ['secondary', '--bg-subtle', 'Canvas'],
  ['card', '--bg-elevated', 'Canvas'],
  ['popover', '--menu-bg', 'Canvas'],
  ['border', '--border-subtle', 'GrayText'],
  ['ring', '--focus-ring', 'Highlight'],
  ['primary', '--sb-brand', 'LinkText'],
  ['accent', '--color-accent', 'LinkText'],
  ['destructive', '--color-danger', '#b91c1c'],
  ['warning', '--color-warning', '#b45309'],
  ['success', '--color-success', '#15803d'],
  ['code-background', '--tool-command-bg', 'Canvas'],
  ['radius', '--radius-xl', '0.75rem'],
  ['font-sans', '--font-sans', 'system-ui, sans-serif'],
  ['font-mono', '--font-mono', 'ui-monospace, monospace'],
] as const

export function htmlRenderThemeCSS(style: Pick<CSSStyleDeclaration, 'getPropertyValue'>, dark: boolean): string {
  const declarations = new Map<string, string>()
  for (const [name, source, fallback] of themeTokens) {
    // Browser-computed custom properties can contain arbitrary strings.
    const value = style.getPropertyValue(source).trim()
    const cssValue = value && !/[<>{};]/.test(value) ? value : fallback
    declarations.set(source, cssValue)
    declarations.set('--' + name, cssValue)
    declarations.set('--sb-' + name, cssValue)
  }
  return ':root{color-scheme:' + (dark ? 'dark' : 'light') + ';'
    + Array.from(declarations, ([name, value]) => name + ':' + value + ';').join('') + '}'
}

const framePolicy = [
  "default-src 'none'",
  "script-src 'unsafe-inline'",
  "style-src 'unsafe-inline'",
  'img-src data: blob:',
  'font-src data: blob:',
  'media-src data: blob:',
  "form-action 'none'",
  "base-uri 'none'",
].join('; ')

// The opener is anchored so <head> inside an inline script or comment is never chosen.
const documentOpening = /^(?:\s|<!--[\s\S]*?-->)*(?:(<!doctype\s+html\b[^>]*>)(?:\s|<!--[\s\S]*?-->)*)?(?:<html(?=[\s>])(?:[^"'<>]|"[^"]*"|'[^']*')*>(?:\s|<!--[\s\S]*?-->)*)?(<head(?=[\s>])(?:[^"'<>]|"[^"]*"|'[^']*')*>)?/i

export function wrapHtmlRender(html: string, token: string, theme: string): string {
  const bridge = '<meta http-equiv="Content-Security-Policy" content="' + framePolicy + '">'
    + '<meta name="viewport" content="width=device-width, initial-scale=1">'
    + '<style>' + theme + '</style>'
    + '<style>html,body{background:transparent;margin:0}'
    + 'html{box-sizing:border-box;padding:4px;color:var(--foreground);font-family:var(--font-sans)}'
    + 'body{display:flow-root}code,pre{font-family:var(--font-mono)}img{cursor:zoom-in}'
    + 'html.sb-theme-updating,html.sb-theme-updating *,html.sb-theme-updating *::before,html.sb-theme-updating *::after{transition:none!important}</style>'
    + '<script>(() => {'
    + 'const token = ' + JSON.stringify(token).replace(/</g, '\\u003c') + ';'
    + `
      const themeStyle = document.currentScript.previousElementSibling.previousElementSibling;
      // Pointer events can go directly to an out-of-process iframe, bypassing parent :hover.
      function reportHover() {
        parent.postMessage({ type: "sb-html-render-hover", token, hovered: true }, "*");
      }
      function watchHover() {
        document.addEventListener("pointermove", reportHover, { capture: true, once: true });
      }
      watchHover();
      document.addEventListener("pointerleave", () => {
        parent.postMessage({ type: "sb-html-render-hover", token, hovered: false }, "*");
        watchHover();
      });
      addEventListener("message", (event) => {
        const data = event.data;
        if (event.source !== parent || data?.token !== token) return;
        if (data.type === "sb-html-render-hover-reset") watchHover();
        if (data.type === "sb-html-render-theme" && typeof data.css === "string") {
          const root = document.documentElement;
          root.classList?.add("sb-theme-updating");
          themeStyle.textContent = data.css;
          void root.offsetHeight;
          root.classList?.remove("sb-theme-updating");
          // Acknowledge immediately in the same frame; waiting for rAF keeps the host's
          // startViewTransition callback open across a VSync and lets the subframe paint
          // its new cards on top of the paused old host before the reveal begins.
          event.ports?.[0]?.postMessage("applied");
        }
      });
      addEventListener("click", (event) => {
        const href = event.target?.closest?.("a[href]")?.getAttribute("href");
        if (href && !href.startsWith("#")) event.preventDefault();
        const img = event.target?.closest?.("img");
        if (img && img.complete && img.naturalWidth > 0) {
          const src = img.currentSrc || img.getAttribute("src") || "";
          if (/^data:image\\//i.test(src)) {
            parent.postMessage({
              type: "sb-html-render-image",
              token,
              src,
              alt: img.getAttribute("alt") || img.getAttribute("title") || "",
            }, "*");
          }
        }
      }, true);
      addEventListener("keydown", (event) => {
        if (event.key === "Escape" && !event.defaultPrevented)
          parent.postMessage({ type: "sb-html-render-escape", token }, "*");
      });
      document.addEventListener("DOMContentLoaded", () => {
        const root = document.documentElement;
        const body = document.body;
        if (!body) return;
        let pending = false;
        let previousHeight;
        function measure() {
          pending = false;
          // Root scrollHeight has a viewport minimum. Let a smaller document shrink.
          const margin = parseFloat(getComputedStyle(body).marginBottom) || 0;
          // The body top already includes the root's top gutter. Add the bottom gutter once, even for overflow.
          const gutter = parseFloat(getComputedStyle(root).paddingBottom) || 0;
          const height = Math.ceil(Math.max(
            body.getBoundingClientRect().top + scrollY + Math.max(body.offsetHeight, body.scrollHeight) + margin + gutter,
            root.getBoundingClientRect().height,
            root.scrollHeight > innerHeight ? root.scrollHeight : 0
          ));
          if (height === previousHeight || height <= 0) return;
          previousHeight = height;
          parent.postMessage({ type: "sb-html-render-height", token, height }, "*");
        }
        function schedule() {
          if (pending) return;
          pending = true;
          requestAnimationFrame(measure);
        }
        const observer = new ResizeObserver(schedule);
        observer.observe(root);
        observer.observe(body);
        addEventListener("resize", schedule);
        addEventListener("load", schedule);
        document.fonts?.ready.then(schedule);
        schedule();
      });
    })()</script>`
  const opening = documentOpening.exec(html)
  const at = opening?.[0].length ?? 0
  const doctype = opening?.[1] ? '' : '<!doctype html>'
  return doctype + html.slice(0, at) + (opening?.[2] ? bridge : '<head>' + bridge + '</head>') + html.slice(at)
}
