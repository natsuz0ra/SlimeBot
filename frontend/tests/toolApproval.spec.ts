import { expect, it } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import type { ToolCallItem } from '../src/api/chat'
import ToolCallCard from '../src/components/chat/ToolCallCard.vue'
import ToolCallInline from '../src/components/chat/ToolCallInline.vue'
import { i18n } from '../src/i18n'

for (const [name, component] of [['card', ToolCallCard], ['inline', ToolCallInline]] as const) {
  for (const locale of ['zh-CN', 'en-US'] as const) {
    it(name + ' shows the explanation, command and escalation in ' + locale, async () => {
      const item = reactive<ToolCallItem>({
        toolCallId: 'test', toolName: 'exec', command: 'run', requiresApproval: true,
        params: { command: 'touch report', reason: 'Read the report' },
        status: 'reviewing', reviewStatus: 'reviewing',
      })
      const root = document.createElement('div')
      const app = createApp({ render: () => h(component, { item }) })
      i18n.global.locale.value = locale
      app.use(i18n).directive('tooltip', {}).mount(root)
      try {
        expect(root.textContent).toContain(i18n.global.t('toolCallReviewing'))
        expect(root.querySelector('[role="alert"]')).toBeNull()
        Object.assign(item, {
          status: 'pending', reviewStatus: 'needs_user', reviewRisk: 'high', reviewReason: 'Creates a file',
        })
        await nextTick()
        expect(root.textContent).toContain(i18n.global.t('toolCallIntent'))
        expect(root.textContent).toMatch(/Read the report.*touch report.*Creates a file/s)
        const warning = root.querySelector('[role="alert"]')!
        expect(warning.textContent).toContain(i18n.global.t('toolReviewEscalated'))
        expect(warning.textContent).toContain('high')
        expect(warning.classList.contains('severe')).toBe(true)
        expect(warning.nextElementSibling?.querySelectorAll('button')).toHaveLength(2)
        item.status = 'executing'
        // The inline details stay mounted until the collapse transition finishes.
        await expect.poll(() => root.querySelector('[role="alert"]')).toBeNull()
      } finally {
        app.unmount()
        i18n.global.locale.value = 'zh-CN'
      }
    })
  }
}
