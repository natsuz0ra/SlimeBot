import assert from 'node:assert/strict'
import test from 'node:test'
import { formatCompactRelativeTime, formatMessageTime } from '../src/utils/messageTime'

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

test('compact relative time uses elapsed minutes, hours, days, weeks, months and years', () => {
  const minute = 60_000
  const day = 24 * 60 * minute
  const cases = [
    [0, 'now', '刚刚'],
    [minute - 1, 'now', '刚刚'],
    [minute, '1m', '1分'],
    [5 * minute + 20_000, '5m', '5分'],
    [60 * minute - 1, '59m', '59分'],
    [60 * minute, '1h', '1时'],
    [day - 1, '23h', '23时'],
    [day, '1d', '1天'],
    [7 * day - 1, '6d', '6天'],
    [7 * day, '1w', '1周'],
    [30 * day - 1, '4w', '4周'],
    [30 * day, '1mo', '1月'],
    [90 * day, '3mo', '3月'],
    [365 * day - 1, '12mo', '12月'],
    [365 * day, '1y', '1年'],
    [2 * 365 * day, '2y', '2年'],
  ] as const

  for (const [elapsed, en, zh] of cases) {
    const updatedAt = new Date(now.getTime() - elapsed).toISOString()
    assert.equal(formatCompactRelativeTime(updatedAt, now.getTime(), 'en-US'), en)
    assert.equal(formatCompactRelativeTime(updatedAt, now.getTime(), 'zh-CN'), zh)
  }
})

test('compact relative time omits missing or invalid dates and treats future dates as just now', () => {
  const future = new Date(now.getTime() + 86_400_000).toISOString()

  for (const [locale, label] of [['en-US', 'now'], ['zh-CN', '刚刚']] as const) {
    for (const updatedAt of [undefined, '', 'not a date']) {
      assert.equal(formatCompactRelativeTime(updatedAt, now.getTime(), locale), null)
    }
    assert.equal(formatCompactRelativeTime(future, now.getTime(), locale), label)
  }
})
