import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const listSource = readFileSync(new URL('../src/components/chat/ChatMessageList.vue', import.meta.url), 'utf8')
const itemSource = readFileSync(new URL('../src/components/chat/ChatMessageItem.vue', import.meta.url), 'utf8')

test('history and search focus highlight user bubbles, including steering messages', () => {
  assert.match(listSource, /'search-message-focus': item\.role !== 'user' && item\.id === focusedMessageId/)
  assert.match(listSource, /:focused="item\.id === focusedMessageId \|\| item\.id === highlightedMessageId"/)
  assert.match(listSource, /:focused="messageId === focusedMessageId \|\| messageId === highlightedMessageId"/)
  assert.match(itemSource, /'user-bubble rounded-2xl rounded-tr-sm',\s*focused \? 'user-bubble--focused'/)
  assert.match(itemSource, /\.user-bubble--focused\s*\{[^}]*border-color:\s*var\(--sb-brand\);[^}]*box-shadow:[^}]*var\(--primary-alpha-12\);/)
  assert.match(itemSource, /:global\(\.dark\) \.user-bubble--focused\s*\{[^}]*box-shadow:[^}]*var\(--primary-alpha-18\);/)
  assert.match(itemSource, /@media \(prefers-reduced-motion: reduce\)\s*\{\s*\.user-bubble,[^}]*transition:\s*none;/)
})

test('loaded history jumps expire locally and unloaded jumps still request a fetch', () => {
  const jumpHandler = listSource.match(/function jumpToMessage\(id: string\) \{([\s\S]*?)\n\}/)?.[1] ?? ''
  assert.match(jumpHandler, /clearMessageHighlight\(\)\s*if \(target\) \{\s*highlightedMessageId\.value = id/)
  assert.match(jumpHandler, /window\.setTimeout\(clearMessageHighlight, 2200\)/)
  assert.match(jumpHandler, /emit\('jumpToMessage', target\)\s*return/)
  assert.match(jumpHandler, /if \(navItem\) emit\('jumpToHistoryItem', navItem\)/)
  assert.match(listSource, /watch\(\(\) => store\.currentSessionId, clearMessageHighlight/)
  assert.match(listSource, /onBeforeUnmount\(clearMessageHighlight\)/)
  assert.doesNotMatch(listSource, /store\.focusedMessageId\s*=/)
})

test('message timestamps are positioned outside the layout and assistant placeholders omit them', () => {
  const timeMarkup = /class="message-timestamp" :datetime="item\.createdAt" :title="messageTime\.full"/g
  assert.equal([...itemSource.matchAll(timeMarkup)].length, 2)
  assert.match(itemSource, /class="user-message-actions"[^>]*>\s*<time v-if="messageTime"/)
  assert.match(itemSource, /v-else-if="item\.role === 'assistant' && messageTime && !ctx\.isEmptyPlaceholder\(item\.id\)" class="assistant-message-meta"/)
  assert.match(itemSource, /\.user-message-actions\s*\{[^}]*position:\s*absolute;[^}]*top:\s*calc\(100% \+ 5px\);/)
  assert.match(itemSource, /\.assistant-message-meta\s*\{[^}]*position:\s*absolute;[^}]*top:\s*calc\(100% \+ 4px\);[^}]*opacity:\s*0;/)
  assert.match(itemSource, /\.assistant-message-shell:hover \.assistant-message-meta,\s*\.assistant-message-shell:focus-within \.assistant-message-meta\s*\{\s*opacity:\s*1;/)
  assert.match(itemSource, /@media \(hover: none\), \(pointer: coarse\)\s*\{[\s\S]*?\.assistant-message-meta\s*\{\s*opacity:\s*0\.72;/)
})

test('user message timestamps and icon buttons share a centered 16px row', () => {
  assert.match(itemSource, /\.user-message-actions\s*\{[^}]*display:\s*flex;[^}]*align-items:\s*center;[^}]*\bheight:\s*16px;/)
  assert.match(itemSource, /\.user-message-action-buttons\s*\{[^}]*display:\s*inline-flex;[^}]*align-items:\s*center;[^}]*height:\s*16px;/)
  assert.match(itemSource, /\.user-message-actions \.message-timestamp\s*\{[^}]*display:\s*inline-flex;[^}]*align-items:\s*center;[^}]*height:\s*16px;[^}]*line-height:\s*1;/)
  assert.match(itemSource, /\.message-action-icon\s*\{[^}]*width:\s*16px;[^}]*height:\s*16px;[^}]*line-height:\s*0;/)
  assert.match(itemSource, /\.message-action-icon :deep\(svg\)\s*\{[^}]*display:\s*block;/)
})
