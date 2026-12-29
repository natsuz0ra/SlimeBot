import MarkdownIt from 'markdown-it'
import { mathSyntax } from './markdownMath'

const markdown = new MarkdownIt({ html: false }).use(mathSyntax)
const blockSyntax = new Set(['heading_open', 'fence', 'code_block', 'bullet_list_open', 'ordered_list_open', 'blockquote_open', 'table_open', 'hr', 'math_display'])
const inlineSyntax = new Set(['strong_open', 'em_open', 's_open', 'code_inline', 'link_open', 'image', 'math_inline', 'math_display'])

export function hasMarkdownSyntax(text: string): boolean {
  if (!text.trim()) return false
  return markdown.parse(text, {}).some(token => blockSyntax.has(token.type)
    || token.children?.some(child => inlineSyntax.has(child.type)))
}
