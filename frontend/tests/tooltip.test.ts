import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { h, type DirectiveBinding } from 'vue'
import { parse } from 'vue/compiler-sfc'
import { tooltipDirective } from '../src/directives/tooltip.ts'
import { computeTooltipPosition, normalizeTooltipBinding, TOOLTIP_HOVER_DELAY_MS, type TooltipBinding } from '../src/utils/tooltip.ts'

test('normalizes strings and options and keeps line breaks', () => {
  assert.deepEqual(normalizeTooltipBinding('  First line\nSecond line  '), {
    text: 'First line\nSecond line', instant: false, placement: 'top',
  })
  assert.deepEqual(normalizeTooltipBinding({ text: ' Help ', instant: true, placement: 'right' }), {
    text: 'Help', instant: true, placement: 'right',
  })
  assert.deepEqual(normalizeTooltipBinding({ text: 'Help' }), { text: 'Help', instant: false, placement: 'top' })
})

test('ignores missing and whitespace-only tooltip values', () => {
  for (const value of [null, undefined, '', ' \n\t ', {}, { text: ' ' }]) {
    assert.equal(normalizeTooltipBinding(value), null)
  }
})

const viewport = { width: 300, height: 200 }
const tooltip = { width: 100, height: 40 }
const anchor = { left: 130, right: 170, top: 80, bottom: 100 }

test('tooltip waits 500 ms on hover and opens immediately on focus or instant hover', t => {
  const trigger = Object.assign(new EventTarget(), {
    isConnected: true,
    getBoundingClientRect: () => anchor,
    getAttribute: () => null,
    setAttribute: () => {},
    removeAttribute: () => {},
  }) as unknown as HTMLElement
  const setTimeout = t.mock.fn((_show: () => void, _delay: number) => 1)
  const clearTimeout = t.mock.fn()
  const show = t.mock.fn()
  const fakeWindow = Object.assign(new EventTarget(), { setTimeout, clearTimeout, innerWidth: 300, innerHeight: 200 })
  const fakeDocument = { body: { append() {} }, createElement: () => ({
    getBoundingClientRect: () => tooltip, classList: { add: show, remove() {} }, style: {}, setAttribute() {},
  }) }
  const previousWindow = globalThis.window
  const previousDocument = globalThis.document
  const binding = { value: 'Help', modifiers: {} } as DirectiveBinding<TooltipBinding>
  const vnode = h('button')
  Object.assign(globalThis, { window: fakeWindow, document: fakeDocument })
  t.after(() => {
    tooltipDirective.beforeUnmount?.(trigger, binding, vnode, null)
    Object.assign(globalThis, { window: previousWindow, document: previousDocument })
  })

  tooltipDirective.mounted?.(trigger, binding, vnode, null)
  trigger.dispatchEvent(new Event('mouseenter'))
  assert.equal(TOOLTIP_HOVER_DELAY_MS, 500)
  assert.equal(setTimeout.mock.calls[0]?.arguments[1], TOOLTIP_HOVER_DELAY_MS)
  assert.equal(show.mock.callCount(), 0)

  trigger.dispatchEvent(new Event('focus'))
  assert.equal(clearTimeout.mock.calls[0]?.arguments[0], 1)
  assert.equal(show.mock.callCount(), 1)
  trigger.dispatchEvent(new Event('blur'))

  tooltipDirective.updated?.(trigger, { ...binding, modifiers: { instant: true } }, vnode, vnode)
  trigger.dispatchEvent(new Event('mouseenter'))
  assert.equal(show.mock.callCount(), 2)
  assert.equal(setTimeout.mock.callCount(), 1)
})

test('positions on each requested side and defaults to top', () => {
  assert.deepEqual(computeTooltipPosition(anchor, tooltip, viewport), { left: 100, top: 32 })
  assert.deepEqual(computeTooltipPosition(anchor, tooltip, viewport, 'top'), { left: 100, top: 32 })
  assert.deepEqual(computeTooltipPosition(anchor, tooltip, viewport, 'bottom'), { left: 100, top: 108 })
  assert.deepEqual(computeTooltipPosition(anchor, tooltip, viewport, 'left'), { left: 22, top: 70 })
  assert.deepEqual(computeTooltipPosition(anchor, tooltip, viewport, 'right'), { left: 178, top: 70 })
})

test('flips each placement near the viewport edge', () => {
  assert.deepEqual(computeTooltipPosition({ ...anchor, top: 10, bottom: 30 }, tooltip, viewport, 'top'), { left: 100, top: 38 })
  assert.deepEqual(computeTooltipPosition({ ...anchor, top: 170, bottom: 190 }, tooltip, viewport, 'bottom'), { left: 100, top: 122 })
  assert.deepEqual(computeTooltipPosition({ ...anchor, left: 5, right: 45 }, tooltip, viewport, 'left'), { left: 53, top: 70 })
  assert.deepEqual(computeTooltipPosition({ ...anchor, left: 255, right: 295 }, tooltip, viewport, 'right'), { left: 147, top: 70 })
})

test('clamps to the eight-pixel margin when centered text would clip or neither side fits', () => {
  assert.deepEqual(computeTooltipPosition({ ...anchor, left: 0, right: 20 }, tooltip, viewport), { left: 8, top: 32 })
  assert.deepEqual(computeTooltipPosition({ ...anchor, left: 280, right: 300 }, tooltip, viewport), { left: 192, top: 32 })
  assert.deepEqual(computeTooltipPosition({ ...anchor, top: 190, bottom: 210 }, tooltip, viewport, 'left'), { left: 22, top: 152 })
  assert.deepEqual(computeTooltipPosition({ left: 35, right: 45, top: 25, bottom: 35 }, tooltip, { width: 130, height: 80 }), { left: 8, top: 32 })
})

const src = fileURLToPath(new URL('../src', import.meta.url))
const readSource = (path: string) => readFileSync(join(src, path), 'utf8')

test('desktop tooltip triggers and the shared layer use the approval menu theme', () => {
  assert.match(readSource('main.ts'), /app\.directive\('tooltip', tooltipDirective\)/)
  assert.match(readSource('main.ts'), /initializeDelegatedTooltips\(\)/)
  assert.match(readSource('directives/tooltip.ts'), /closest<HTMLElement>\('\[data-sb-tooltip\]'\)/)
  const css = readSource('styles/base.css').match(/\.sb-tooltip\s*\{([^}]+)\}/)?.[1] ?? ''
  for (const rule of ['background: var(--menu-bg)', 'border: 1px solid var(--menu-border)',
    'box-shadow: var(--menu-shadow)', 'color: var(--text-primary)', 'border-radius: 8px',
    'padding: 6px 10px', 'font-size: 12px', 'line-height: 1.45']) {
    assert.ok(css.includes(rule), `Missing CSS rule: ${rule}`)
  }
  assert.match(readSource('components/chat/ComposerModelMenu.vue'), /v-tooltip\.instant="t\(option\.descriptionKey\)"/)
  assert.match(readSource('components/chat/ChatComposer.vue'), /v-tooltip="`\$\{t\('uploadAttachLabel'\)\}\\n\$\{t\('uploadDropHint'\)\}`"/)
  assert.match(readSource('components/ui/TruncationTooltip.vue'), /v-tooltip:\[tooltipAnchor\]="overflow \? text : undefined"/)
  assert.match(readSource('components/chat/QuestionAnswerDrawer.vue'), /v-tooltip\.instant="q\.option_descriptions\[oi\]"/)
  assert.match(readSource('components/settings/SettingsMemoryTab.vue'), /v-tooltip\.instant="t\('memoryLongTermHelp'\)"/)
})

test('desktop templates keep dialog headings while retiring native and legacy black tooltips', () => {
  for (const path of readdirSync(src, { recursive: true })) {
    if (!/\.(vue|css)$/.test(path)) continue
    const source = readSource(path)
    assert.doesNotMatch(source, /bg-black\/78|rgba\(0,\s*0,\s*0,\s*0\.78\)/, path)
    if (!path.endsWith('.vue')) continue

    const template = parse(source, { filename: path }).descriptor.template?.content ?? ''
    // Dialog titles and iframe titles are accessible names for their content.
    assert.doesNotMatch(template.replace(/<(?:AppDialog|iframe)\b[^>]*>/g, ''), /\s(?:v-bind:|:)?title\s*=/, path)
  }
})
