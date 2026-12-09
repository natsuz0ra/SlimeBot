import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import AppToast from '../src/components/ui/AppToast.vue'
import { dismiss, pause, resume, toastState, useToast } from '../src/composables/useToast'
import { i18n } from '../src/i18n'

const toast = useToast()
let unmount: (() => void) | undefined

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance', 'requestAnimationFrame', 'cancelAnimationFrame'] })
})

afterEach(() => {
  unmount?.()
  unmount = undefined
  for (const { id } of [...toastState.items]) dismiss(id)
  i18n.global.locale.value = 'zh-CN'
  vi.useRealTimers()
})

function mountToasts() {
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp(AppToast).use(i18n)
  app.mount(container)
  unmount = () => {
    app.unmount()
    container.remove()
  }
}

it('dismisses only the selected toast and clears its timer', () => {
  toast.success('Saved')
  toast.warning('Offline')
  const [saved, offline] = toastState.items

  dismiss(saved!.id)
  dismiss(saved!.id)
  resume(saved!.id)

  expect(toastState.items).toEqual([offline])
  expect(vi.getTimerCount()).toBe(1)
  vi.advanceTimersByTime(3000)
  expect(toastState.items).toHaveLength(0)
  expect(vi.getTimerCount()).toBe(0)
})

it('resumes with the remaining time across repeated pauses', () => {
  toast.info('Working')
  const { id } = toastState.items[0]!

  vi.advanceTimersByTime(1000)
  pause(id)
  pause(id)
  vi.advanceTimersByTime(5000)
  expect(toastState.items[0]?.paused).toBe(true)
  expect(vi.getTimerCount()).toBe(0)

  resume(id)
  resume(id)
  vi.advanceTimersByTime(750)
  pause(id)
  vi.advanceTimersByTime(5000)
  resume(id)
  vi.advanceTimersByTime(1249)
  expect(toastState.items[0]?.paused).toBe(false)
  vi.advanceTimersByTime(1)
  expect(toastState.items).toHaveLength(0)
})

it('renders a localized close button and dismisses the toast when clicked', async () => {
  mountToasts()
  toast.error('Try again')
  await nextTick()

  const card = document.querySelector('.toast-item')!
  const close = card.querySelector<HTMLButtonElement>('button[type="button"]')!
  expect(card.textContent).toContain('Try again')
  expect(getComputedStyle(card).alignItems).toBe('center')
  expect(close.getAttribute('aria-label')).toBe('关闭')
  i18n.global.locale.value = 'en-US'
  await nextTick()
  expect(close.getAttribute('aria-label')).toBe('Close')

  close.click()
  expect(toastState.items).toHaveLength(0)
  await nextTick()
  await vi.advanceTimersByTimeAsync(400)
  expect(document.querySelector('.toast-item')).toBeNull()
})

it.each(['hover', 'focus'] as const)('keeps the countdown paused until %s ends', async lastReason => {
  mountToasts()
  toast.info('Working')
  await nextTick()
  const card = document.querySelector('.toast-item')!
  const close = card.querySelector('button')!
  const progress = card.querySelector('.toast-progress')!

  vi.advanceTimersByTime(1000)
  card.dispatchEvent(new MouseEvent('mouseenter'))
  close.focus()
  await nextTick()
  expect(getComputedStyle(progress).animationPlayState).toBe('paused')

  const releaseHover = () => card.dispatchEvent(new MouseEvent('mouseleave'))
  const releaseFocus = () => close.blur()
  const [releaseFirst, releaseLast] = lastReason === 'hover'
    ? [releaseFocus, releaseHover]
    : [releaseHover, releaseFocus]

  releaseFirst()
  vi.advanceTimersByTime(4000)
  await nextTick()
  expect(card.classList.contains('toast-paused')).toBe(true)
  expect(toastState.items).toHaveLength(1)

  releaseLast()
  await nextTick()
  expect(getComputedStyle(progress).animationPlayState).not.toBe('paused')
  vi.advanceTimersByTime(1999)
  expect(toastState.items).toHaveLength(1)
  vi.advanceTimersByTime(1)
  expect(toastState.items).toHaveLength(0)
})
