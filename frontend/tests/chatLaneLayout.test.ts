import assert from 'node:assert/strict'
import test from 'node:test'
import {
  CHAT_CONTENT_MAX_WIDTH,
  CHAT_LANE_COMPACT_PADDING,
  CHAT_LANE_DESKTOP_PADDING,
  CHAT_UTILITY_RAIL_CLEARANCE,
  CHAT_UTILITY_RAIL_EDGE_OFFSET,
  resolveChatLaneLayout,
  resolveHistoryNavHasPersistentGutter,
  resolveHistoryNavOffset,
} from '../src/utils/chatLaneLayout.ts'

test('centers chat lane in full canvas when utility rail leaves enough clearance', () => {
  const layout = resolveChatLaneLayout({
    containerWidth: 1300,
    hasUtilityRail: true,
    utilityRailWidth: 206,
  })
  assert.equal(layout.padding, CHAT_LANE_DESKTOP_PADDING)
  assert.equal(layout.width, CHAT_CONTENT_MAX_WIDTH)
  assert.equal(layout.left, (1300 - CHAT_CONTENT_MAX_WIDTH) / 2)
  assert.equal(layout.insetStart, 0)
  assert.equal(layout.insetEnd, 0)
})

test('shifts chat lane left only as needed for rail clearance while giving left side more breathing room', () => {
  // 1160px chat column with 206px rail: rail left is 1160 - 206 - 12 = 942, laneRight = 910
  const layout = resolveChatLaneLayout({
    containerWidth: 1160,
    hasUtilityRail: true,
    utilityRailWidth: 206,
  })
  const laneRight = 1160 - 206 - CHAT_UTILITY_RAIL_EDGE_OFFSET - CHAT_UTILITY_RAIL_CLEARANCE
  assert.equal(layout.width, CHAT_CONTENT_MAX_WIDTH)
  assert.equal(layout.left, laneRight - CHAT_CONTENT_MAX_WIDTH)
  assert.ok(layout.left > CHAT_UTILITY_RAIL_CLEARANCE, 'left gutter should exceed right rail clearance')
  // Verify CSS centering formula: padding + (container - 2*padding - insetEnd - width) / 2 === left
  const innerWidth = 1160 - layout.padding * 2 - layout.insetEnd
  const renderedLeft = layout.padding + (innerWidth - layout.width) / 2
  assert.equal(renderedLeft, layout.left)
})

test('preserves 48px minimum left gutter on tighter desktop widths with utility rail open', () => {
  const layout = resolveChatLaneLayout({
    containerWidth: 960,
    hasUtilityRail: true,
    utilityRailWidth: 206,
  })
  const laneRight = 960 - 206 - CHAT_UTILITY_RAIL_EDGE_OFFSET - CHAT_UTILITY_RAIL_CLEARANCE
  assert.equal(layout.padding, CHAT_LANE_DESKTOP_PADDING)
  assert.equal(layout.left, CHAT_LANE_DESKTOP_PADDING)
  assert.equal(layout.width, laneRight - CHAT_LANE_DESKTOP_PADDING)
  const innerWidth = 960 - layout.padding * 2 - layout.insetEnd
  assert.equal(innerWidth, layout.width)
})

test('uses compact padding and auto-hides history nav on narrow chat columns', () => {
  const layout = resolveChatLaneLayout({
    containerWidth: 520,
    hasUtilityRail: false,
    utilityRailWidth: 206,
  })
  assert.equal(layout.padding, CHAT_LANE_COMPACT_PADDING)
  assert.equal(layout.left, CHAT_LANE_COMPACT_PADDING)
  assert.equal(layout.width, 520 - CHAT_LANE_COMPACT_PADDING * 2)
  assert.equal(layout.insetEnd, 0)
  assert.equal(resolveHistoryNavHasPersistentGutter(layout.left), false)
  assert.equal(resolveHistoryNavOffset(layout.left), 4)
})

test('keeps history nav persistently visible and balanced inside desktop left gutters', () => {
  assert.equal(resolveHistoryNavHasPersistentGutter(47), false)
  assert.equal(resolveHistoryNavHasPersistentGutter(48), true)
  assert.equal(resolveHistoryNavOffset(48), 11)
  assert.equal(resolveHistoryNavOffset(120), 16)
})
