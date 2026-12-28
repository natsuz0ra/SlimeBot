import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { followAfterChatScroll } from '../src/utils/chatBottomFollow'

const bounds = { height: 1000, viewport: 400 }

test('expansion and viewport changes do not release an existing bottom lock', () => {
  const bottom = { ...bounds, top: 600 }
  assert.equal(followAfterChatScroll(true, bottom, { ...bottom, height: 1300 }, false), true)
  assert.equal(followAfterChatScroll(true, bottom, { ...bottom, height: 800, top: 400 }, false), true)
  assert.equal(followAfterChatScroll(true, bottom, { ...bottom, viewport: 370 }, false), true)
  assert.equal(followAfterChatScroll(true, bottom, { ...bottom, height: 1300, top: 450 }, false), false)
})

test('manual scrolling releases the lock and requires reaching the bottom to restore it', () => {
  const bottom = { ...bounds, top: 600 }
  const history = { ...bounds, top: 460 }
  assert.equal(followAfterChatScroll(true, bottom, history, true), false)
  assert.equal(followAfterChatScroll(false, history, { ...history, height: 1300 }, false), false)
  assert.equal(followAfterChatScroll(false, history, { ...bottom, top: 590 }, true), false)
  assert.equal(followAfterChatScroll(false, history, { ...bottom, top: 599 }, true), true)
  assert.equal(followAfterChatScroll(false, history, { ...bottom, top: 900, height: 1300 }, true), true)
})

test('home scroll observes border-box composer padding changes and settles on session mount', () => {
  const source = readFileSync(new URL('../src/composables/home/useHomeScroll.ts', import.meta.url), 'utf8')
  assert.match(source, /observe\(content,\s*\{\s*box:\s*'border-box'\s*\}\)/)
  assert.match(source, /queueScrollMessagesToBottom\(true\)\s*scheduleSessionBottomSettle\(\)/)
})

test('scrollToBottomByButton uses smooth scrolling when already on the latest history window', () => {
  const source = readFileSync(new URL('../src/composables/home/useHomeScroll.ts', import.meta.url), 'utf8')
  const fnBody = source.match(/function scrollToBottomByButton\(\)\s*\{([\s\S]*?)\n  \}/)?.[1] ?? ''
  assert.match(fnBody, /returnToLatest\([\s\S]*,\s*true\)/)
  assert.match(source, /scrollMessagesToBottom\(true,\s*smooth\s*&&\s*!reloadedHistory\)/)
  assert.match(source, /el\.scrollTo\(\{\s*top:\s*el\.scrollHeight,\s*behavior:\s*'smooth'\s*\}\)/)
})
