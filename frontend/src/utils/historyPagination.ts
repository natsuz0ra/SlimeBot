export const OLDER_HISTORY_PAGE_SIZE = 30
export const FAST_OLDER_HISTORY_PAGE_SIZE = 50
export const OLDER_HISTORY_SPINNER_GRACE_MS = 180

const TOP_LOAD_THRESHOLD_PX = 200
const SPINNER_TOP_THRESHOLD_PX = 160
const FAST_SCROLL_DISTANCE_PX = 160
const FAST_SCROLL_SPEED_PX_PER_MS = 1.5
const RECENT_LOAD_WINDOW_MS = 1500

export function clampOlderHistoryPageSize(limit = OLDER_HISTORY_PAGE_SIZE) {
  if (!Number.isFinite(limit)) return OLDER_HISTORY_PAGE_SIZE
  return Math.min(FAST_OLDER_HISTORY_PAGE_SIZE, Math.max(1, Math.trunc(limit)))
}

export function getHistoryPrefetchThreshold(viewportHeight: number) {
  return Math.max(800, Math.round(viewportHeight * 1.5))
}

export function shouldPrefetchOlderHistory(scrollTop: number, viewportHeight: number, upwardDistance: number) {
  if (upwardDistance < 0) return false
  if (scrollTop <= TOP_LOAD_THRESHOLD_PX) return true
  return upwardDistance > 0 && scrollTop <= getHistoryPrefetchThreshold(viewportHeight)
}

export function getOlderHistoryPageSize(upwardDistance: number, scrollIntervalMs: number, sinceLastLoadMs: number) {
  const fastScroll = upwardDistance >= FAST_SCROLL_DISTANCE_PX
    || upwardDistance >= FAST_SCROLL_SPEED_PX_PER_MS * Math.max(1, scrollIntervalMs)
  return fastScroll || sinceLastLoadMs <= RECENT_LOAD_WINDOW_MS ? FAST_OLDER_HISTORY_PAGE_SIZE : OLDER_HISTORY_PAGE_SIZE
}

export function shouldShowOlderHistorySpinner(loading: boolean, scrollTop: number, graceElapsed: boolean) {
  return loading && (scrollTop <= SPINNER_TOP_THRESHOLD_PX || graceElapsed)
}
