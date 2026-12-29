export const CHAT_CONTENT_MAX_WIDTH = 760
export const CHAT_LANE_DESKTOP_PADDING = 48
export const CHAT_LANE_COMPACT_PADDING = 16
export const CHAT_LANE_COMPACT_BREAKPOINT = 640
export const CHAT_UTILITY_RAIL_EDGE_OFFSET = 12
export const CHAT_UTILITY_RAIL_CLEARANCE = 32
export const HISTORY_NAV_PERSISTENT_GUTTER = 48
export const HISTORY_NAV_WIDTH = 26

export interface ChatLaneLayoutInput {
  containerWidth: number
  hasUtilityRail: boolean
  utilityRailWidth: number
  maxChatWidth?: number
  padding?: number
  railClearance?: number
}

export interface ChatLaneLayout {
  padding: number
  left: number
  width: number
  insetStart: number
  insetEnd: number
}

/**
 * Resolve horizontal chat lane geometry modeled on t3code's ChatCanvas layout:
 * - Reserve generous desktop padding (48px) so the left history nav never crowds messages.
 * - Center against the full chat column when room permits; when the floating right utility
 *   rail intrudes, shift only enough to maintain rail clearance instead of symmetrically
 *   squeezing the left gutter.
 */
export function resolveChatLaneLayout({
  containerWidth,
  hasUtilityRail,
  utilityRailWidth,
  maxChatWidth = CHAT_CONTENT_MAX_WIDTH,
  padding,
  railClearance = CHAT_UTILITY_RAIL_CLEARANCE,
}: ChatLaneLayoutInput): ChatLaneLayout {
  const safeContainer = Number.isFinite(containerWidth) ? Math.max(0, containerWidth) : 0
  const resolvedPadding = padding ?? (
    safeContainer === 0 || safeContainer >= CHAT_LANE_COMPACT_BREAKPOINT
      ? CHAT_LANE_DESKTOP_PADDING
      : CHAT_LANE_COMPACT_PADDING
  )

  if (safeContainer <= 0) {
    return {
      padding: resolvedPadding,
      left: resolvedPadding,
      width: 0,
      insetStart: 0,
      insetEnd: hasUtilityRail
        ? Math.max(0, Math.round(utilityRailWidth + CHAT_UTILITY_RAIL_EDGE_OFFSET + railClearance - resolvedPadding))
        : 0,
    }
  }

  const centeredWidth = Math.max(0, Math.min(maxChatWidth, safeContainer - resolvedPadding * 2))
  const laneRight = hasUtilityRail && utilityRailWidth > 0
    ? Math.max(resolvedPadding, safeContainer - utilityRailWidth - CHAT_UTILITY_RAIL_EDGE_OFFSET - railClearance)
    : Math.max(resolvedPadding, safeContainer - resolvedPadding)
  const normalWidth = Math.max(0, Math.min(centeredWidth, laneRight - resolvedPadding))
  const canvasCenterLeft = (safeContainer - normalWidth) / 2
  const normalLeft = Math.max(resolvedPadding, Math.min(canvasCenterLeft, laneRight - normalWidth))
  const insetEnd = Math.max(0, Math.round(safeContainer - normalLeft * 2 - normalWidth))

  return {
    padding: resolvedPadding,
    left: Math.round(normalLeft),
    width: Math.round(normalWidth),
    insetStart: 0,
    insetEnd,
  }
}

export function resolveHistoryNavHasPersistentGutter(sideGutter: number): boolean {
  return Number.isFinite(sideGutter) && sideGutter >= HISTORY_NAV_PERSISTENT_GUTTER
}

export function resolveHistoryNavOffset(sideGutter: number): number {
  if (!resolveHistoryNavHasPersistentGutter(sideGutter)) return 4
  return Math.min(16, Math.max(10, Math.floor((sideGutter - HISTORY_NAV_WIDTH) / 2)))
}
