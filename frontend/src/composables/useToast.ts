import { reactive } from 'vue'

type ToastType = 'success' | 'error' | 'warning' | 'info'
type PauseReason = 'hover' | 'focus' | 'manual'

export interface ToastItem {
  id: number
  type: ToastType
  message: string
  duration: number
  paused: boolean
}

interface ToastTimer {
  item: ToastItem
  remaining: number
  deadline: number
  timeout?: ReturnType<typeof setTimeout>
  pauseReasons: Set<PauseReason>
}

let nextId = 0
const timers = new Map<number, ToastTimer>()

export const toastState = reactive<{ items: ToastItem[] }>({ items: [] })

export function dismiss(id: number) {
  const timer = timers.get(id)
  if (!timer) return

  clearTimeout(timer.timeout)
  timers.delete(id)
  const index = toastState.items.findIndex(item => item.id === id)
  if (index !== -1) toastState.items.splice(index, 1)
}

export function pause(id: number, reason: PauseReason = 'manual') {
  const timer = timers.get(id)
  if (!timer) return

  timer.pauseReasons.add(reason)
  if (timer.timeout === undefined) return

  clearTimeout(timer.timeout)
  timer.timeout = undefined
  timer.remaining = Math.max(0, timer.deadline - performance.now())
  timer.item.paused = true
}

export function resume(id: number, reason: PauseReason = 'manual') {
  const timer = timers.get(id)
  if (!timer?.pauseReasons.delete(reason) || timer.pauseReasons.size > 0) return

  startTimer(timer)
  timer.item.paused = false
}

function startTimer(timer: ToastTimer) {
  timer.deadline = performance.now() + timer.remaining
  timer.timeout = setTimeout(() => dismiss(timer.item.id), timer.remaining)
}

function show(type: ToastType, message: string, duration = 3000) {
  const item = reactive<ToastItem>({ id: ++nextId, type, message, duration, paused: false })
  const timer: ToastTimer = { item, remaining: duration, deadline: 0, pauseReasons: new Set() }
  timers.set(item.id, timer)
  startTimer(timer)
  toastState.items.push(item)
}

export function useToast() {
  return {
    success: (msg: string) => show('success', msg),
    error: (msg: string) => show('error', msg),
    warning: (msg: string) => show('warning', msg),
    info: (msg: string) => show('info', msg),
  }
}
