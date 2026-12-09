import { createPinia, disposePinia } from 'pinia'
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type VNode } from 'vue'
import { updateAPI } from '../src/api/update'
import UpdateInstallDialog from '../src/components/settings/UpdateInstallDialog.vue'
import LoadingSpinner from '../src/components/ui/LoadingSpinner.vue'
import { i18n } from '../src/i18n'
import { useChatStore } from '../src/stores/chat'
import type { UpdateJobStatus } from '../src/types/update'
import { normalizeUpdateJob } from '../src/utils/updateStatus'
import '../src/styles/variables.css'

let unmount: (() => void) | undefined

afterEach(() => {
  unmount?.()
  unmount = undefined
  document.documentElement.classList.remove('dark')
  i18n.global.locale.value = 'zh-CN'
  vi.restoreAllMocks()
})

function mount(render: () => VNode) {
  const container = document.createElement('div')
  document.body.append(container)
  const pinia = createPinia()
  const app = createApp({ render }).use(pinia).use(i18n)
  app.mount(container)
  unmount = () => {
    app.unmount()
    container.remove()
    disposePinia(pinia)
  }
  return { container, store: useChatStore(pinia) }
}

it('uses the brand color token by default and inherits color with the current tone', () => {
  const { container } = mount(() =>
    h('div', [
      h(LoadingSpinner),
      h('button', { style: { color: '#123456' } }, [
        h(LoadingSpinner, { tone: 'current' }),
      ]),
    ]),
  )
  const [accent, current] = container.querySelectorAll('svg')
  expect(getComputedStyle(accent!).color).toBe('var(--sb-brand)')
  expect(getComputedStyle(current!).color).toBe('rgb(18, 52, 86)')
  expect(current!.getAttribute('stroke')).toBe('currentColor')
})

it.each(['light', 'dark'])('shows a white spinner on the disabled update button in the %s theme until restart is cancelled', async theme => {
  document.documentElement.classList.toggle('dark', theme === 'dark')
  i18n.global.locale.value = 'en-US'
  const job = Promise.withResolvers<UpdateJobStatus>()
  const apply = vi.spyOn(updateAPI, 'apply').mockReturnValue(job.promise)
  const { store } = mount(() =>
    h(UpdateInstallDialog, { visible: true, current: '2.2.4', latest: '2.3.0' }),
  )
  const confirm = document.querySelector<HTMLButtonElement>('.install-primary')!

  expect(confirm.disabled).toBe(false)
  expect(confirm.querySelector('svg')).toBeNull()
  confirm.click()
  await nextTick()

  expect(apply).toHaveBeenCalledExactlyOnceWith('2.3.0', true)
  expect(confirm.disabled).toBe(true)
  expect(confirm.getAttribute('aria-busy')).toBe('true')
  expect(confirm.textContent).toContain('Starting installer')
  const spinner = confirm.querySelector('svg')!
  expect(spinner.getAttribute('stroke')).toBe('currentColor')
  expect(getComputedStyle(spinner).color).toBe('rgb(255, 255, 255)')

  job.resolve(normalizeUpdateJob({ phase: 'restarting' }))
  await job.promise
  await nextTick()
  expect(confirm.querySelector('svg')).toBe(spinner)

  store.setAppClosing(false)
  await nextTick()
  expect(confirm.disabled).toBe(false)
  expect(confirm.getAttribute('aria-busy')).toBe('false')
  expect(confirm.querySelector('svg')).toBeNull()
  expect(document.querySelector('[role="alert"]')?.textContent).toBe('Failed to start update.')
})
