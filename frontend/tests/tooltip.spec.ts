import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, withDirectives, type VNode } from 'vue'
import { createI18n } from 'vue-i18n'
import AppDialog from '../src/components/ui/AppDialog.vue'
import { initializeDelegatedTooltips, tooltipDirective } from '../src/directives/tooltip'
import { TOOLTIP_HOVER_DELAY_MS, type TooltipBinding } from '../src/utils/tooltip'

let stopTooltips: () => void
const unmountApps = new Set<() => void>()

beforeEach(() => {
  vi.useFakeTimers()
  stopTooltips = initializeDelegatedTooltips()
})

afterEach(() => {
  for (const unmount of unmountApps) unmount()
  stopTooltips()
  document.body.replaceChildren()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

function mount(render: () => VNode | VNode[]) {
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp({ render })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en: { close: 'Close', confirm: 'Confirm', cancel: 'Cancel' } } }))
  app.mount(container)
  function unmount() {
    app.unmount()
    container.remove()
    unmountApps.delete(unmount)
  }
  unmountApps.add(unmount)
  return { container, unmount }
}

function setDimensions(element: Element, dimensions: Partial<Record<'clientWidth' | 'scrollWidth' | 'clientHeight' | 'scrollHeight', number>>) {
  for (const [name, value] of Object.entries(dimensions)) {
    Object.defineProperty(element, name, { configurable: true, value })
  }
}

function mountTrigger({ delegated = false, modifiers = {}, value = 'Tooltip', children = [] as VNode[] }: {
  delegated?: boolean
  modifiers?: Record<string, boolean>
  value?: TooltipBinding
  children?: VNode[]
} = {}) {
  const { container, unmount } = mount(() => {
    const button = h('button', {
      'aria-describedby': 'existing-description',
      'data-sb-tooltip': delegated ? 'Tooltip' : undefined,
    }, children)
    return delegated ? button : withDirectives(button, [[tooltipDirective, value, undefined, modifiers]])
  })
  const button = container.querySelector('button')!
  const rect = vi.spyOn(button, 'getBoundingClientRect').mockReturnValue(new DOMRect(16, 64, 100, 24))
  return { button, container, rect, unmount }
}

function press(key: string, target: EventTarget = document, modifiers: KeyboardEventInit = {}) {
  target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, ...modifiers }))
}

function hover(target: Element, delegated = false) {
  target.dispatchEvent(new MouseEvent(delegated ? 'pointerover' : 'mouseenter', { bubbles: delegated }))
}

const visibleTooltip = () => document.querySelector('[role="tooltip"].is-visible')

for (const [name, delegated] of [['directive', false], ['delegated', true]] as const) {
  describe(name, () => {
    it.each(['pointerdown', 'mousedown', 'touchstart'])('ignores focus caused by %s before click', event => {
      const { button } = mountTrigger({ delegated })
      vi.spyOn(button, 'matches').mockReturnValue(true)
      press('Tab')
      button.dispatchEvent(new Event(event, { bubbles: true }))
      button.focus()
      expect(visibleTooltip()).toBeNull()
      button.click()
      expect(visibleTooltip()).toBeNull()
    })

    it('requires keyboard navigation and focus-visible', () => {
      const { button } = mountTrigger({ delegated })
      const matches = vi.spyOn(button, 'matches').mockReturnValue(true)
      for (const [key, modifiers] of [
        ['Enter', {}], [' ', {}], ['Escape', {}],
        ['Tab', { ctrlKey: true }], ['ArrowDown', { altKey: true }], ['Home', { metaKey: true }],
        ['End', { shiftKey: true }],
      ] as const) {
        press('Tab')
        press(key, document, modifiers)
        button.focus()
        expect(visibleTooltip()).toBeNull()
        button.blur()
      }

      press('Tab', document, { shiftKey: true })
      matches.mockReturnValue(false)
      button.focus()
      expect(matches).toHaveBeenCalledWith(':focus-visible')
      expect(visibleTooltip()).toBeNull()

      button.blur()
      matches.mockReturnValue(true)
      press('Tab')
      button.focus()
      expect(visibleTooltip()?.textContent).toBe('Tooltip')
      expect(button.getAttribute('aria-describedby')).toBe('existing-description sb-tooltip')
    })

    it('falls back to the keyboard event if focus-visible is unsupported', () => {
      const { button } = mountTrigger({ delegated })
      vi.spyOn(button, 'matches').mockImplementation(() => { throw new DOMException('Unsupported selector', 'SyntaxError') })
      press('ArrowDown')
      button.focus()
      expect(visibleTooltip()?.textContent).toBe('Tooltip')
    })

    it.each(['Escape', 'window blur', 'hidden document'])('dismisses and resets focus navigation on %s', reason => {
      const { button } = mountTrigger({ delegated })
      vi.spyOn(button, 'matches').mockReturnValue(true)
      press('Tab')
      button.focus()
      expect(visibleTooltip()).not.toBeNull()

      if (reason === 'Escape') press('Escape', button)
      else if (reason === 'window blur') window.dispatchEvent(new Event('blur'))
      else {
        const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
        document.dispatchEvent(new Event('visibilitychange'))
        expect(visibleTooltip()).not.toBeNull()
        hidden.mockReturnValue(true)
        document.dispatchEvent(new Event('visibilitychange'))
      }

      expect(visibleTooltip()).toBeNull()
      expect(button.getAttribute('aria-describedby')).toBe('existing-description')
      button.blur()
      button.focus()
      expect(visibleTooltip()).toBeNull()
    })
  })
}

it.each(['pointer close', 'programmatic close'])('ignores AppDialog focus restoration after %s', async reason => {
  const open = ref(false)
  const { container } = mount(() => [
    withDirectives(h('button', { onClick: () => { open.value = true } }, 'Settings'), [[tooltipDirective, 'Settings (Ctrl+,)', undefined, { instant: true }]]),
    h(AppDialog, { visible: open.value, hideFooter: true, 'onUpdate:visible': (value: boolean) => { open.value = value } }),
  ])
  const trigger = container.querySelector('button')!
  vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue(new DOMRect(16, 64, 100, 24))
  vi.spyOn(trigger, 'matches').mockReturnValue(true)
  trigger.dispatchEvent(new Event('pointerdown', { bubbles: true }))
  trigger.focus()
  trigger.click()
  await nextTick()
  await nextTick()
  expect(document.activeElement?.getAttribute('role')).toBe('dialog')

  const close = document.querySelector<HTMLButtonElement>('.dialog-close-btn')!
  press('Tab')
  if (reason === 'pointer close') {
    close.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    close.click()
  } else {
    close.focus()
    close.dispatchEvent(new KeyboardEvent('keyup', { key: 'Tab', bubbles: true }))
    open.value = false
  }
  await nextTick()
  expect(document.activeElement).toBe(trigger)
  expect(visibleTooltip()).toBeNull()
})

it.each([false, true])('promotes delayed hover to immediate keyboard focus (delegated: %s)', delegated => {
  const { button, rect } = mountTrigger({ delegated })
  vi.spyOn(button, 'matches').mockReturnValue(true)
  hover(button, delegated)
  vi.advanceTimersByTime(TOOLTIP_HOVER_DELAY_MS - 1)
  expect(visibleTooltip()).toBeNull()
  press('Tab')
  button.focus()
  expect(visibleTooltip()?.textContent).toBe('Tooltip')
  expect(rect).toHaveBeenCalledTimes(1)
  vi.advanceTimersByTime(1)
  expect(rect).toHaveBeenCalledTimes(1)
})

it('honors instant hover', () => {
  const { button } = mountTrigger({ modifiers: { instant: true } })
  hover(button)
  expect(visibleTooltip()?.textContent).toBe('Tooltip')
})

it('refreshes a visible tooltip and repositions it when its binding changes during hover', async () => {
  const text = ref('Downloading 5%')
  const { container } = mount(() => withDirectives(h('button'), [[tooltipDirective, text.value]]))
  const button = container.querySelector('button')!
  vi.spyOn(button, 'getBoundingClientRect').mockReturnValue(new DOMRect(400, 64, 32, 32))
  hover(button)
  vi.advanceTimersByTime(TOOLTIP_HOVER_DELAY_MS)
  const tooltip = visibleTooltip() as HTMLElement
  expect(tooltip.textContent).toBe('Downloading 5%')
  vi.spyOn(tooltip, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 240, 24))
  const originalLeft = tooltip.style.left
  text.value = 'Downloading v3.0.0 · 50% (1.0 MiB / 2.0 MiB)'
  await nextTick()
  expect(visibleTooltip()).toBe(tooltip)
  expect(tooltip.textContent).toBe(text.value)
  expect(tooltip.style.left).not.toBe(originalLeft)
})

it('suppresses a tooltip while text fits and rechecks size before showing', () => {
  const { button } = mountTrigger({ modifiers: { truncate: true } })
  setDimensions(button, { clientWidth: 100, scrollWidth: 101 })
  hover(button)
  expect(vi.getTimerCount()).toBe(0)

  setDimensions(button, { scrollWidth: 150 })
  hover(button)
  setDimensions(button, { scrollWidth: 100 })
  vi.advanceTimersByTime(TOOLTIP_HOVER_DELAY_MS)
  expect(visibleTooltip()).toBeNull()

  setDimensions(button, { scrollWidth: 150 })
  hover(button)
  vi.advanceTimersByTime(TOOLTIP_HOVER_DELAY_MS)
  expect(visibleTooltip()?.textContent).toBe('Tooltip')

  setDimensions(button, { scrollWidth: 100 })
  hover(button)
  expect(visibleTooltip()).toBeNull()
})

it.each(['truncate class', 'explicit marker', 'direct text child'])('detects overflow in a %s', kind => {
  const label = h('span', {
    class: kind === 'truncate class' ? 'truncate' : undefined,
    'data-tooltip-truncate': kind === 'explicit marker' ? '' : undefined,
  }, 'Long label')
  const { button } = mountTrigger({
    value: { text: 'Tooltip', truncate: true, instant: true },
    children: [kind === 'direct text child' ? label : h('span', [label])],
  })
  const child = button.querySelector('span:last-child')!
  const text = child.firstElementChild ?? child
  setDimensions(text, { clientHeight: 12, scrollHeight: 25 })
  hover(button)
  expect(visibleTooltip()?.textContent).toBe('Tooltip')
})

it('recognizes the delegated truncation attribute on nested hover targets', () => {
  const { button } = mountTrigger({ delegated: true, children: [h('span', { class: 'truncate' }, 'Label')] })
  const label = button.querySelector('span')!
  button.setAttribute('data-sb-tooltip-truncate', '')
  hover(label, true)
  expect(vi.getTimerCount()).toBe(0)

  setDimensions(label, { clientWidth: 10, scrollWidth: 40 })
  hover(label, true)
  vi.advanceTimersByTime(TOOLTIP_HOVER_DELAY_MS)
  expect(visibleTooltip()?.textContent).toBe('Tooltip')
})

it.each(['disconnected', 'inert', 'zero-size'])('discards a delayed tooltip when its anchor becomes %s', state => {
  const { button, container, rect } = mountTrigger()
  hover(button)
  if (state === 'disconnected') button.remove()
  else if (state === 'inert') container.setAttribute('inert', '')
  else rect.mockReturnValue(new DOMRect())
  vi.advanceTimersByTime(TOOLTIP_HOVER_DELAY_MS)
  expect(visibleTooltip()).toBeNull()
  expect(button.getAttribute('aria-describedby')).toBe('existing-description')
  expect(vi.getTimerCount()).toBe(0)
})

it('positions hover tooltips at the latest cursor coordinates before showing and uses the anchor for keyboard focus', () => {
  const { button, rect } = mountTrigger()
  rect.mockReturnValue(new DOMRect(40, 100, 320, 32))
  vi.spyOn(window, 'innerWidth', 'get').mockReturnValue(800)
  vi.spyOn(window, 'innerHeight', 'get').mockReturnValue(600)

  button.dispatchEvent(new MouseEvent('mouseenter', { clientX: 80, clientY: 116 }))
  window.dispatchEvent(new MouseEvent('mousemove', { clientX: 280, clientY: 120 }))
  vi.advanceTimersByTime(TOOLTIP_HOVER_DELAY_MS)

  const tooltip = visibleTooltip() as HTMLElement
  expect(tooltip.style.left).toBe('282px')
  expect(tooltip.style.top).toBe('108px')

  button.dispatchEvent(new MouseEvent('mouseleave'))
  expect(visibleTooltip()).toBeNull()

  vi.spyOn(button, 'matches').mockReturnValue(true)
  press('Tab')
  button.focus()
  const keyboardTooltip = visibleTooltip() as HTMLElement
  expect(keyboardTooltip.style.left).toBe('200px')
  expect(keyboardTooltip.style.top).toBe('92px')
})

it('clears directive and delegated hover timers and listeners when they are disposed', () => {
  const { button, unmount } = mountTrigger()
  hover(button)
  expect(vi.getTimerCount()).toBe(1)
  unmount()
  hover(button)
  expect(vi.getTimerCount()).toBe(0)

  const { button: delegated } = mountTrigger({ delegated: true })
  hover(delegated, true)
  expect(vi.getTimerCount()).toBe(1)
  stopTooltips()
  hover(delegated, true)
  expect(vi.getTimerCount()).toBe(0)
  expect(visibleTooltip()).toBeNull()
})
