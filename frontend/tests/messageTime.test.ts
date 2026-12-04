import assert from 'node:assert/strict'
import test from 'node:test'
import { formatMessageTime } from '../src/utils/messageTime'

const now = new Date(2026, 6, 20, 12)

test('message time uses local 24-hour time for the current day', () => {
  const createdAt = new Date(2026, 6, 20, 23, 46, 3).toISOString()
  assert.deepEqual(formatMessageTime(createdAt, now), {
    label: '23:46',
    full: '2026-07-20 23:46:03',
  })
})

test('message time includes the month and day within the current year', () => {
  const createdAt = new Date(2026, 6, 19, 14, 20).toISOString()
  assert.deepEqual(formatMessageTime(createdAt, now), {
    label: '07-19 14:20',
    full: '2026-07-19 14:20:00',
  })
})

test('message time includes the year across the local year boundary', () => {
  const newYear = new Date(2026, 0, 1, 0, 1)
  const createdAt = new Date(2025, 11, 31, 23, 59, 2).toISOString()
  assert.deepEqual(formatMessageTime(createdAt, newYear), {
    label: '2025-12-31 23:59',
    full: '2025-12-31 23:59:02',
  })
})

test('message time omits missing and invalid dates', () => {
  for (const createdAt of [undefined, '', 'not a date']) {
    assert.equal(formatMessageTime(createdAt, now), null)
  }
})
