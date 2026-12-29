import assert from 'node:assert/strict'
import test from 'node:test'
import {
  clampOlderHistoryPageSize,
  getHistoryPrefetchThreshold,
  getOlderHistoryPageSize,
  shouldPrefetchOlderHistory,
} from '../src/utils/historyPagination'

test('history prefetch starts at least 800px or one and a half viewports from the top', () => {
  assert.equal(getHistoryPrefetchThreshold(400), 800)
  assert.equal(getHistoryPrefetchThreshold(721), 1082)
  assert.equal(shouldPrefetchOlderHistory(1082, 721, 10), true)
  assert.equal(shouldPrefetchOlderHistory(1083, 721, 10), false)
})

test('wide prefetch requires upward movement and downward scrolling skips both zones', () => {
  assert.equal(shouldPrefetchOlderHistory(500, 400, 10), true)
  assert.equal(shouldPrefetchOlderHistory(500, 400, 0), false)
  assert.equal(shouldPrefetchOlderHistory(500, 400, -10), false)
  assert.equal(shouldPrefetchOlderHistory(200, 400, 0), true)
  assert.equal(shouldPrefetchOlderHistory(200, 400, -10), false)
})

test('fast upward scrolling and recent loads increase page size from 30 to 50', () => {
  assert.equal(getOlderHistoryPageSize(20, 50, Infinity), 30)
  assert.equal(getOlderHistoryPageSize(40, 20, Infinity), 50)
  assert.equal(getOlderHistoryPageSize(14, 8, Infinity), 50)
  assert.equal(getOlderHistoryPageSize(160, 2000, Infinity), 50)
  assert.equal(getOlderHistoryPageSize(20, 50, 1500), 50)
  assert.equal(getOlderHistoryPageSize(20, 50, 1501), 30)
})

test('older history request sizes default to 30 and stay within the API limits', () => {
  assert.equal(clampOlderHistoryPageSize(), 30)
  assert.equal(clampOlderHistoryPageSize(NaN), 30)
  assert.equal(clampOlderHistoryPageSize(0), 1)
  assert.equal(clampOlderHistoryPageSize(42.5), 42)
  assert.equal(clampOlderHistoryPageSize(100), 50)
})
