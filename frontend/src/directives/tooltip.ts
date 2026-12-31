import type { DirectiveBinding, ObjectDirective } from 'vue'
import {
  computeTooltipPosition,
  isTooltipTargetTruncated,
  normalizeTooltipBinding,
  resolveTooltipAnchor,
  TOOLTIP_HOVER_DELAY_MS,
  type TooltipBinding,
  type TooltipConfig,
  type TooltipPoint,
} from '../utils/tooltip'

interface TooltipTarget {
  anchor: Element
  config: TooltipConfig | null
  pointer?: TooltipPoint
}

const tooltipId = 'sb-tooltip'
const targets = new WeakMap<Element, TooltipTarget & { cleanup: () => void }>()
const navigationKeys = new Set(['Tab', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End'])
let tooltip: HTMLDivElement | undefined
let active: TooltipTarget | undefined
let timer: number | undefined
let keyboardNavigating = false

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

function onPointerMove(event: MouseEvent) {
  if (active && timer !== undefined) {
    active.pointer = { x: event.clientX, y: event.clientY }
  }
}

function show() {
  timer = undefined
  window.removeEventListener('mousemove', onPointerMove, true)
  if (!active?.config || !active.anchor.isConnected || active.anchor.closest('[inert]')) {
    hide()
    return
  }

  const { anchor, config, pointer } = active
  const rect = anchor.getBoundingClientRect()
  if ((rect.width === 0 && rect.height === 0) || (config.truncate && !isTooltipTargetTruncated(anchor))) {
    hide()
    return
  }

  const element = getTooltip()
  element.textContent = config.text
  const { left, top } = computeTooltipPosition(
    resolveTooltipAnchor(rect, pointer),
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
  keyboardNavigating = navigationKeys.has(event.key)
    && !event.altKey && !event.ctrlKey && !event.metaKey
    && (!event.shiftKey || event.key === 'Tab')
  if (event.key === 'Escape') hide()
}

function onKeyUp(event: KeyboardEvent) {
  // Focus restored after the navigation key is released may come from a dialog.
  if (navigationKeys.has(event.key)) keyboardNavigating = false
}

function dismissAndResetNavigation() {
  keyboardNavigating = false
  hide()
}

function onVisibilityChange() {
  if (document.hidden) dismissAndResetNavigation()
}

function isKeyboardFocus(anchor: Element): boolean {
  if (!keyboardNavigating) return false
  try {
    return anchor.matches(':focus-visible')
  } catch {
    return true
  }
}

function hide() {
  if (timer !== undefined) window.clearTimeout(timer)
  timer = undefined
  window.removeEventListener('mousemove', onPointerMove, true)
  if (!active) return
  tooltip?.classList.remove('is-visible')
  updateDescription(active.anchor, false)
  active = undefined
  window.removeEventListener('click', hide, true)
  window.removeEventListener('scroll', hide, true)
  window.removeEventListener('resize', hide)
}

function activate(target: TooltipTarget, immediate: boolean, pointer?: TooltipPoint) {
  const { anchor, config } = target
  if (!config || (config.truncate && !isTooltipTargetTruncated(anchor))) {
    if (active === target) hide()
    return
  }
  if (target === active && (timer === undefined || !immediate)) {
    if (pointer) target.pointer = pointer
    return
  }
  hide()
  target.pointer = pointer
  active = target
  window.addEventListener('click', hide, true)
  window.addEventListener('scroll', hide, true)
  window.addEventListener('resize', hide)
  if (immediate || config.instant) show()
  else {
    window.addEventListener('mousemove', onPointerMove, { capture: true, passive: true })
    timer = window.setTimeout(show, TOOLTIP_HOVER_DELAY_MS)
  }
}

function syncTarget(element: Element, binding: DirectiveBinding<TooltipBinding>) {
  element.removeAttribute('title')
  const anchor = binding.arg === 'parent' ? element.parentElement ?? element : element
  const options = normalizeTooltipBinding(binding.value)
  const config = options && {
    ...options,
    instant: options.instant || Boolean(binding.modifiers.instant),
    truncate: options.truncate || Boolean(binding.modifiers.truncate),
  }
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
    else if (timer === undefined && (config.truncate || config.text !== previous?.text || config.placement !== previous.placement)) show()
    return
  }

  const onHover = (event: Event) => {
    const pointer = event instanceof MouseEvent ? { x: event.clientX, y: event.clientY } : undefined
    activate(entry, false, pointer)
  }
  const onFocus = () => { if (isKeyboardFocus(anchor)) activate(entry, true) }
  const onLeave = () => { if (active === entry) hide() }
  const entry = {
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
  if (!anchor || remainsInside(anchor, event.relatedTarget) || (immediate && !isKeyboardFocus(anchor))) return
  if (anchor === active?.anchor && (!immediate || timer === undefined)) return
  const config = normalizeTooltipBinding({
    text: anchor.dataset.sbTooltip,
    truncate: anchor.hasAttribute('data-sb-tooltip-truncate'),
  })
  const pointer = !immediate && event instanceof MouseEvent ? { x: event.clientX, y: event.clientY } : undefined
  if (config) activate({ anchor, config }, immediate, pointer)
}

function hideDelegatedTooltip(event: MouseEvent | FocusEvent) {
  const anchor = delegatedAnchor(event)
  if (!anchor || anchor !== active?.anchor || remainsInside(anchor, event.relatedTarget)) return
  hide()
}

let cleanupDelegatedTooltips: (() => void) | undefined

export function initializeDelegatedTooltips() {
  if (cleanupDelegatedTooltips) return cleanupDelegatedTooltips

  const controller = new AbortController()
  const options = { signal: controller.signal }
  const captureOptions = { ...options, capture: true }
  window.addEventListener('keydown', onKeyDown, captureOptions)
  window.addEventListener('keyup', onKeyUp, captureOptions)
  window.addEventListener('pointerdown', dismissAndResetNavigation, captureOptions)
  window.addEventListener('mousedown', dismissAndResetNavigation, captureOptions)
  window.addEventListener('touchstart', dismissAndResetNavigation, { ...captureOptions, passive: true })
  window.addEventListener('blur', dismissAndResetNavigation, options)
  document.addEventListener('visibilitychange', onVisibilityChange, options)
  document.addEventListener('pointerover', event => showDelegatedTooltip(event, false), options)
  document.addEventListener('pointerout', hideDelegatedTooltip, options)
  document.addEventListener('focusin', event => showDelegatedTooltip(event, true), options)
  document.addEventListener('focusout', hideDelegatedTooltip, options)

  cleanupDelegatedTooltips = () => {
    if (controller.signal.aborted) return
    controller.abort()
    dismissAndResetNavigation()
    tooltip?.remove()
    tooltip = undefined
    cleanupDelegatedTooltips = undefined
  }
  return cleanupDelegatedTooltips
}

export const tooltipDirective: ObjectDirective<Element, TooltipBinding> = {
  mounted: syncTarget,
  updated: syncTarget,
  beforeUnmount(element) {
    targets.get(element)?.cleanup()
  },
}
