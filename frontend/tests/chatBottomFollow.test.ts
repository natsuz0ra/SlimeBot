import assert from 'node:assert/strict'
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
