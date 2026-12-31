export const TOOLTIP_HOVER_DELAY_MS = 500

export type TooltipPlacement = 'top' | 'bottom' | 'left' | 'right'

export type TooltipBinding = string | null | undefined | {
  text?: string
  instant?: boolean
  truncate?: boolean
  placement?: TooltipPlacement
}

export interface TooltipConfig {
  text: string
  instant: boolean
  truncate: boolean
  placement: TooltipPlacement
}

export function normalizeTooltipBinding(value: TooltipBinding): TooltipConfig | null {
  const text = (typeof value === 'string' ? value : value?.text)?.trim()
  if (!text) return null

  const options = typeof value === 'object' ? value : null
  return {
    text,
    instant: options?.instant ?? false,
    truncate: options?.truncate ?? false,
    placement: options?.placement ?? 'top',
  }
}

function overflows(element: Element): boolean {
  return element.scrollWidth > element.clientWidth + 1 || element.scrollHeight > element.clientHeight + 1
}

export function isTooltipTargetTruncated(anchor: Element): boolean {
  return overflows(anchor)
    || Array.from(anchor.querySelectorAll('.truncate, [data-tooltip-truncate]')).some(overflows)
    || Array.from(anchor.children).some(child => !!child.textContent?.trim() && overflows(child))
}

export interface TooltipPoint {
  x: number
  y: number
}

type AnchorRect = Pick<DOMRectReadOnly, 'left' | 'right' | 'top' | 'bottom'>
type Dimensions = { width: number; height: number }

const viewportMargin = 8
const gap = 8
const oppositePlacement: Record<TooltipPlacement, TooltipPlacement> = {
  top: 'bottom',
  bottom: 'top',
  left: 'right',
  right: 'left',
}

export function resolveTooltipAnchor(rect: AnchorRect, pointer?: TooltipPoint): AnchorRect {
  if (
    !pointer
    || pointer.x < rect.left - 1
    || pointer.x > rect.right + 1
    || pointer.y < rect.top - 1
    || pointer.y > rect.bottom + 1
  ) {
    return rect
  }
  return {
    left: pointer.x - 4,
    right: pointer.x + 8,
    top: pointer.y - 4,
    bottom: pointer.y + 12,
  }
}

export function computeTooltipPosition(
  anchor: AnchorRect,
  tooltip: Dimensions,
  viewport: Dimensions,
  preferredPlacement: TooltipPlacement = 'top',
): { left: number; top: number } {
  const centerLeft = (anchor.left + anchor.right - tooltip.width) / 2
  const centerTop = (anchor.top + anchor.bottom - tooltip.height) / 2
  const positions = {
    top: { left: centerLeft, top: anchor.top - gap - tooltip.height },
    bottom: { left: centerLeft, top: anchor.bottom + gap },
    left: { left: anchor.left - gap - tooltip.width, top: centerTop },
    right: { left: anchor.right + gap, top: centerTop },
  }
  const maxLeft = viewport.width - viewportMargin - tooltip.width
  const maxTop = viewport.height - viewportMargin - tooltip.height
  const overflow = {
    top: viewportMargin - positions.top.top,
    bottom: positions.bottom.top - maxTop,
    left: viewportMargin - positions.left.left,
    right: positions.right.left - maxLeft,
  }
  const opposite = oppositePlacement[preferredPlacement]
  const placement = overflow[preferredPlacement] > 0 && overflow[opposite] < overflow[preferredPlacement]
    ? opposite
    : preferredPlacement
  const { left, top } = positions[placement]

  return {
    left: Math.max(viewportMargin, Math.min(left, maxLeft)),
    top: Math.max(viewportMargin, Math.min(top, maxTop)),
  }
}
