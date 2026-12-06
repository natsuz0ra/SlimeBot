export type ChatScrollGeometry = { top: number; height: number; viewport: number }

export function isChatAtBottom({ top, height, viewport }: ChatScrollGeometry) {
  return height - viewport - top <= 2
}

export function followAfterChatScroll(
  following: boolean,
  previous: ChatScrollGeometry,
  current: ChatScrollGeometry,
  userScroll: boolean,
) {
  const moved = Math.abs(current.top - previous.top) >= 0.5
  if (!moved) return following
  if (following) {
    // Layout can clamp the old scroll offset to the new maximum. Anything
    // further up is movement away from the bottom, even during an expansion.
    const clampedTop = Math.min(previous.top, Math.max(0, current.height - current.viewport))
    return current.top >= clampedTop - 1 || isChatAtBottom(current)
  }
  const layoutChanged = current.height !== previous.height || current.viewport !== previous.viewport
  return (userScroll || !layoutChanged) && current.top > previous.top && isChatAtBottom(current)
}
