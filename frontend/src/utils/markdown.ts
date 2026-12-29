import DOMPurify from 'dompurify'
import hljs from 'highlight.js/lib/common'
import katex from 'katex'
import MarkdownIt from 'markdown-it'
import { isClosedMathFence, matchMath, mathSyntax } from './markdownMath'
import { computeFittedImageSize, getCachedImageDimensions } from './imageDimensions'
import { isShellLanguage } from './terminalLink'
import { decodeFileUrlToPath, parseLocalFileLink } from './localFileLink'
import { splitMessageFileReferences } from '../../../shared/chat-protocol/messageFileReferences.js'

function escapeHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

const RASTER_IMAGE_EXT_RE = /\.(png|jpe?g|gif|webp|avif|bmp|ico)(?:[?#].*)?$/i
const SAFE_DATA_IMAGE_RE = /^data:image\/(png|jpe?g|gif|webp|avif|bmp);base64,[a-z0-9+/=\s]+$/i
const WINDOWS_ABS_PATH_RE = /^[a-zA-Z]:[\\/]/
const GENERIC_IMAGE_ALT_RE = /^(image|img|screenshot|picture|photo)$/i

export interface ResolvedMarkdownImage {
  src: string
  originalSrc: string
  isLocal: boolean
  inferred?: boolean
}

export function resolveMarkdownImageSrc(rawSrc: string, sessionId?: string, encodedPath = false): ResolvedMarkdownImage | null {
  const trimmed = rawSrc.trim()
  if (!trimmed) return null

  if (/^https?:\/\//i.test(trimmed)) {
    return { src: trimmed, originalSrc: trimmed, isLocal: false }
  }

  if (SAFE_DATA_IMAGE_RE.test(trimmed)) {
    return { src: trimmed, originalSrc: trimmed, isLocal: false }
  }

  if (/^file:\/\//i.test(trimmed)) {
    const localPath = decodeFileUrlToPath(trimmed)
    if (!localPath || !RASTER_IMAGE_EXT_RE.test(localPath) || !sessionId) return null
    const cleanPath = localPath.split(/[?#]/, 1)[0] ?? localPath
    return {
      src: `/api/sessions/${encodeURIComponent(sessionId)}/workspace/image?path=${encodeURIComponent(cleanPath)}`,
      originalSrc: cleanPath,
      isLocal: true,
    }
  }

  // Reject any other explicit URI scheme (javascript:, vbscript:, data:image/svg+xml, etc.)
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed) && !WINDOWS_ABS_PATH_RE.test(trimmed)) {
    return null
  }

  if (!RASTER_IMAGE_EXT_RE.test(trimmed) || !sessionId) {
    return null
  }

  let normalized = trimmed.replace(/\\/g, '/').split(/[?#]/, 1)[0] ?? trimmed
  if (encodedPath) {
    try {
      normalized = decodeURIComponent(normalized)
    } catch {
      return null
    }
  }
  return {
    src: `/api/sessions/${encodeURIComponent(sessionId)}/workspace/image?path=${encodeURIComponent(normalized)}`,
    originalSrc: normalized,
    isLocal: true,
  }
}

const HIGHLIGHT_CACHE_LIMIT = 256
const RENDER_CACHE_LIMIT = 64
const highlightCache = new Map<string, string>()
const renderCache = new Map<string, string>()

function lruGet(cache: Map<string, string>, key: string): string | undefined {
  const value = cache.get(key)
  if (value === undefined) return undefined
  cache.delete(key)
  cache.set(key, value)
  return value
}

function lruSet(cache: Map<string, string>, key: string, value: string, limit: number) {
  if (cache.has(key)) cache.delete(key)
  else if (cache.size >= limit) {
    const oldest = cache.keys().next().value
    if (oldest !== undefined) cache.delete(oldest)
  }
  cache.set(key, value)
}

function highlightCode(code: string, language: string, streaming = false): string {
  if (language && hljs.getLanguage(language)) {
    const cacheKey = `${language}\0${code}`
    const cached = lruGet(highlightCache, cacheKey)
    if (cached !== undefined) return cached
    try {
      const highlighted = `<span class="hljs">${hljs.highlight(code, { language, ignoreIllegals: true }).value}</span>`
      lruSet(highlightCache, cacheKey, highlighted, HIGHLIGHT_CACHE_LIMIT)
      return highlighted
    } catch {
      return `<span class="hljs">${escapeHtml(code)}</span>`
    }
  }

  // Skip expensive multi-language auto-detection while an unlabeled fence is actively streaming.
  if (streaming) {
    return `<span class="hljs">${escapeHtml(code)}</span>`
  }

  const cacheKey = `\0auto\0${code}`
  const cached = lruGet(highlightCache, cacheKey)
  if (cached !== undefined) return cached
  try {
    const highlighted = `<span class="hljs">${hljs.highlightAuto(code).value}</span>`
    lruSet(highlightCache, cacheKey, highlighted, HIGHLIGHT_CACHE_LIMIT)
    return highlighted
  } catch {
    return `<span class="hljs">${escapeHtml(code)}</span>`
  }
}

const md = new MarkdownIt({
  html: false,
  linkify: true,
  breaks: false,
  highlight(code, language) {
    return highlightCode(code, language, false)
  },
})
md.use(mathSyntax)
const defaultValidateLink = md.validateLink
md.validateLink = url => defaultValidateLink(url) || (/^file:\/\//i.test(url) && !!parseLocalFileLink(url, true))

const imagePreviewMarkdown = new MarkdownIt({ html: false }).use(mathSyntax)
imagePreviewMarkdown.validateLink = md.validateLink
const MESSAGE_IMAGE_LIMIT = 8
const BARE_IMAGE_CANDIDATE_RE = /"([^"\n]+)"|'([^'\n]+)'|“([^”\n]+)”|‘([^’\n]+)’|[^\s"'<>()[\]{},，。；：！？、（）【】“”‘’「」『』《》]+/g

type LinkifyMatch = NonNullable<ReturnType<typeof md.linkify.match>>[number]

// linkify-it accepts CJK punctuation in URL paths. Treat prose punctuation as a
// boundary so adjacent bare domains separated by Chinese text become distinct links.
const CJK_LINK_BOUNDARY_RE = /[。，、；：？！（）【】《》「」『』…]/

function truncateLinkAtCjkBoundary(match: LinkifyMatch): { match: LinkifyMatch; truncated: boolean } {
  const boundary = match.raw.search(CJK_LINK_BOUNDARY_RE)
  if (boundary <= 0) return { match, truncated: false }
  const raw = match.raw.slice(0, boundary)
  const urlPrefix = match.url.endsWith(match.raw)
    ? match.url.slice(0, match.url.length - match.raw.length)
    : ''
  return {
    match: {
      ...match,
      raw,
      text: raw,
      url: urlPrefix + raw,
      lastIndex: match.index + boundary,
    },
    truncated: true,
  }
}

const defaultLinkifyMatch = md.linkify.match.bind(md.linkify)
md.linkify.match = text => {
  const result: LinkifyMatch[] = []
  let offset = 0

  while (offset < text.length) {
    const matches = defaultLinkifyMatch(text.slice(offset))
    if (!matches?.length) break
    let restartAt: number | undefined

    for (const candidate of matches) {
      const shifted = offset === 0 ? candidate : {
        ...candidate,
        index: candidate.index + offset,
        lastIndex: candidate.lastIndex + offset,
      }
      const truncated = truncateLinkAtCjkBoundary(shifted)
      result.push(truncated.match)
      if (truncated.truncated) {
        restartAt = truncated.match.lastIndex
        break
      }
    }

    if (restartAt === undefined || restartAt <= offset) break
    offset = restartAt
  }

  return result.length > 0 ? result : null
}

const defaultLinkifyMatchAtStart = md.linkify.matchAtStart.bind(md.linkify)
md.linkify.matchAtStart = text => {
  const match = defaultLinkifyMatchAtStart(text)
  return match ? truncateLinkAtCjkBoundary(match).match : null
}

interface MarkdownRenderEnv {
  codeCopyButton?: boolean
  codeCopyLabel?: string
  terminalLabel?: string
  sessionId?: string
  streaming?: boolean
  deferHighlight?: boolean
  fileReferences?: 'clickable' | 'static' | 'plan'
}

interface MathRenderEnv extends MarkdownRenderEnv {
  math: (tex: string, display: boolean) => string
}

md.renderer.rules.math_inline = (tokens, index, _options, env: MathRenderEnv) =>
  env.math(tokens[index]!.content, false)
md.renderer.rules.math_display = (tokens, index, _options, env: MathRenderEnv) =>
  env.math(tokens[index]!.content, true)

// Markdown's inline parser consumes backticks and link destinations itself. Recognize
// mentions as tokens only in prose, before emphasis can split underscores in paths.
md.inline.ruler.before('escape', 'message_file_reference', (state, silent) => {
  const env: MarkdownRenderEnv = state.env
  const { src, pos, posMax, linkLevel } = state as typeof state & { linkLevel: number }
  if (!env.fileReferences || linkLevel > 0 || src[pos] !== '@') return false
  const emphasis = src[pos - 1] === '_' && /(?:^|[\s[(])_+$/.test(src.slice(0, pos))
  if (!emphasis && /[a-zA-Z0-9_.+/@-]/.test(src[pos - 1] ?? '')) return false
  const candidate = /^@(?:"(?:\\.|[^"\r\n])*"|[^\s@"()[\]{},，。；\u200b\x60*~<>]+)/.exec(src.slice(pos, posMax))?.[0]
  if (!candidate) return false
  const raw = emphasis && !candidate.startsWith('@"')
    ? candidate.replace(/_+$/, '') : candidate
  const reference = splitMessageFileReferences(raw)[0]
  if (reference?.kind !== 'reference') return false
  if (env.fileReferences === 'plan' && !/[\\/]/.test(reference.path)) return false
  if (!silent) state.push('message_file_reference', '', 0).meta = reference
  state.pos += raw.length
  return true
})

md.renderer.rules.message_file_reference = (tokens, index, _options, env: MarkdownRenderEnv) => {
  const { path, name } = tokens[index]!.meta as { path: string; name: string }
  const tooltip = path === name ? name : name + '\n' + path
  if (env.fileReferences === 'plan') {
    return '<a href="#" class="markdown-file-link" data-local-file-path="' + escapeHtml(path)
      + '" data-sb-tooltip="' + escapeHtml(tooltip) + '">' + escapeHtml(name) + '</a>'
  }
  const clickable = env.fileReferences === 'clickable'
  const tag = clickable ? 'button' : 'span'
  const action = clickable ? ' type="button" data-message-file-path="' + escapeHtml(path) + '"' : ''
  const truncate = path === name ? ' data-sb-tooltip-truncate=""' : ''
  return '<' + tag + action + ' class="message-file-token" data-sb-tooltip="' + escapeHtml(tooltip) + '"' + truncate + '>'
    + '<span class="message-file-token-icon message-file-token-icon--markdown" aria-hidden="true"></span>'
    + '<span class="message-file-token-link">' + escapeHtml(name) + '</span></' + tag + '>'
}

const defaultLinkOpenRule =
  md.renderer.rules.link_open ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  const linkToken = tokens[idx]
  if (linkToken) {
    const href = linkToken.attrGet('href') ?? ''
    const localFile = parseLocalFileLink(href, env.fileReferences === 'plan' || /^file:\/\//i.test(href))
    if (localFile) {
      const { path, lineStart, lineEnd } = localFile
      linkToken.attrSet('href', '#')
      linkToken.attrJoin('class', 'markdown-file-link')
      linkToken.attrSet('data-local-file-path', path)
      if (lineStart !== undefined) linkToken.attrSet('data-line-start', String(lineStart))
      if (lineEnd !== undefined) linkToken.attrSet('data-line-end', String(lineEnd))
      linkToken.attrs = (linkToken.attrs ?? []).filter(([name]) => name !== 'title')
      linkToken.attrSet('data-sb-tooltip', path + (lineStart === undefined ? '' : ':' + lineStart) + (lineEnd === undefined ? '' : '-' + lineEnd))
    } else {
      linkToken.attrSet('target', '_blank')
      linkToken.attrSet('rel', 'noopener noreferrer nofollow')
    }
  }
  return defaultLinkOpenRule(tokens, idx, options, env, self)
}

export function withWorkspaceImagePreviewWidth(src: string, maxWidth = 960): string {
  if (!src || maxWidth <= 0 || !src.includes('/workspace/image?')) return src
  if (/[?&]w=\d+/.test(src)) return src
  return `${src}&w=${Math.round(maxWidth)}`
}

md.renderer.rules.image = (tokens, idx, _options, env: MarkdownRenderEnv) => {
  const token = tokens[idx]
  if (!token) return ''
  const rawSrc = token.attrGet('src') ?? ''
  const title = (token.attrGet('title') ?? '').trim()
  const alt = (token.content || token.children?.map((child) => child.content).join('') || '').trim()
  const resolved = resolveMarkdownImageSrc(rawSrc, env?.sessionId, true)

  if (!resolved) {
    const label = alt || rawSrc
    if (!label) return ''
    return `<span class="markdown-image-fallback markdown-image-fallback--inline">${escapeHtml(label)}</span>`
  }

  const caption = title || (alt && !GENERIC_IMAGE_ALT_RE.test(alt) ? alt : '')
  const altAttr = escapeHtml(alt || caption || 'image')
  const titleAttr = title ? ` title="${escapeHtml(title)}"` : ''
  const captionHtml = caption ? `<span class="markdown-image-caption">${escapeHtml(caption)}</span>` : ''
  const previewSrc = withWorkspaceImagePreviewWidth(resolved.src)
  const dims = getCachedImageDimensions(resolved.src)
  let stageStyle = ''
  let imgDimsAttr = ''
  if (dims) {
    const box = computeFittedImageSize(dims.w, dims.h, 680, 420)
    stageStyle = ` style="width:${box.width}px;aspect-ratio:${dims.w}/${dims.h}"`
    imgDimsAttr = ` width="${box.width}" height="${box.height}"`
  }

  return `<span class="markdown-image-frame" data-image-src="${escapeHtml(resolved.src)}" data-image-alt="${altAttr}" data-image-original="${escapeHtml(resolved.originalSrc)}"><span class="markdown-image-stage"${stageStyle}><img class="markdown-image" src="${escapeHtml(previewSrc)}" alt="${altAttr}"${titleAttr}${imgDimsAttr} loading="lazy" decoding="async" referrerpolicy="no-referrer" /></span>${captionHtml}</span>`
}

md.renderer.rules.fence = (tokens, idx, _options, env: MathRenderEnv) => {
  const token = tokens[idx]
  if (token && isClosedMathFence(token)) return env.math(token.content.trim(), true)
  const code = token?.content ?? ''
  const info = token?.info ? md.utils.unescapeAll(token.info).trim() : ''
  const language = info ? (info.split(/\s+/g)[0] ?? '') : ''
  const languageClass = language ? ` class="language-${escapeHtml(language)}"` : ''
  const highlighted = env.deferHighlight && !env.streaming
    ? `<span class="hljs" data-highlight-lang="${escapeHtml(language)}">${escapeHtml(code)}</span>`
    : highlightCode(code, language, Boolean(env?.streaming))
  const codeMarkup = `<pre><code${languageClass}>${highlighted}</code></pre>`

  if (!env.codeCopyButton) return codeMarkup

  const blockClass = code.replace(/\n+$/, '').includes('\n')
    ? 'markdown-code-block'
    : 'markdown-code-block markdown-code-block--single-line'
  const terminal = env.terminalLabel && isShellLanguage(language)
    ? `<button type="button" class="markdown-code-terminal-btn" data-code-lang="${escapeHtml(language)}" title="${escapeHtml(env.terminalLabel)}" aria-label="${escapeHtml(env.terminalLabel)}">›_</button>`
    : ''
  const copyLabel = escapeHtml(env.codeCopyLabel ?? 'Copy code')
  return `<div class="${blockClass}">${codeMarkup}<div class="markdown-code-actions">${terminal}<button type="button" class="markdown-code-copy-btn" title="${copyLabel}" aria-label="${copyLabel}"></button></div></div>`
}

/**
 * Normalizes local paths in Markdown link and image destinations
 * and Hermes-style standalone `MEDIA:<path>` lines outside fenced code blocks.
 */
function preprocessMarkdownPaths(text: string): string {
  const lines = text.split('\n')
  let inFence = false
  let fenceChar = ''
  let fenceLen = 0

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i] ?? ''
    const fenceMatch = line.match(/^\s{0,3}(`{3,}|~{3,})/)
    if (fenceMatch) {
      const marker = fenceMatch[1]!
      if (!inFence) {
        inFence = true
        fenceChar = marker[0]!
        fenceLen = marker.length
      } else if (marker[0] === fenceChar && marker.length >= fenceLen) {
        inFence = false
        fenceChar = ''
        fenceLen = 0
      }
      continue
    }
    if (inFence) continue

    const mediaMatch = line.match(/^\s*MEDIA:\s*(\S+)\s*$/)
    if (mediaMatch) {
      const target = mediaMatch[1]!.replace(/\\/g, '/')
      if (/^https?:\/\//i.test(target) || RASTER_IMAGE_EXT_RE.test(target)) {
        const cleanName = target.split(/[\\/]/).pop()?.split(/[?#]/, 1)[0] || 'image'
        lines[i] = `![${cleanName}](<${target}>)`
        continue
      }
    }

    if (line.includes('](') && (line.includes('\\') || line.includes('/'))) {
      lines[i] = line.replace(
        /(?<!\x60)(\x60+)(?!\x60)[^\n]*?(?<!\x60)\1(?!\x60)|(!?\[[^\]\n]*\]\()\s*((?:[^()\n]|\([^()\n]*\))+)\)/g,
        (match, _backticks: string | undefined, label: string | undefined, destination: string | undefined) => {
          if (!label || !destination) return match
          const title = /\s+(?:"[^"]*"|'[^']*')\s*$/.exec(destination)
          const path = (title ? destination.slice(0, title.index) : destination).trim()
          const windowsDrive = WINDOWS_ABS_PATH_RE.test(path)
          if (/^(?:<|\/\/)/.test(path) || (!windowsDrive && /^[a-z][a-z0-9+.-]*:/i.test(path))) return match
          const localPath = windowsDrive || /^(?:\.{1,2})?[\\/]/.test(path)
            || (/[\\/]/.test(path) && RASTER_IMAGE_EXT_RE.test(path))
          const backslashPath = /^(?:[a-zA-Z]:|[\w.-]+)\\/.test(path)
          if (!backslashPath && (!localPath || !/[ \t\\]/.test(path))) return match
          const normalized = path.replace(/\\/g, '/').replace(/</g, '%3C').replace(/>/g, '%3E')
          return `${label}<${normalized}>${title?.[0] ?? ''})`
        },
      )
    }
  }

  return lines.join('\n')
}

/**
 * Inserts zero-width spaces between CJK/fullwidth characters and emphasis markers
 * to work around markdown-it's CommonMark emphasis parsing limitations with CJK punctuation.
 */
function preprocessCJKEmphasis(text: string): string {
  if (!text.includes('*')) return text
  let cursor = 0
  let result = ''
  for (let i = 0; i < text.length; i++) {
    if (text[i] !== '$' && text[i] !== '\\') continue
    const math = matchMath(text, i)
    if (!math) {
      if (text[i] === '\\') i++
      continue
    }
    result += separateEmphasis(text.slice(cursor, i)) + text.slice(i, math.end)
    cursor = math.end
    i = math.end - 1
  }
  return result + separateEmphasis(text.slice(cursor))
}

function separateEmphasis(text: string): string {
  return text
    .replace(/([\u2e80-\u9fff\uff00-\uffef])(\*{1,3})/g, '$1\u200B$2')
    .replace(/(\*{1,3})([\u2e80-\u9fff\uff00-\uffef])/g, '$1\u200B$2')
}

md.core.ruler.before('inline', 'markdown_prose', state => {
  const env: MarkdownRenderEnv = state.env
  for (const token of state.tokens) {
    if (token.type !== 'inline') continue
    // Preserve inline code exactly while retaining the renderer's CJK emphasis handling.
    const source = env.fileReferences ? preprocessMarkdownPaths(token.content) : token.content
    if (!source.includes('*')) {
      token.content = source
      continue
    }
    let cursor = 0
    let prose = ''
    for (const span of source.matchAll(/(?<!\x60)(\x60+)(?!\x60)[\s\S]*?(?<!\x60)\1(?!\x60)/g)) {
      prose += preprocessCJKEmphasis(source.slice(cursor, span.index)) + span[0]
      cursor = span.index + span[0].length
    }
    token.content = prose + preprocessCJKEmphasis(source.slice(cursor))
  }
})

export function getMarkdownFileReferencePaths(content: string): string[] {
  if (!content.includes('@')) return []
  return md.parse(content, { fileReferences: 'static' }).flatMap(token =>
    token.children?.flatMap(child => child.type === 'message_file_reference' ? [child.meta.path as string] : []) ?? [],
  )
}

export function collectMessageImages(
  paths: Iterable<string>,
  sessionId?: string,
  renderedImages: ReadonlySet<string> = new Set(),
): ResolvedMarkdownImage[] {
  const seen = new Set(renderedImages)
  const images: ResolvedMarkdownImage[] = []
  for (const rawPath of paths) {
    if (seen.size >= MESSAGE_IMAGE_LIMIT) break
    const path = rawPath.trim()
    if (/^(?:file:|data:|\/\/)/i.test(path)) continue
    const image = resolveMarkdownImageSrc(path, sessionId)
    if (!image || seen.has(image.src)) continue
    seen.add(image.src)
    images.push(image)
  }
  return images
}

export function getAssistantMessageImages(parts: readonly string[], sessionId?: string): ResolvedMarkdownImage[] {
  const paths: string[] = []
  const renderedImages = new Set<string>()
  for (const part of parts) {
    const markdown = preprocessMarkdownPaths(part)
    for (const block of imagePreviewMarkdown.parse(markdown, {})) {
      let linkDepth = 0
      for (const token of block.children ?? []) {
        if (token.type === 'link_open') linkDepth++
        else if (token.type === 'link_close') linkDepth--
        else if (token.type === 'image') {
          const image = resolveMarkdownImageSrc(token.attrGet('src') ?? '', sessionId, true)
          if (image) renderedImages.add(image.src)
        } else if (token.type === 'text' && linkDepth === 0) {
          for (const match of token.content.matchAll(BARE_IMAGE_CANDIDATE_RE)) {
            const path = (match.slice(1).find(value => value !== undefined) ?? match[0]).trim().replace(/[.!;:…]+$/, '')
            if (/^https?:\/\//i.test(path)) {
              try {
                if (RASTER_IMAGE_EXT_RE.test(new URL(path).pathname)) paths.push(path)
              } catch {
                // Invalid URLs cannot be previewed.
              }
            } else if (/[\\/]/.test(path.split(/[?#]/, 1)[0]!) && RASTER_IMAGE_EXT_RE.test(path)) {
              paths.push(path)
            }
          }
        }
      }
    }
  }
  return collectMessageImages(paths, sessionId, renderedImages).map(image => ({ ...image, inferred: true }))
}

function sanitizeHtml(raw: string): string {
  const purifierModule = DOMPurify as unknown as {
    sanitize?: (html: string, options: Record<string, unknown>) => string
    default?: { sanitize?: (html: string, options: Record<string, unknown>) => string }
  }
  const sanitize = purifierModule.sanitize ?? purifierModule.default?.sanitize
  if (!sanitize) return raw
  return sanitize(raw, {
    USE_PROFILES: { html: true },
    ADD_ATTR: [
      'target',
      'rel',
      'type',
      'title',
      'aria-label',
      'data-code-lang',
      'data-highlight-lang',
      'loading',
      'decoding',
      'referrerpolicy',
      'data-image-src',
      'data-image-alt',
      'data-image-original',
      'data-local-file-path',
      'data-message-file-path',
      'data-line-start',
      'data-line-end',
      'data-sb-tooltip',
      'data-sb-tooltip-truncate',
    ],
    ALLOWED_URI_REGEXP: /^(?:(?:https?|mailto|tel):|\/api\/sessions\/|data:image\/(?:png|jpe?g|gif|webp|avif|bmp);base64,|[^a-z]|[a-z+.-]+(?:[^a-z+.-:]|$))/i,
  })
}

export function renderMarkdown(content: string, options: MarkdownRenderEnv = {}): string {
  const source = content || ''
  const cacheKey = `${options.deferHighlight ? '1' : '0'}|${options.codeCopyButton ? '1' : '0'}|${options.streaming ? '1' : '0'}|${options.terminalLabel ?? ''}|${options.sessionId ?? ''}|${options.fileReferences ?? ''}|${options.codeCopyLabel ?? ''}\0${source}`
  const cached = lruGet(renderCache, cacheKey)
  if (cached !== undefined) return cached
  const prepared = options.fileReferences ? source : preprocessMarkdownPaths(source)
  // Keep authored markup on the HTML-only sanitizer path. Only KaTeX output
  // generated for this render may supply MathML, SVG or presentation styles.
  const formulas: string[] = []
  let nonce = ''
  const env: MathRenderEnv = {
    ...options,
    math(tex, displayMode) {
      nonce ||= 'sb-math-' + crypto.getRandomValues(new Uint32Array(4)).join('-')
      let html: string
      try {
        html = katex.renderToString(tex, {
          displayMode, throwOnError: false, strict: 'ignore', trust: false, maxSize: 50,
        })
      } catch {
        // Even pathological nesting must not prevent the rest of the turn from rendering.
        return escapeHtml(tex)
      }
      const mode = displayMode ? 'display' : 'inline'
      const index = formulas.push('<span data-markdown-math="' + mode + '" data-markdown-copy="'
        + escapeHtml(tex) + '" dir="ltr">' + html + '</span>') - 1
      return nonce + ':' + index + ':'
    },
  }
  let sanitized = sanitizeHtml(md.render(prepared, env))
  if (formulas.length) {
    sanitized = sanitized.replace(new RegExp(nonce + ':(\\d+):', 'g'), (_, index) => formulas[Number(index)]!)
  }
  lruSet(renderCache, cacheKey, sanitized, RENDER_CACHE_LIMIT)
  return sanitized
}
