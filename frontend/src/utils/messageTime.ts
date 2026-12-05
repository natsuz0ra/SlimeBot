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
