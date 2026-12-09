function padDatePart(value: number) {
  return String(value).padStart(2, '0')
}

export function formatMessageTime(createdAt: string | undefined, now = new Date()) {
  if (!createdAt) return null
  const date = new Date(createdAt)
  if (Number.isNaN(date.getTime())) return null

  const year = date.getFullYear()
  const month = date.getMonth()
  const day = date.getDate()
  const monthDay = `${padDatePart(month + 1)}-${padDatePart(day)}`
  const dateLabel = `${String(year).padStart(4, '0')}-${monthDay}`
  const timeLabel = `${padDatePart(date.getHours())}:${padDatePart(date.getMinutes())}`
  const full = `${dateLabel} ${timeLabel}:${padDatePart(date.getSeconds())}`

  if (year !== now.getFullYear()) return { label: `${dateLabel} ${timeLabel}`, full }
  if (month !== now.getMonth() || day !== now.getDate()) return { label: `${monthDay} ${timeLabel}`, full }
  return { label: timeLabel, full }
}

const minutesPerDay = 24 * 60
const compactTimeUnits = [
  { minutes: 365 * minutesPerDay, en: 'y', zh: '年' },
  { minutes: 30 * minutesPerDay, en: 'mo', zh: '月' },
  { minutes: 7 * minutesPerDay, en: 'w', zh: '周' },
  { minutes: minutesPerDay, en: 'd', zh: '天' },
  { minutes: 60, en: 'h', zh: '时' },
  { minutes: 1, en: 'm', zh: '分' },
] as const

export function formatCompactRelativeTime(updatedAt: string | undefined, now: number, locale: string) {
  if (!updatedAt) return null
  const updated = Date.parse(updatedAt)
  if (Number.isNaN(updated)) return null

  const elapsedMinutes = (now - updated) / 60_000
  const language = locale.startsWith('zh') ? 'zh' : 'en'
  const unit = compactTimeUnits.find(unit => elapsedMinutes >= unit.minutes)
  if (!unit) return language === 'zh' ? '刚刚' : 'now'
  return `${Math.floor(elapsedMinutes / unit.minutes)}${unit[language]}`
}
