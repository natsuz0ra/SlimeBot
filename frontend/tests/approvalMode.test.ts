import assert from 'node:assert/strict'
import test from 'node:test'
import { createPinia } from 'pinia'
import { createSSRApp } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { renderToString } from 'vue/server-renderer'
import { createServer } from 'vite'
import {
  getApprovalModeDescriptionKey,
  getApprovalModeLabelKey,
  getApprovalModeOptions,
  getApprovalModeTone,
} from '../src/utils/approvalMode'

test('getApprovalModeOptions returns the three supported modes in menu order', () => {
  assert.deepEqual(getApprovalModeOptions(), [
    {
      value: 'standard',
      labelKey: 'approvalModeStandard',
      descriptionKey: 'approvalModeStandardDesc',
      tone: 'safe',
    },
    {
      value: 'auto_review',
      labelKey: 'approvalModeAutoReview',
      descriptionKey: 'approvalModeAutoReviewDesc',
      tone: 'review',
    },
    {
      value: 'auto',
      labelKey: 'approvalModeAuto',
      descriptionKey: 'approvalModeAutoDesc',
      tone: 'auto',
    },
  ])
})

test('approval mode helpers fall back to standard for unknown values', () => {
  assert.equal(getApprovalModeLabelKey('auto_review'), 'approvalModeAutoReview')
  assert.equal(getApprovalModeLabelKey('auto'), 'approvalModeAuto')
  assert.equal(getApprovalModeDescriptionKey('auto_review'), 'approvalModeAutoReviewDesc')
  assert.equal(getApprovalModeDescriptionKey('auto'), 'approvalModeAutoDesc')
  assert.equal(getApprovalModeTone('auto_review'), 'review')
  assert.equal(getApprovalModeTone('auto'), 'auto')
  assert.equal(getApprovalModeLabelKey('unexpected'), 'approvalModeStandard')
  assert.equal(getApprovalModeDescriptionKey('unexpected'), 'approvalModeStandardDesc')
  assert.equal(getApprovalModeTone('unexpected'), 'safe')
})

test('switching approval mode saves silently and restores the previous mode with an error toast on failure', async t => {
  const server = await createServer({ server: { middlewareMode: true, ws: false }, appType: 'custom' })
  t.after(() => server.close())
  const { useHomeChatPage } = await server.ssrLoadModule('/src/composables/home/useHomeChatPage.ts') as typeof import('../src/composables/home/useHomeChatPage')
  const { settingAPI } = await server.ssrLoadModule('/src/api/settings.ts') as typeof import('../src/api/settings')
  const { toastState } = await server.ssrLoadModule('/src/composables/useToast.ts') as typeof import('../src/composables/useToast')
  const { i18n } = await server.ssrLoadModule('/src/i18n.ts') as typeof import('../src/i18n')
  const update = t.mock.method(settingAPI, 'update', async ({ approvalMode }) => {
    if (approvalMode === 'auto') throw new Error('settings update failed')
  })
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: () => null } })
  t.after(() => {
    if (storage) Object.defineProperty(globalThis, 'localStorage', storage)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  })

  let composer!: ReturnType<typeof useHomeChatPage>['composer']
  const app = createSSRApp({
    setup() {
      composer = useHomeChatPage().composer
      return () => null
    },
  })
  app.use(createPinia())
  app.use(createRouter({ history: createMemoryHistory(), routes: [] }))
  app.use(i18n)
  await renderToString(app)

  await composer.onApprovalModeChange('auto_review')
  assert.equal(composer.approvalMode, 'auto_review')
  assert.deepEqual(toastState.items, [])

  await composer.onApprovalModeChange('auto')
  assert.equal(composer.approvalMode, 'auto_review')
  assert.deepEqual(update.mock.calls.map(call => call.arguments), [[{ approvalMode: 'auto_review' }], [{ approvalMode: 'auto' }]])
  assert.deepEqual(toastState.items.map(({ type, message }) => ({ type, message })), [
    { type: 'error', message: i18n.global.t('approvalModeSaveFailed') },
  ])
})
