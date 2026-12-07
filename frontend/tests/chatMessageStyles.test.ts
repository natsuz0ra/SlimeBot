import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const listSource = readFileSync(new URL('../src/components/chat/ChatMessageList.vue', import.meta.url), 'utf8')
const itemSource = readFileSync(new URL('../src/components/chat/ChatMessageItem.vue', import.meta.url), 'utf8')
const assistantBodySource = readFileSync(new URL('../src/components/chat/AssistantMessageBody.vue', import.meta.url), 'utf8')

test('assistant failure details use the same inline alert for streamed and standalone replies', () => {
  assert.doesNotMatch(itemSource, /error-bubble/)
  assert.match(assistantBodySource, /timeline\.length === 0 && ctx\.isAssistantErrorMessage\(id\)[\s\S]*?kind: 'notice', tone: 'error', content/)
  assert.match(assistantBodySource, /row\.entry\.tone === 'error'" class="assistant-error-card" role="alert"/)
  assert.match(assistantBodySource, /<AlertCircle[^>]*:size="16" aria-hidden="true"/)
  assert.match(assistantBodySource, /class="assistant-error-title">\{\{ t\('assistantReplyFailed'\) \}\}/)
  assert.match(assistantBodySource, /\.assistant-error-card\s*\{[^}]*var\(--tool-error-border\)[^}]*var\(--tool-error-bg\)[^}]*padding:\s*10px 12px;/)
  assert.match(assistantBodySource, /\.assistant-error-detail\s*\{[^}]*overflow-wrap:\s*anywhere;/)
})

test('history and search focus highlight user bubbles, including steering messages', () => {
  assert.match(listSource, /'search-message-focus': item && item\.role !== 'user' && item\.id === focusedMessageId/)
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

test('message timestamps place collapse-bar times on the bar and keep bottom timestamps outside layout flow', () => {
  assert.match(itemSource, /class="user-message-actions"[^>]*>\s*<time v-if="messageTime" class="message-timestamp" :datetime="item\.createdAt" v-tooltip="messageTime\.full"/)
  assert.match(itemSource, /\.assistant-message-item\s*\{\s*margin-bottom:\s*8px;\s*\}/)
  assert.match(itemSource, /\.user-message-actions\s*\{[^}]*position:\s*absolute;[^}]*top:\s*calc\(100% \+ 5px\);/)
  assert.match(assistantBodySource, /class="reply-collapse-bar"[\s\S]*?<time[\s\S]*?class="reply-collapse-timestamp"[\s\S]*?:datetime="item\.createdAt"[\s\S]*?v-tooltip="messageTime\.full"/)
  assert.match(assistantBodySource, /\.reply-collapse-timestamp\s*\{[^}]*margin-left:\s*auto;[^}]*opacity:\s*0;/)
  assert.match(assistantBodySource, /const timestampVisibility = computed\(\(\) => getReplyTimestampVisibility\(renderedRows\.value, \{\s*showCollapseBar: showCollapseBar\.value,\s*hasMessageTime: Boolean\(messageTime\.value\),\s*isEmptyPlaceholder: ctx\.isEmptyPlaceholder\(props\.item\.id\),\s*\}\)\)/)
  assert.match(assistantBodySource, /v-if="timestampVisibility\.showCollapseBarTimestamp && messageTime"[\s\S]*?class="reply-collapse-timestamp"/)
  assert.match(assistantBodySource, /v-if="timestampVisibility\.showBottomTimestamp && messageTime" class="assistant-message-meta"/)
  assert.match(assistantBodySource, /\.assistant-message-meta\s*\{[^}]*position:\s*absolute;[^}]*top:\s*calc\(100% \+ 6px\);[^}]*opacity:\s*0;/)
  assert.match(assistantBodySource, /\.assistant-reply-body:hover \.reply-collapse-timestamp,\s*\.assistant-reply-body:focus-within \.reply-collapse-timestamp\s*\{\s*opacity:\s*1;/)
  assert.match(assistantBodySource, /\.assistant-reply-body:hover \.assistant-message-meta,\s*\.assistant-reply-body:focus-within \.assistant-message-meta\s*\{\s*opacity:\s*1;/)
  assert.match(assistantBodySource, /@media \(hover: none\), \(pointer: coarse\)\s*\{[\s\S]*?\.reply-collapse-timestamp,\s*\.assistant-message-meta\s*\{\s*opacity:\s*0\.72;/)
})

test('user message timestamps and icon buttons share a centered 16px row', () => {
  assert.match(itemSource, /\.user-message-actions\s*\{[^}]*display:\s*flex;[^}]*align-items:\s*center;[^}]*\bheight:\s*16px;/)
  assert.match(itemSource, /\.user-message-action-buttons\s*\{[^}]*display:\s*inline-flex;[^}]*align-items:\s*center;[^}]*height:\s*16px;/)
  assert.match(itemSource, /\.user-message-actions \.message-timestamp\s*\{[^}]*display:\s*inline-flex;[^}]*align-items:\s*center;[^}]*height:\s*16px;[^}]*line-height:\s*1;/)
  assert.match(itemSource, /\.message-action-icon\s*\{[^}]*width:\s*16px;[^}]*height:\s*16px;[^}]*line-height:\s*0;/)
  assert.match(itemSource, /\.message-action-icon :deep\(svg\)\s*\{[^}]*display:\s*block;/)
})
