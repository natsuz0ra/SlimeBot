import { createPinia, disposePinia } from 'pinia'
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, onMounted, ref, type VNode } from 'vue'
import { settingAPI } from '../src/api/settings'
import { updateAPI } from '../src/api/update'
import { useUpdateNotice } from '../src/composables/useUpdateNotice'
import HomeSidebar from '../src/components/home/HomeSidebar.vue'
import SettingsUpdateTab from '../src/components/settings/SettingsUpdateTab.vue'
import UpdateInstallDialog from '../src/components/settings/UpdateInstallDialog.vue'
import AppDialog from '../src/components/ui/AppDialog.vue'
import LoadingSpinner from '../src/components/ui/LoadingSpinner.vue'
import { i18n } from '../src/i18n'
import { useChatStore } from '../src/stores/chat'
import type { UpdateJobStatus, UpdatePhase } from '../src/types/update'
import { normalizeUpdateCheck, normalizeUpdateJob, quickUpdateAction } from '../src/utils/updateStatus'
import '../src/styles/variables.css'

let unmount: (() => void) | undefined

afterEach(() => {
  unmount?.()
  unmount = undefined
  document.documentElement.classList.remove('dark')
  i18n.global.locale.value = 'zh-CN'
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

function mount(render: () => VNode) {
  const container = document.createElement('div')
  document.body.append(container)
  const pinia = createPinia()
  const app = createApp({ render }).use(pinia).use(i18n).directive('tooltip', {})
  app.mount(container)
  unmount = () => {
    app.unmount()
    container.remove()
    disposePinia(pinia)
  }
  return { container, store: useChatStore(pinia) }
}

it('checks every ten minutes, shares a pending check and stops when the last consumer unmounts', async () => {
  vi.useFakeTimers()
  const interval = 10 * 60 * 1000
  const available = normalizeUpdateCheck({ latest: 'v3.0.0', updateAvailable: true })
  const pending = Promise.withResolvers<typeof available>()
  const updateCheck = vi.fn().mockReturnValueOnce(pending.promise)
    .mockRejectedValueOnce(new Error('offline')).mockResolvedValue(available)
  const updateJob = vi.fn().mockResolvedValue({ phase: 'idle' })
  vi.stubGlobal('slimebotDesktop', { updateCheck, updateJob })
  let notice!: ReturnType<typeof useUpdateNotice>
  mount(() => h({
    setup() {
      notice = useUpdateNotice()
      notice.setUpdateCheckResult(null)
      notice.setUpdateJob(normalizeUpdateJob(null))
      onMounted(() => { void notice.checkForUpdate() })
      return () => null
    },
  }))

  await vi.advanceTimersByTimeAsync(interval - 1)
  const manual = updateAPI.check(true)
  expect(updateCheck).toHaveBeenCalledExactlyOnceWith(false)
  pending.resolve(available)
  await manual
  expect(notice.latestVersion.value).toBe(available.latest)
  await vi.advanceTimersByTimeAsync(1)
  expect(updateCheck).toHaveBeenCalledTimes(2)
  expect(notice.latestVersion.value).toBe(available.latest)
  await vi.advanceTimersByTimeAsync(interval)
  expect(updateCheck).toHaveBeenCalledTimes(3)

  const late = Promise.withResolvers<typeof available>()
  updateCheck.mockReturnValueOnce(late.promise)
  await vi.advanceTimersByTimeAsync(interval)
  unmount?.()
  unmount = undefined
  const jobs = updateJob.mock.calls.length
  late.resolve(normalizeUpdateCheck(null))
  await vi.advanceTimersByTimeAsync(interval)
  expect(updateJob).toHaveBeenCalledTimes(jobs)
  expect(notice.latestVersion.value).toBe(available.latest)
  notice.setUpdateCheckResult(null)
})

it('restores an active job at startup and keeps the sidebar and settings synchronized with one poller', async () => {
  vi.useFakeTimers()
  i18n.global.locale.value = 'en-US'
  vi.spyOn(settingAPI, 'get').mockRejectedValue(new Error('offline'))
  const target = 'v3.0.0'
  const backendJob = ref<Partial<UpdateJobStatus>>({ phase: 'checking', target })
  const updateJob = vi.fn(async () => backendJob.value)
  const updateCheck = vi.fn()
  vi.stubGlobal('slimebotDesktop', { updateJob, updateCheck })
  const showSettings = ref(false)
  const action = vi.fn()
  let notice!: ReturnType<typeof useUpdateNotice>
  const { container } = mount(() => h({
    setup() {
      notice = useUpdateNotice()
      notice.setUpdateCheckResult(null)
      notice.setUpdateJob(normalizeUpdateJob(null))
      onMounted(() => { void notice.checkForUpdate() })
      return () => h('div', [
        h(HomeSidebar, {
          sessions: [], isDark: false, hasUpdateNotice: notice.hasUnreadUpdate.value,
          updateJob: notice.updateJob.value, setSidebarListRef: () => {},
          onQuickUpdate: () => action(quickUpdateAction(notice.checkResult.value, notice.updateJob.value.phase)),
        }),
        showSettings.value ? h(SettingsUpdateTab) : null,
      ])
    },
  }))
  await vi.advanceTimersByTimeAsync(0)
  expect(updateJob).toHaveBeenCalledTimes(1)
  expect(updateCheck).not.toHaveBeenCalled()
  const button = container.querySelector<HTMLButtonElement>('.sidebar-quick-update-btn')!
  expect(button.getAttribute('aria-label')).toBe('Checking for updates…')
  expect(button.querySelector('.sidebar-update-ring-indeterminate')).not.toBeNull()
  button.click()
  expect(action).toHaveBeenLastCalledWith('settings')
  showSettings.value = true
  await vi.advanceTimersByTimeAsync(0)
  expect(updateJob).toHaveBeenCalledTimes(2)

  backendJob.value = { phase: 'downloading', target, downloadedBytes: 1024 }
  await vi.advanceTimersByTimeAsync(1499)
  expect(updateJob).toHaveBeenCalledTimes(2)
  await vi.advanceTimersByTimeAsync(1)
  expect(updateJob).toHaveBeenCalledTimes(3)
  expect(button.getAttribute('aria-label')).toBe('Downloading v3.0.0 (1.0 KiB downloaded)')
  expect(container.querySelector('.update-progress-label')?.textContent).toContain('1.0 KiB downloaded')

  backendJob.value = { ...backendJob.value, totalBytes: 4096, progressPercent: 25 }
  await vi.advanceTimersByTimeAsync(1500)
  expect(updateJob).toHaveBeenCalledTimes(4)
  expect(button.getAttribute('aria-label')).toBe('Downloading v3.0.0 · 25% (1.0 KiB / 4.0 KiB)')
  expect(button.querySelector('.sidebar-update-ring-arc')?.getAttribute('stroke-dasharray')).toBe('25 100')
  expect(container.querySelector('.update-progress-label')?.textContent).toContain('25%')

  backendJob.value = { phase: 'ready', target }
  await vi.advanceTimersByTimeAsync(1500)
  expect(button.getAttribute('aria-label')).toBe('v3.0.0 ready, click to install and restart')
  expect(container.querySelector('.update-btn-primary')?.textContent).toContain('Install and Restart')
  button.click()
  expect(action).toHaveBeenLastCalledWith('install')
  await vi.advanceTimersByTimeAsync(1500)
  expect(updateJob).toHaveBeenCalledTimes(5)

  backendJob.value = { phase: 'restarting', target }
  notice.setUpdateJob(normalizeUpdateJob({ phase: 'installing', target }))
  await nextTick()
  expect(button.disabled).toBe(true)
  expect(button.getAttribute('aria-label')).toBe('Installing v3.0.0, restarting soon…')
  button.click()
  expect(action).toHaveBeenCalledTimes(2)
  await vi.advanceTimersByTimeAsync(1500)
  expect(notice.updateJob.value.phase).toBe('restarting')
  backendJob.value = { phase: 'failed', target, error: 'Download interrupted' }
  await vi.advanceTimersByTimeAsync(1500)
  expect(button.getAttribute('aria-label')).toContain('Update download failed')
  expect(container.querySelector('.update-progress-label')?.textContent).toContain('Download interrupted')
  button.click()
  expect(action).toHaveBeenLastCalledWith('settings')
  await vi.advanceTimersByTimeAsync(1500)
  expect(updateJob).toHaveBeenCalledTimes(7)
})

it.each<[UpdatePhase, string]>([
  ['idle', 'download'], ['checking', 'settings'], ['downloading', 'settings'], ['ready', 'install'],
  ['installing', 'none'], ['restarting', 'none'], ['failed', 'settings'],
])('routes a quick update click in the %s phase to %s', (phase, action) => {
  const available = normalizeUpdateCheck({ latest: 'v3.0.0', canApply: true, updateAvailable: true })
  expect(quickUpdateAction(available, phase)).toBe(action)
  expect(quickUpdateAction({ ...available, canApply: false }, 'idle')).toBe('settings')
})

it('starts a single desktop download, acknowledges the notice and ignores a stale status request', async () => {
  vi.useFakeTimers()
  const apply = vi.fn().mockResolvedValue({ phase: 'downloading', target: 'v3.0.0' })
  const status = Promise.withResolvers<Partial<UpdateJobStatus>>()
  vi.stubGlobal('slimebotDesktop', { updateApply: apply, updateJob: () => status.promise })
  let notice!: ReturnType<typeof useUpdateNotice>
  mount(() => h({
    setup() {
      notice = useUpdateNotice()
      notice.setUpdateJob(normalizeUpdateJob(null))
      notice.setUpdateCheckResult(normalizeUpdateCheck({ latest: 'v3.0.0', updateAvailable: true, canApply: true }))
      return () => null
    },
  }))
  const staleJob = notice.refreshUpdateJob()
  expect(notice.hasUnreadUpdate.value).toBe(true)
  notice.markUpdateNoticeRead()
  const download = notice.startBackgroundDownload('v3.0.0')
  expect(notice.startBackgroundDownload('v3.0.0')).toBe(download)
  await download
  expect(apply).toHaveBeenCalledExactlyOnceWith(undefined)
  expect(notice.hasUnreadUpdate.value).toBe(false)
  status.resolve({ phase: 'idle' })
  expect(await staleJob).toMatchObject({ phase: 'downloading', target: 'v3.0.0' })
})

it('keeps the AppDialog close control in place while disabling its click', async () => {
  const closeDisabled = ref(true)
  const onCancel = vi.fn()
  mount(() => h(AppDialog, { visible: true, closeDisabled: closeDisabled.value, onCancel }))
  const close = document.querySelector<HTMLButtonElement>('.dialog-close-btn')!
  expect(close.disabled).toBe(true)
  close.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  expect(onCancel).not.toHaveBeenCalled()
  closeDisabled.value = false
  await nextTick()
  expect(document.querySelector('.dialog-close-btn')).toBe(close)
  close.click()
  expect(onCancel).toHaveBeenCalledOnce()
})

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
  const close = document.querySelector<HTMLButtonElement>('.dialog-close-btn')!

  expect(confirm.disabled).toBe(false)
  expect(close.disabled).toBe(false)
  expect(confirm.querySelector('svg')).toBeNull()
  confirm.click()
  await nextTick()

  expect(apply).toHaveBeenCalledExactlyOnceWith('2.3.0', true)
  expect(confirm.disabled).toBe(true)
  expect(document.querySelector('.dialog-close-btn')).toBe(close)
  expect(close.disabled).toBe(true)
  expect(confirm.getAttribute('aria-busy')).toBe('true')
  expect(confirm.textContent).toContain('Starting installer')
  const spinner = confirm.querySelector('svg')!
  expect(spinner.getAttribute('stroke')).toBe('currentColor')
  expect(getComputedStyle(spinner).color).toBe('rgb(255, 255, 255)')

  job.resolve(normalizeUpdateJob({ phase: 'restarting' }))
  await job.promise
  await nextTick()
  expect(confirm.querySelector('svg')).toBe(spinner)
  expect(close.disabled).toBe(true)

  store.setAppClosing(false)
  await nextTick()
  expect(confirm.disabled).toBe(false)
  expect(close.disabled).toBe(false)
  expect(confirm.getAttribute('aria-busy')).toBe('false')
  expect(confirm.querySelector('svg')).toBeNull()
  expect(document.querySelector('[role="alert"]')?.textContent).toBe('Failed to start update.')
})
