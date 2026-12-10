import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, ref } from 'vue'
import type { SessionItem } from '../src/api/chat'
import SidebarSessionRow from '../src/components/home/SidebarSessionRow.vue'
import { tooltipDirective } from '../src/directives/tooltip'
import { i18n } from '../src/i18n'
import { useChatStore } from '../src/stores/chat'

vi.mock('../src/stores/chat', () => ({ useChatStore: vi.fn() }))

const now = new Date('2026-12-09T12:00:00Z')
const updatedAt = new Date(now.getTime() - 5 * 60_000).toISOString()
const unmountApps = new Set<() => void>()
const store = reactive({
  runningSessionIds: new Set<string>(),
  unreadSessionIds: new Set<string>(),
})

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(now)
  i18n.global.locale.value = 'en-US'
  vi.mocked(useChatStore).mockReturnValue(store as ReturnType<typeof useChatStore>)
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  })
})

afterEach(() => {
  for (const unmount of unmountApps) unmount()
  store.runningSessionIds.clear()
  store.unreadSessionIds.clear()
  i18n.global.locale.value = 'zh-CN'
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

function mount(items: SessionItem[]) {
  const sessions = ref(items)
  const container = document.createElement('div')
  document.body.append(container)
  const onPick = vi.fn()
  const onMenu = vi.fn()
  const app = createApp({
    render: () => sessions.value.map(item => h(SidebarSessionRow, {
      key: item.id,
      item,
      active: false,
      onPick,
      onMenu,
    })),
  }).use(i18n).directive('tooltip', tooltipDirective)
  app.mount(container)
  function unmount() {
    app.unmount()
    container.remove()
    unmountApps.delete(unmount)
  }
  unmountApps.add(unmount)
  return { container, sessions, onPick, onMenu }
}

it('shows the same compact time on normal and pinned sessions without a pin icon', () => {
  const { container } = mount([
    { id: 'regular', name: 'Regular chat', updatedAt },
    { id: 'pinned', name: 'Pinned chat', updatedAt, isPinned: true },
  ])

  const times = Array.from(container.querySelectorAll('time'))
  expect(times.map(time => time.textContent)).toEqual(['5m', '5m'])
  expect(times.every(time => time.dateTime === updatedAt)).toBe(true)
  expect(times.every(time => time.classList.contains('tabular-nums'))).toBe(true)
  expect(container.querySelector('.lucide-pin')).toBeNull()
})

it('keeps the time alongside unread indicators and places the running spinner in the activity slot', async () => {
  const { container } = mount([{ id: 'chat', name: 'Chat', updatedAt }])
  store.unreadSessionIds.add('chat')
  await nextTick()
  expect(container.querySelector('[aria-label="Unread reply"] .session-unread-dot')).not.toBeNull()
  expect(container.querySelector('time')?.textContent).toBe('5m')

  store.runningSessionIds.add('chat')
  await nextTick()
  expect(container.querySelector('.session-activity [aria-label="Running"] .session-running-spinner')).not.toBeNull()
  expect(container.querySelector('.session-unread-dot')).toBeNull()
  expect(container.querySelector('time')).toBeNull()
})

it('updates the displayed time with changes to the session and locale', async () => {
  const { container, sessions } = mount([{ id: 'chat', name: 'Chat', updatedAt: 'invalid' }])
  expect(container.querySelector('time')).toBeNull()

  sessions.value[0]!.updatedAt = now.toISOString()
  await nextTick()
  expect(container.querySelector('time')?.textContent).toBe('now')

  i18n.global.locale.value = 'zh-CN'
  await nextTick()
  expect(container.querySelector('time')?.textContent).toBe('刚刚')
})

it('shares one live clock across rows and stops it after the last row is removed', async () => {
  const { container, sessions } = mount([
    { id: 'regular', name: 'Regular chat', updatedAt: now.toISOString() },
    { id: 'pinned', name: 'Pinned chat', updatedAt: now.toISOString(), isPinned: true },
  ])
  expect(vi.getTimerCount()).toBe(1)

  await vi.advanceTimersByTimeAsync(60_000)
  expect(Array.from(container.querySelectorAll('time'), time => time.textContent)).toEqual(['1m', '1m'])

  sessions.value.shift()
  await nextTick()
  expect(vi.getTimerCount()).toBe(1)
  await vi.advanceTimersByTimeAsync(60_000)
  expect(container.querySelector('time')?.textContent).toBe('2m')

  sessions.value = []
  await nextTick()
  expect(vi.getTimerCount()).toBe(0)
  vi.setSystemTime(now)
  sessions.value.push({ id: 'new', name: 'New chat', updatedAt: now.toISOString() })
  await nextTick()
  expect(vi.getTimerCount()).toBe(1)
  expect(container.querySelector('time')?.textContent).toBe('now')
})

it('swaps the time for the menu when hovered or focused and keeps both buttons usable', () => {
  const { container, onMenu, onPick } = mount([{ id: 'chat', name: 'Chat', updatedAt }])
  const row = container.querySelector('.workspace-session-row')!
  const activity = row.querySelector('.session-activity')!
  const main = row.querySelector<HTMLButtonElement>('.workspace-session-main')!
  const menu = row.querySelector<HTMLButtonElement>('.workspace-session-menu')!
  let styleRead = 0
  const opacity = () => {
    // jsdom caches computed styles across synthetic pointer and focus changes.
    row.setAttribute('data-style-read', String(styleRead++))
    return [getComputedStyle(activity).opacity, getComputedStyle(menu).opacity]
  }
  expect(opacity()).toEqual(['1', '0'])

  row.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }))
  expect(opacity()).toEqual(['0', '1'])
  row.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: document.body }))
  expect(opacity()).toEqual(['1', '0'])

  main.focus()
  expect(opacity()).toEqual(['0', '1'])
  main.click()
  expect(onPick).toHaveBeenCalledOnce()
  menu.focus()
  expect(opacity()).toEqual(['0', '1'])
  menu.click()
  expect(onMenu).toHaveBeenCalledOnce()
  expect(onPick).toHaveBeenCalledOnce()
  menu.blur()
  row.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: document.body }))
  expect(opacity()).toEqual(['1', '0'])
})

it('defines touch styles that put the menu in the row layout and keep the time visible', () => {
  const rules = Array.from(document.styleSheets).flatMap(sheet => Array.from(sheet.cssRules))
  const touch = rules.find((rule): rule is CSSMediaRule =>
    rule instanceof CSSMediaRule && rule.conditionText === '(hover: none)',
  )
  const touchRules = Array.from(touch!.cssRules) as CSSStyleRule[]
  const menu = touchRules.find(rule => rule.selectorText.includes('.workspace-session-menu'))
  const activity = touchRules.find(rule => rule.selectorText.includes(':focus-within') && rule.selectorText.includes('.session-activity'))

  expect(menu?.style.getPropertyValue('position')).toBe('static')
  expect(menu?.style.getPropertyValue('opacity')).toBe('1')
  expect(activity?.style.getPropertyValue('opacity')).toBe('1')
})

it('keeps the time visible for rows without a menu', () => {
  const { container } = mount([{ id: '', name: 'Draft', updatedAt }])
  const main = container.querySelector<HTMLButtonElement>('.workspace-session-main')!
  main.focus()

  expect(container.querySelector('.workspace-session-menu')).toBeNull()
  expect(getComputedStyle(main.querySelector('.session-activity')!).opacity).not.toBe('0')
})
