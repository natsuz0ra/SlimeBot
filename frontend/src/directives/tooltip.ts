import type { DirectiveBinding, ObjectDirective } from 'vue'
import {
  computeTooltipPosition,
  normalizeTooltipBinding,
  TOOLTIP_HOVER_DELAY_MS,
  type TooltipBinding,
  type TooltipConfig,
} from '../utils/tooltip'

interface TooltipTarget {
  anchor: Element
  config: TooltipConfig | null
  cleanup: () => void
}

const tooltipId = 'sb-tooltip'
const targets = new WeakMap<Element, TooltipTarget>()
let tooltip: HTMLDivElement | undefined
let active: TooltipTarget | undefined
let timer: number | undefined

function getTooltip() {
  if (!tooltip) {
    tooltip = document.createElement('div')
    tooltip.id = tooltipId
    tooltip.className = 'sb-tooltip'
    tooltip.setAttribute('role', 'tooltip')
    document.body.append(tooltip)
  }
  return tooltip
}

function updateDescription(anchor: Element, visible: boolean) {
  const ids = (anchor.getAttribute('aria-describedby') ?? '').split(/\s+/).filter(id => id && id !== tooltipId)
  if (visible) ids.push(tooltipId)
  if (ids.length) anchor.setAttribute('aria-describedby', ids.join(' '))
  else anchor.removeAttribute('aria-describedby')
}

function show() {
  timer = undefined
  if (!active?.config || !active.anchor.isConnected) {
    hide()
    return
  }

  const { anchor, config } = active
  const element = getTooltip()
  element.textContent = config.text
  const { left, top } = computeTooltipPosition(
    anchor.getBoundingClientRect(),
    element.getBoundingClientRect(),
    { width: window.innerWidth, height: window.innerHeight },
    config.placement,
  )
  element.style.left = `${left}px`
  element.style.top = `${top}px`
  element.classList.add('is-visible')
  updateDescription(anchor, true)
}

function onKeyDown(event: KeyboardEvent) {
  if (event.key === 'Escape') hide()
}

function hide() {
  if (!active) return
  window.clearTimeout(timer)
  timer = undefined
  tooltip?.classList.remove('is-visible')
  updateDescription(active.anchor, false)
  active = undefined
  window.removeEventListener('pointerdown', hide, true)
  window.removeEventListener('click', hide, true)
  window.removeEventListener('scroll', hide, true)
  window.removeEventListener('resize', hide)
  window.removeEventListener('keydown', onKeyDown, true)
}

function activate(target: TooltipTarget, immediate: boolean) {
  if (!target.config) return
  if (target === active && timer === undefined) return
  hide()
  active = target
  window.addEventListener('pointerdown', hide, true)
  window.addEventListener('click', hide, true)
  window.addEventListener('scroll', hide, true)
  window.addEventListener('resize', hide)
  window.addEventListener('keydown', onKeyDown, true)
  if (immediate || target.config.instant) show()
  else timer = window.setTimeout(show, TOOLTIP_HOVER_DELAY_MS)
}

function syncTarget(element: Element, binding: DirectiveBinding<TooltipBinding>) {
  element.removeAttribute('title')
  const anchor = binding.arg === 'parent' ? element.parentElement ?? element : element
  const options = normalizeTooltipBinding(binding.value)
  const config = options && { ...options, instant: options.instant || Boolean(binding.modifiers.instant) }
  let target = targets.get(element)
  if (target && target.anchor !== anchor) {
    target.cleanup()
    target = undefined
  }
  if (target) {
    const previous = target.config
    target.config = config
    if (active !== target) return
    if (!config) hide()
    else if (timer === undefined && (config.text !== previous?.text || config.placement !== previous.placement)) show()
    return
  }

  const onHover = () => activate(entry, false)
  const onFocus = () => activate(entry, true)
  const onLeave = () => { if (active === entry) hide() }
  const entry: TooltipTarget = {
    anchor,
    config,
    cleanup() {
      onLeave()
      anchor.removeEventListener('mouseenter', onHover)
      anchor.removeEventListener('mouseleave', onLeave)
      anchor.removeEventListener('focus', onFocus)
      anchor.removeEventListener('blur', onLeave)
      targets.delete(element)
    },
  }
  targets.set(element, entry)
  anchor.addEventListener('mouseenter', onHover)
  anchor.addEventListener('mouseleave', onLeave)
  anchor.addEventListener('focus', onFocus)
  anchor.addEventListener('blur', onLeave)
}

function delegatedAnchor(event: Event) {
  const target = event.target instanceof Element ? event.target : null
  return target?.closest<HTMLElement>('[data-sb-tooltip]') ?? undefined
}

function remainsInside(anchor: HTMLElement, related: EventTarget | null) {
  return related instanceof Node && anchor.contains(related)
}

function showDelegatedTooltip(event: MouseEvent | FocusEvent, immediate: boolean) {
  const anchor = delegatedAnchor(event)
  if (!anchor || anchor === active?.anchor || remainsInside(anchor, event.relatedTarget)) return
  const config = normalizeTooltipBinding(anchor.dataset.sbTooltip)
  if (!config) return
  activate({ anchor, config, cleanup() {} }, immediate)
}

function hideDelegatedTooltip(event: MouseEvent | FocusEvent) {
  const anchor = delegatedAnchor(event)
  if (!anchor || anchor !== active?.anchor || remainsInside(anchor, event.relatedTarget)) return
  hide()
}

let delegatedInitialized = false

export function initializeDelegatedTooltips() {
  if (delegatedInitialized) return
  delegatedInitialized = true
  document.addEventListener('pointerover', event => showDelegatedTooltip(event, false))
  document.addEventListener('pointerout', hideDelegatedTooltip)
  document.addEventListener('focusin', event => showDelegatedTooltip(event, true))
  document.addEventListener('focusout', hideDelegatedTooltip)
}

export const tooltipDirective: ObjectDirective<Element, TooltipBinding> = {
  mounted: syncTarget,
  updated: syncTarget,
  beforeUnmount(element) {
    targets.get(element)?.cleanup()
  },
}
