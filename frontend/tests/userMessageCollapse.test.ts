import assert from 'node:assert/strict'
import test from 'node:test'
import {
  isLikelyLongUserMessage,
  shouldCollapseUserMessageHeight,
  USER_MESSAGE_COLLAPSED_MAX_HEIGHT_PX,
  USER_MESSAGE_COLLAPSE_THRESHOLD_PX,
} from '../src/utils/userMessageCollapse'

test('the initial estimate leaves empty, short, and borderline messages open', () => {
  assert.equal(isLikelyLongUserMessage(''), false)
  assert.equal(isLikelyLongUserMessage('Hello!'), false)
  assert.equal(isLikelyLongUserMessage(Array(9).fill('A short line').join('\n')), false)
})

test('the initial estimate catches long paragraphs and multiline messages', () => {
  assert.equal(isLikelyLongUserMessage('A paragraph without line breaks. '.repeat(20)), true)
  assert.equal(isLikelyLongUserMessage(Array(10).fill('Short line').join('\n')), true)
  assert.equal(isLikelyLongUserMessage(Array(10).fill('Short line').join('\r\n')), true)
})

test('measured height triggers folding only above the overflow threshold', () => {
  assert.equal(shouldCollapseUserMessageHeight(0), false)
  assert.equal(shouldCollapseUserMessageHeight(USER_MESSAGE_COLLAPSED_MAX_HEIGHT_PX + 1), false)
  assert.equal(shouldCollapseUserMessageHeight(USER_MESSAGE_COLLAPSE_THRESHOLD_PX), false)
  assert.equal(shouldCollapseUserMessageHeight(USER_MESSAGE_COLLAPSE_THRESHOLD_PX + 1), true)
})
