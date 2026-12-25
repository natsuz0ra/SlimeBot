import { Node, mergeAttributes, type Editor, type JSONContent } from '@tiptap/core'
import type { Mark, Node as ProseMirrorNode } from '@tiptap/pm/model'
import MarkdownIt from 'markdown-it'
import type Token from 'markdown-it/lib/token.mjs'
import { formatFileMention } from '../../../shared/chat-protocol/fileMentions.js'
import { formatSize } from './format'
import { formatFileReferenceTooltip, type DroppedFileReference } from './droppedFiles'
import { splitMessageFileReferences } from './messageFileReferences'

const md = new MarkdownIt({ html: false, breaks: true, linkify: false })

export interface FileMentionAttrs {
  path: string
  fullPath: string
  name: string
  isDirectory: boolean
  mention: string
  sizeBytes?: number | null
}

function fileMentionDisplayLabel(attrs: FileMentionAttrs): string {
  const base = attrs.isDirectory && attrs.name ? `${attrs.name}/` : (attrs.name || attrs.path)
  if (!attrs.isDirectory && typeof attrs.sizeBytes === 'number' && attrs.sizeBytes > 0) {
    return `${base} (${formatSize(attrs.sizeBytes)})`
  }
  return base
}

export const FileMention = Node.create({
  name: 'fileMention',
  group: 'inline',
  inline: true,
  atom: true,
  selectable: true,

  addAttributes() {
    return {
      path: { default: '' },
      fullPath: { default: '' },
      name: { default: '' },
      isDirectory: { default: false },
      mention: { default: '' },
      sizeBytes: { default: null },
    }
  },

  parseHTML() {
    return [{
      tag: 'span[data-file-ref-path]',
      getAttrs: (el) => {
        if (!(el instanceof HTMLElement)) return false
        const path = el.dataset.fileRefPath ?? ''
        const fullPath = el.dataset.fileRefFullPath ?? path
        const mention = el.dataset.fileRefMention ?? formatFileMention(path)
        const name = el.dataset.fileRefName ?? path.split('/').filter(Boolean).pop() ?? path
        const isDirectory = el.dataset.fileRefDir === 'true'
        return { path, fullPath, name, isDirectory, mention }
      },
    }]
  },

  renderHTML({ HTMLAttributes }) {
    const attrs = HTMLAttributes as unknown as FileMentionAttrs
    const path = attrs.path || ''
    const fullPath = attrs.fullPath || path
    const name = attrs.name || path.split('/').filter(Boolean).pop() || path
    const isDirectory = Boolean(attrs.isDirectory)
    const mention = attrs.mention || formatFileMention(path)
    const tooltip = formatFileReferenceTooltip({
      path,
      fullPath,
      name,
      isDirectory,
      size: typeof attrs.sizeBytes === 'number' ? attrs.sizeBytes : undefined,
    })
    return [
      'span',
      mergeAttributes({
        class: isDirectory ? 'composer-file-token composer-file-token--dir' : 'composer-file-token',
        contenteditable: 'false',
        'data-file-ref-path': path,
        'data-file-ref-full-path': fullPath,
        'data-file-ref-name': name,
        'data-file-ref-dir': isDirectory ? 'true' : 'false',
        'data-file-ref-mention': mention,
        'data-sb-tooltip': tooltip,
      }),
      ['span', { class: 'composer-file-token-label' }, fileMentionDisplayLabel({ path, fullPath, name, isDirectory, mention, sizeBytes: attrs.sizeBytes })],
    ]
  },
})

export function fileMentionAttrsFromRef(ref: DroppedFileReference): FileMentionAttrs {
  return {
    path: ref.path,
    fullPath: ref.fullPath || ref.path,
    name: ref.name,
    isDirectory: ref.isDirectory,
    mention: formatFileMention(ref.path),
    sizeBytes: ref.size ?? null,
  }
}

function pushInlineTextWithMentions(
  out: JSONContent[],
  text: string,
  marks: Array<{ type: string; attrs?: Record<string, unknown> }>,
) {
  if (!text) return
  const hasCode = marks.some(mark => mark.type === 'code')
  if (hasCode) {
    out.push(marks.length ? { type: 'text', text, marks: [...marks] } : { type: 'text', text })
    return
  }
  for (const segment of splitMessageFileReferences(text)) {
    if (segment.kind === 'text') {
      if (segment.text) {
        out.push(marks.length ? { type: 'text', text: segment.text, marks: [...marks] } : { type: 'text', text: segment.text })
      }
    } else {
      out.push({
        type: 'fileMention',
        attrs: {
          path: segment.path,
          fullPath: segment.path,
          name: segment.name,
          isDirectory: false,
          mention: segment.raw,
          sizeBytes: null,
        } satisfies FileMentionAttrs,
      })
    }
  }
}

function parseInlineTokens(children: Token[] | null): JSONContent[] {
  if (!children || children.length === 0) return []
  const out: JSONContent[] = []
  const marks: Array<{ type: string; attrs?: Record<string, unknown> }> = []
  const popMark = (type: string) => {
    for (let i = marks.length - 1; i >= 0; i -= 1) {
      if (marks[i]!.type === type) {
        marks.splice(i, 1)
        return
      }
    }
  }

  for (const token of children) {
    switch (token.type) {
      case 'text':
        pushInlineTextWithMentions(out, token.content, marks)
        break
      case 'code_inline':
        if (token.content) {
          out.push({ type: 'text', text: token.content, marks: [...marks, { type: 'code' }] })
        }
        break
      case 'softbreak':
      case 'hardbreak':
        out.push({ type: 'hardBreak' })
        break
      case 'strong_open':
        marks.push({ type: 'bold' })
        break
      case 'strong_close':
        popMark('bold')
        break
      case 'em_open':
        marks.push({ type: 'italic' })
        break
      case 'em_close':
        popMark('italic')
        break
      case 's_open':
        marks.push({ type: 'strike' })
        break
      case 's_close':
        popMark('strike')
        break
      case 'link_open':
        break
      case 'link_close':
        break
      default:
        if (token.content) pushInlineTextWithMentions(out, token.content, marks)
        break
    }
  }
  return out
}

function parseBlockTokens(tokens: Token[], startIndex: number, stopType?: string): { nodes: JSONContent[]; nextIndex: number } {
  const nodes: JSONContent[] = []
  let i = startIndex
  while (i < tokens.length) {
    const token = tokens[i]!
    if (stopType && token.type === stopType) {
      return { nodes, nextIndex: i + 1 }
    }
    switch (token.type) {
      case 'heading_open': {
        const level = Math.max(1, Math.min(6, Number(token.tag.slice(1)) || 1))
        const inline = tokens[i + 1]
        const content = inline?.type === 'inline' ? parseInlineTokens(inline.children) : []
        nodes.push(content.length ? { type: 'heading', attrs: { level }, content } : { type: 'heading', attrs: { level } })
        i += 3
        break
      }
      case 'paragraph_open': {
        const inline = tokens[i + 1]
        const content = inline?.type === 'inline' ? parseInlineTokens(inline.children) : []
        nodes.push(content.length ? { type: 'paragraph', content } : { type: 'paragraph' })
        i += 3
        break
      }
      case 'bullet_list_open': {
        const { nodes: items, nextIndex } = parseBlockTokens(tokens, i + 1, 'bullet_list_close')
        if (items.length) nodes.push({ type: 'bulletList', content: items })
        i = nextIndex
        break
      }
      case 'ordered_list_open': {
        const startAttr = token.attrGet('start')
        const start = startAttr ? Number(startAttr) || 1 : 1
        const { nodes: items, nextIndex } = parseBlockTokens(tokens, i + 1, 'ordered_list_close')
        if (items.length) nodes.push({ type: 'orderedList', attrs: { start }, content: items })
        i = nextIndex
        break
      }
      case 'list_item_open': {
        const { nodes: body, nextIndex } = parseBlockTokens(tokens, i + 1, 'list_item_close')
        nodes.push({ type: 'listItem', content: body.length ? body : [{ type: 'paragraph' }] })
        i = nextIndex
        break
      }
      case 'blockquote_open': {
        const { nodes: body, nextIndex } = parseBlockTokens(tokens, i + 1, 'blockquote_close')
        nodes.push({ type: 'blockquote', content: body.length ? body : [{ type: 'paragraph' }] })
        i = nextIndex
        break
      }
      case 'fence':
      case 'code_block': {
        const language = token.info?.trim().split(/\s+/)[0] || null
        const text = token.content.replace(/\n$/, '')
        nodes.push({
          type: 'codeBlock',
          attrs: language ? { language } : undefined,
          content: text ? [{ type: 'text', text }] : undefined,
        })
        i += 1
        break
      }
      case 'hr':
        nodes.push({ type: 'horizontalRule' })
        i += 1
        break
      default:
        i += 1
        break
    }
  }
  return { nodes, nextIndex: i }
}

/** Parse Markdown wire text (including @file mentions) into a Tiptap/ProseMirror JSON document. */
export function markdownToTiptapDoc(value: string): JSONContent {
  if (!value) return { type: 'doc', content: [{ type: 'paragraph' }] }
  const tokens = md.parse(value, {})
  const { nodes } = parseBlockTokens(tokens, 0)
  // markdown-it trims trailing spaces on paragraph lines; preserve them so
  // interactive completions like "/compact " keep their trailing space and caret.
  const trailingSpaces = / +$/.exec(value)?.[0] ?? ''
  if (trailingSpaces && nodes.length > 0) {
    const last = nodes[nodes.length - 1]!
    if (last.type === 'paragraph') {
      const content = last.content ?? (last.content = [])
      const tail = content[content.length - 1]
      if (tail?.type === 'text' && !tail.marks?.length) {
        if (!(tail.text ?? '').endsWith(trailingSpaces)) {
          tail.text = `${tail.text ?? ''}${trailingSpaces}`
        }
      } else {
        content.push({ type: 'text', text: trailingSpaces })
      }
    }
  }
  return { type: 'doc', content: nodes.length ? nodes : [{ type: 'paragraph' }] }
}

function wrapInlineMarks(text: string, marks: readonly Mark[]): string {
  let result = text
  const hasCode = marks.some(mark => mark.type.name === 'code')
  if (hasCode) {
    const fence = result.includes('`') ? '``' : '`'
    const padded = result.startsWith('`') || result.endsWith('`') ? ` ${result} ` : result
    result = `${fence}${padded}${fence}`
  }
  if (marks.some(mark => mark.type.name === 'bold')) result = `**${result}**`
  if (marks.some(mark => mark.type.name === 'italic')) result = `*${result}*`
  if (marks.some(mark => mark.type.name === 'strike')) result = `~~${result}~~`
  return result
}

function serializeInline(node: ProseMirrorNode): string {
  let out = ''
  node.forEach((child) => {
    if (child.isText) {
      out += wrapInlineMarks(child.text ?? '', child.marks)
    } else if (child.type.name === 'hardBreak') {
      out += '\n'
    } else if (child.type.name === 'fileMention') {
      const attrs = child.attrs as Partial<FileMentionAttrs>
      out += attrs.mention || formatFileMention(attrs.path ?? '')
    }
  })
  return out
}

function serializeBlocks(node: ProseMirrorNode, indent = ''): string {
  const blocks: string[] = []
  node.forEach((child) => {
    switch (child.type.name) {
      case 'paragraph':
        blocks.push(indent + serializeInline(child).replace(/\n/g, `\n${indent}`))
        break
      case 'heading': {
        const level = Math.max(1, Math.min(6, Number(child.attrs.level) || 1))
        blocks.push(`${indent}${'#'.repeat(level)} ${serializeInline(child)}`)
        break
      }
      case 'codeBlock': {
        const lang = typeof child.attrs.language === 'string' ? child.attrs.language.trim() : ''
        const body = child.textContent
        const fence = body.includes('```') ? '~~~~' : '```'
        const lines = body ? body.split('\n').map(line => indent + line).join('\n') : ''
        blocks.push(lines ? `${indent}${fence}${lang}\n${lines}\n${indent}${fence}` : `${indent}${fence}${lang}\n${indent}${fence}`)
        break
      }
      case 'blockquote': {
        const inner = serializeBlocks(child, '')
        const quoted = inner.split('\n').map(line => `${indent}> ${line}`).join('\n')
        blocks.push(quoted)
        break
      }
      case 'bulletList': {
        const items: string[] = []
        child.forEach((item) => {
          items.push(serializeListItem(item, '- ', indent))
        })
        blocks.push(items.join('\n'))
        break
      }
      case 'orderedList': {
        const start = typeof child.attrs.start === 'number' && child.attrs.start > 0 ? child.attrs.start : 1
        const items: string[] = []
        let index = 0
        child.forEach((item) => {
          items.push(serializeListItem(item, `${start + index}. `, indent))
          index += 1
        })
        blocks.push(items.join('\n'))
        break
      }
      case 'horizontalRule':
        blocks.push(`${indent}---`)
        break
      default:
        if (child.isTextblock) blocks.push(indent + serializeInline(child))
        break
    }
  })
  return blocks.join('\n\n')
}

function serializeListItem(item: ProseMirrorNode, marker: string, indent: string): string {
  const parts: string[] = []
  const subIndent = indent + ' '.repeat(marker.length)
  let first = true
  item.forEach((child) => {
    if (first && child.type.name === 'paragraph') {
      const text = serializeInline(child).replace(/\n/g, `\n${subIndent}`)
      parts.push(`${indent}${marker}${text}`)
    } else if (child.type.name === 'bulletList' || child.type.name === 'orderedList') {
      parts.push(serializeBlocks(item.type.schema.nodes.doc!.create(null, [child]), subIndent))
    } else {
      const rendered = serializeBlocks(item.type.schema.nodes.doc!.create(null, [child]), subIndent)
      parts.push(first ? `${indent}${marker}${rendered.slice(subIndent.length)}` : rendered)
    }
    first = false
  })
  return parts.length ? parts.join('\n') : `${indent}${marker}`
}

/** Serialize a Tiptap/ProseMirror document back into clean Markdown wire text. */
export function tiptapDocToMarkdown(doc: ProseMirrorNode): string {
  return serializeBlocks(doc).replace(/\n+$/, '')
}

/** Return the plain text in the current block up to the collapsed caret (for /slash and @mention matching). */
export function getTiptapCaretContext(editor: Editor): { text: string; caret: number; isFirstBlock: boolean; inCodeBlock: boolean } {
  const { selection } = editor.state
  const inCodeBlock = editor.isActive('codeBlock')
  if (!selection.empty) return { text: '', caret: -1, isFirstBlock: false, inCodeBlock }
  const { $from } = selection
  const blockStart = $from.start()
  const text = editor.state.doc.textBetween(blockStart, $from.pos, '\n', (leaf) => {
    if (leaf.type.name === 'fileMention') {
      const attrs = leaf.attrs as Partial<FileMentionAttrs>
      return attrs.mention || formatFileMention(attrs.path ?? '')
    }
    return '\ufffc'
  })
  const isFirstBlock = blockStart <= 1
  return { text, caret: text.length, isFirstBlock, inCodeBlock }
}

export function insertFileMentionsInEditor(editor: Editor, refs: DroppedFileReference[]) {
  if (refs.length === 0) return
  const content: JSONContent[] = []
  for (const ref of refs) {
    content.push({ type: 'fileMention', attrs: fileMentionAttrsFromRef(ref) })
    content.push({ type: 'text', text: ' ' })
  }
  editor.chain().focus().insertContent(content).run()
}

export function replaceBeforeCaretWithFileMention(editor: Editor, charsToReplace: number, ref: DroppedFileReference) {
  const { from } = editor.state.selection
  const start = Math.max(1, from - charsToReplace)
  editor
    .chain()
    .focus()
    .deleteRange({ from: start, to: from })
    .insertContent([
      { type: 'fileMention', attrs: fileMentionAttrsFromRef(ref) },
      { type: 'text', text: ' ' },
    ])
    .run()
}

export function replaceBeforeCaretWithText(editor: Editor, charsToReplace: number, replacement: string) {
  const { from } = editor.state.selection
  const start = Math.max(1, from - charsToReplace)
  editor
    .chain()
    .focus()
    .deleteRange({ from: start, to: from })
    .insertContent(replacement)
    .run()
}
