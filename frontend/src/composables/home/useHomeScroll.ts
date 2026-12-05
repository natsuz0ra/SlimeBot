import { computed, nextTick, onMounted, onUnmounted, ref, watch, type Ref } from 'vue'
import type { useChatStore } from '@/stores/chat'
import {
  FAST_OLDER_HISTORY_PAGE_SIZE,
  OLDER_HISTORY_PAGE_SIZE,
  getHistoryPrefetchThreshold,
  getOlderHistoryPageSize,
  shouldPrefetchOlderHistory,
} from '@/utils/historyPagination'
import { getLiveReplyContentSignature } from '@/utils/liveReplyTimeline'
import { USER_MESSAGE_VISIBILITY_CHANGE_EVENT } from '@/utils/userMessageCollapse'

const BOTTOM_STICK_THRESHOLD_PX = 32
const MAX_OLDER_HISTORY_PAGES_PER_BURST = 3
const SIDEBAR_BOTTOM_LOAD_THRESHOLD_PX = 80
const SCROLL_TO_BOTTOM_PENDING_MAX_MS = 2000
const ACTION_TARGET_STABILIZE_MAX_FRAMES = 18
const ACTION_TARGET_STABILIZE_CONSECUTIVE_FRAMES = 2
const ACTION_EXPANSION_SETTLE_MS = 280
const SIDEBAR_SESSION_ITEM_HEIGHT_PX = 38
const SIDEBAR_SCROLL_AREA_PADDING_PX = 8

export function useHomeScroll(options: {
  store: ReturnType<typeof useChatStore>
  isEmptySession: Ref<boolean>
}) {
  const { store, isEmptySession } = options

  const messagesRef = ref<HTMLElement | null>(null)
  const sidebarListRef = ref<HTMLElement | null>(null)
  const autoStickToBottom = ref(true)
  const scrollToBottomPending = ref(false)
  const scrollToBottomPendingTimer = ref<number | null>(null)
  const scrollToBottomEndHandler = ref<(() => void) | null>(null)
  const scrollTimers = new Map<HTMLElement, ReturnType<typeof setTimeout>>()
  const scrollHandlers = new Map<HTMLElement, () => void>()
  let messagesResizeObserver: ResizeObserver | null = null
  let observedMessagesContent: Element | null = null
  let prependAnchor: { el: HTMLElement; topOffset: number } | null = null
  let prependSettleFrame: number | null = null
  let olderHistoryBurst: symbol | undefined
  let prevScrollTop = 0
  let prevScrollAt = 0
  let lastOlderLoadAt = -Infinity
  let lastScrollWasDown = false
  let scrollQueued = false
  let scrollQueuedForce = false

  const showScrollToBottom = computed(() => !isEmptySession.value && (!autoStickToBottom.value || store.hasNewerHistory))

  function setMessagesRef(el: unknown) {
    messagesRef.value = (el as { $el?: HTMLElement } | null)?.$el ?? (el as HTMLElement | null)
  }

  function setSidebarListRef(el: unknown) {
    sidebarListRef.value = (el as { $el?: HTMLElement } | null)?.$el ?? (el as HTMLElement | null)
  }

  function syncSessionPageSizeFromSidebar(el: HTMLElement | null) {
    if (!el) return
    const visibleCount = Math.floor((el.clientHeight - SIDEBAR_SCROLL_AREA_PADDING_PX) / SIDEBAR_SESSION_ITEM_HEIGHT_PX)
    store.setSessionPageSize(visibleCount)
  }

  function onWindowResizeForSidebarPageSize() {
    syncSessionPageSizeFromSidebar(sidebarListRef.value)
  }

  function isNearBottom(el: HTMLElement, threshold = BOTTOM_STICK_THRESHOLD_PX) {
    const distanceToBottom = el.scrollHeight - (el.scrollTop + el.clientHeight)
    return distanceToBottom <= threshold
  }

  function clearScrollToBottomPendingTimer() {
    if (scrollToBottomPendingTimer.value !== null) {
      window.clearTimeout(scrollToBottomPendingTimer.value)
      scrollToBottomPendingTimer.value = null
    }
  }

  function clearScrollToBottomEndHandler() {
    const el = messagesRef.value
    const handler = scrollToBottomEndHandler.value
    if (!el || !handler) return
    el.removeEventListener('scrollend', handler as EventListener)
    scrollToBottomEndHandler.value = null
  }

  function syncAutoStickToBottom(el: HTMLElement | null = messagesRef.value) {
    if (!el) {
      autoStickToBottom.value = true
      scrollToBottomPending.value = false
      return
    }
    const nearBottom = isNearBottom(el)
    if (scrollToBottomPending.value) {
      if (nearBottom) {
        finishScrollToBottomPending(el)
      }
      return
    }
    autoStickToBottom.value = nearBottom
  }

  function finishScrollToBottomPending(el: HTMLElement) {
    clearScrollToBottomPendingTimer()
    clearScrollToBottomEndHandler()
    scrollToBottomPending.value = false
    syncAutoStickToBottom(el)
  }

  function unbindScrollFade(el: HTMLElement | null) {
    if (!el) return
    const handler = scrollHandlers.get(el)
    if (handler) {
      el.removeEventListener('scroll', handler)
      scrollHandlers.delete(el)
    }
    const prev = scrollTimers.get(el)
    if (prev) {
      clearTimeout(prev)
      scrollTimers.delete(el)
    }
  }

  function unobserveMessagesContentSize() {
    if (messagesResizeObserver && observedMessagesContent) {
      messagesResizeObserver.unobserve(observedMessagesContent)
    }
    observedMessagesContent = null
  }

  function clearPrependAnchor() {
    if (prependSettleFrame !== null) {
      cancelAnimationFrame(prependSettleFrame)
      prependSettleFrame = null
    }
    prependAnchor = null
  }

  function findVisibleMessageAnchor(el: HTMLElement): { el: HTMLElement; topOffset: number } | null {
    const scrollerTop = el.getBoundingClientRect().top
    const items = el.querySelectorAll<HTMLElement>('[data-message-id]')
    let fallback: HTMLElement | null = null
    for (const item of items) {
      if (!fallback) fallback = item
      const rect = item.getBoundingClientRect()
      if (rect.bottom > scrollerTop) {
        return { el: item, topOffset: rect.top - scrollerTop }
      }
    }
    if (!fallback) return null
    return { el: fallback, topOffset: fallback.getBoundingClientRect().top - scrollerTop }
  }

  function restorePrependAnchor() {
    const el = messagesRef.value
    const anchor = prependAnchor
    if (!el || !anchor || !anchor.el.isConnected) {
      clearPrependAnchor()
      return
    }
    const delta = (anchor.el.getBoundingClientRect().top - el.getBoundingClientRect().top) - anchor.topOffset
    if (Math.abs(delta) > 0.5) {
      const scrollTop = el.scrollTop
      el.scrollTop = scrollTop + delta
      // Keep anchor corrections out of the scroll direction and speed calculations.
      prevScrollTop += el.scrollTop - scrollTop
    }
  }

  function schedulePrependAnchorSettle(remainingFrames = 2) {
    if (prependSettleFrame !== null) {
      cancelAnimationFrame(prependSettleFrame)
      prependSettleFrame = null
    }
    if (!prependAnchor) return
    if (remainingFrames <= 0) {
      clearPrependAnchor()
      return
    }
    prependSettleFrame = requestAnimationFrame(() => {
      prependSettleFrame = null
      restorePrependAnchor()
      schedulePrependAnchorSettle(remainingFrames - 1)
    })
  }

  function observeMessagesContentSize(el: HTMLElement | null) {
    unobserveMessagesContentSize()
    if (!el || typeof ResizeObserver === 'undefined') return
    if (!messagesResizeObserver) {
      messagesResizeObserver = new ResizeObserver(() => {
        if (prependAnchor) {
          restorePrependAnchor()
          return
        }
        if (!autoStickToBottom.value) return
        scrollMessagesToBottom()
      })
    }
    observedMessagesContent = el.firstElementChild ?? el
    messagesResizeObserver.observe(observedMessagesContent)
  }

  function bindScrollFade(el: HTMLElement | null, onScroll?: () => void) {
    if (!el) return
    unbindScrollFade(el)
    const handler = () => {
      el.classList.add('is-scrolling')
      const prev = scrollTimers.get(el)
      if (prev) clearTimeout(prev)
      scrollTimers.set(
        el,
        setTimeout(() => {
          el.classList.remove('is-scrolling')
          scrollTimers.delete(el)
        }, 1500),
      )
      onScroll?.()
    }
    scrollHandlers.set(el, handler)
    el.addEventListener('scroll', handler, { passive: true })
  }

  function scrollMessagesToBottom(force = false) {
    const el = messagesRef.value
    if (!el) return
    if (store.focusedMessageId) return
    if (!force && !autoStickToBottom.value) return
    el.scrollTop = el.scrollHeight
    autoStickToBottom.value = true
  }

  function queueScrollMessagesToBottom(force = false) {
    if (force) scrollQueuedForce = true
    if (scrollQueued) return
    scrollQueued = true
    void nextTick(() => {
      const shouldForce = scrollQueuedForce
      scrollQueued = false
      scrollQueuedForce = false
      scrollMessagesToBottom(shouldForce)
    })
  }

  function waitForAnimationFrame() {
    return new Promise<void>((resolve) => requestAnimationFrame(() => resolve()))
  }

  function waitForTimeout(ms: number) {
    return new Promise<void>((resolve) => window.setTimeout(resolve, ms))
  }

  async function waitForActionExpansionToSettle() {
    await nextTick()
    await waitForAnimationFrame()
    await waitForTimeout(ACTION_EXPANSION_SETTLE_MS)
    await waitForAnimationFrame()
  }

  async function scrollToBottomAfterActionExpansion() {
    await waitForActionExpansionToSettle()
    scrollMessagesToBottom(true)
  }

  function resolvePendingToolCallTarget(el: HTMLElement) {
    const pendingId = store.pendingApprovalToolCallIds[0]
    if (pendingId) {
      const target = Array.from(el.querySelectorAll<HTMLElement>('[data-pending-tool-call-id]'))
        .find((item) => item.dataset.pendingToolCallId === pendingId)
      if (target) return target
    }
    return el.querySelector<HTMLElement>('[data-pending-tool-call-id]')
  }

  function resolvePendingPlanTarget(el: HTMLElement) {
    const activePlan = el.querySelector<HTMLElement>('[data-plan-block-active="true"]')
    if (activePlan) return activePlan
    const allPlanBlocks = el.querySelectorAll<HTMLElement>('[data-plan-block]')
    if (allPlanBlocks.length === 0) return null
    return allPlanBlocks[allPlanBlocks.length - 1] ?? null
  }

  function alignActionTargetToTop(el: HTMLElement, target: HTMLElement) {
    const scrollerRect = el.getBoundingClientRect()
    const targetRect = target.getBoundingClientRect()
    const nextTop = el.scrollTop + (targetRect.top - scrollerRect.top)
    el.scrollTo({ top: Math.max(0, nextTop), behavior: 'smooth' })
    autoStickToBottom.value = false
  }

  function canMeasureTarget(target: HTMLElement) {
    const rect = target.getBoundingClientRect()
    return rect.height > 0 && rect.width > 0
  }

  async function waitForTargetStable(target: HTMLElement) {
    let stableFrames = 0
    let prevTop = Number.NaN
    let prevHeight = Number.NaN
    for (let i = 0; i < ACTION_TARGET_STABILIZE_MAX_FRAMES; i += 1) {
      await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()))
      if (!target.isConnected) return false
      const rect = target.getBoundingClientRect()
      if (rect.height <= 0 || rect.width <= 0) {
        stableFrames = 0
        continue
      }
      const sameTop = Math.abs(rect.top - prevTop) < 0.5
      const sameHeight = Math.abs(rect.height - prevHeight) < 0.5
      if (sameTop && sameHeight) {
        stableFrames += 1
      } else {
        stableFrames = 0
      }
      prevTop = rect.top
      prevHeight = rect.height
      if (stableFrames >= ACTION_TARGET_STABILIZE_CONSECUTIVE_FRAMES) return true
    }
    return canMeasureTarget(target)
  }

  function scrollToActionTargetInContainer(el: HTMLElement, target: HTMLElement) {
    if (!canMeasureTarget(target)) return false
    const group = target.closest<HTMLElement>('[data-reply-tool-scroll]')
    if (group) {
      const groupRect = group.getBoundingClientRect()
      const targetRect = target.getBoundingClientRect()
      if (targetRect.top < groupRect.top || targetRect.bottom > groupRect.bottom) {
        group.scrollTop += targetRect.top - groupRect.top
      }
    }
    alignActionTargetToTop(el, target)
    return true
  }

  async function scrollToActionTarget() {
    const el = messagesRef.value
    if (!el) return false

    const findTarget = () => {
      const pendingToolTarget = resolvePendingToolCallTarget(el)
      if (pendingToolTarget) return pendingToolTarget
      if (getCurrentSessionPlanConfirmationId()) {
        const pendingPlanTarget = resolvePendingPlanTarget(el)
        if (pendingPlanTarget) return pendingPlanTarget
      }
      return null
    }

    await nextTick()
    const initialTarget = findTarget()
    if (!initialTarget) return false
    const stabilized = await waitForTargetStable(initialTarget)
    if (!stabilized) return false
    const latestTarget = findTarget()
    if (!latestTarget) return false
    return scrollToActionTargetInContainer(el, latestTarget)
  }

  function getCurrentSessionPlanConfirmationId() {
    const pendingPlanConfirmation = store.pendingPlanConfirmation
    if (!pendingPlanConfirmation) return ''
    return pendingPlanConfirmation.sessionId === store.currentSessionId
      ? pendingPlanConfirmation.planId
      : ''
  }

  function hasNewActionRequest(next: string[], previous: string[] | undefined) {
    if (!previous) return next.some(Boolean)
    return next.some((value, index) => value !== '' && value !== previous[index])
  }

  async function scrollToMessage(id: string) {
    clearScrollToBottomPendingTimer()
    clearScrollToBottomEndHandler()
    scrollToBottomPending.value = false
    autoStickToBottom.value = false
    await nextTick()
    await waitForAnimationFrame()
    const target = Array.from(messagesRef.value?.querySelectorAll<HTMLElement>('[data-message-id]') || [])
      .find((item) => item.dataset.messageId === id)
    target?.scrollIntoView({ block: 'center', behavior: 'instant' })
  }

  async function scrollToBottomByButton() {
    if (store.hasNewerHistory && store.currentSessionId) await store.selectSession(store.currentSessionId)
    store.focusedMessageId = ''
    await nextTick()
    const el = messagesRef.value
    if (!el) return
    scrollToBottomPending.value = true
    el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' })
    clearScrollToBottomPendingTimer()
    clearScrollToBottomEndHandler()
    const onScrollEnd = () => {
      finishScrollToBottomPending(el)
    }
    scrollToBottomEndHandler.value = onScrollEnd
    el.addEventListener('scrollend', onScrollEnd as EventListener, { once: true })
    scrollToBottomPendingTimer.value = window.setTimeout(() => {
      finishScrollToBottomPending(el)
    }, SCROLL_TO_BOTTOM_PENDING_MAX_MS)
  }

  function jumpToMessage(target: HTMLElement) {
    const el = messagesRef.value
    if (!el?.contains(target)) return
    finishScrollToBottomPending(el)
    autoStickToBottom.value = false
    const offset = target.getBoundingClientRect().top - el.getBoundingClientRect().top
    el.scrollTo({ top: el.scrollTop + offset - 24, behavior: 'instant' })
    syncAutoStickToBottom(el)
  }

  function resetOlderHistoryScroll(el: HTMLElement | null) {
    olderHistoryBurst = undefined
    prevScrollTop = el?.scrollTop ?? 0
    prevScrollAt = performance.now()
    lastOlderLoadAt = -Infinity
    lastScrollWasDown = false
  }

  async function loadOlderHistory(el: HTMLElement, initialPageSize: number, fillViewport = false) {
    if (olderHistoryBurst || store.loadingOlderHistory || !store.hasMoreHistory) return
    const burst = Symbol()
    olderHistoryBurst = burst
    try {
      for (let page = 0; page < MAX_OLDER_HISTORY_PAGES_PER_BURST; page += 1) {
        const pageSize = page === 0 ? initialPageSize : FAST_OLDER_HISTORY_PAGE_SIZE
        const loaded = await store.loadOlderMessages(pageSize).catch(() => false)
        await nextTick()
        if (olderHistoryBurst !== burst || !loaded || !store.hasMoreHistory) return
        lastOlderLoadAt = performance.now()
        if (fillViewport) {
          if (el.scrollHeight > el.clientHeight) return
        } else if (lastScrollWasDown || el.scrollTop > getHistoryPrefetchThreshold(el.clientHeight)) {
          return
        }
      }
    } finally {
      if (olderHistoryBurst === burst) olderHistoryBurst = undefined
    }
  }

  function onMessagesScroll(el: HTMLElement) {
    const now = performance.now()
    const upwardDistance = prevScrollTop - el.scrollTop
    const scrollInterval = now - prevScrollAt
    prevScrollTop = el.scrollTop
    if (upwardDistance !== 0) {
      prevScrollAt = now
      lastScrollWasDown = upwardDistance < 0
      if (prependAnchor) clearPrependAnchor()
    }
    if (prependAnchor) return
    syncAutoStickToBottom(el)
    if (shouldPrefetchOlderHistory(el.scrollTop, el.clientHeight, upwardDistance)) {
      const pageSize = getOlderHistoryPageSize(upwardDistance, scrollInterval, now - lastOlderLoadAt)
      void loadOlderHistory(el, pageSize)
    }
  }

  function tryFillOlderUntilScrollable() {
    const el = messagesRef.value
    if (!el || isEmptySession.value || el.scrollHeight > el.clientHeight) return
    void loadOlderHistory(el, OLDER_HISTORY_PAGE_SIZE, true)
  }

  async function maybeLoadMoreSessionsOnScroll(el: HTMLElement) {
    if (store.loadingMoreSessions || !store.hasMoreSessions) return
    const distanceToBottom = el.scrollHeight - (el.scrollTop + el.clientHeight)
    if (distanceToBottom > SIDEBAR_BOTTOM_LOAD_THRESHOLD_PX) return
    await store.loadMoreSessions()
  }

  watch(messagesRef, (el, prev, onCleanup) => {
    if (prev) unbindScrollFade(prev)
    if (prev) unobserveMessagesContentSize()
    clearPrependAnchor()
    resetOlderHistoryScroll(el)
    if (el) {
      // Recheck the viewport before the resize observer follows the bottom.
      const onMessageVisibilityChange = () => syncAutoStickToBottom(el)
      const cancelPrependLockOnInput = () => {
        if (prependAnchor) clearPrependAnchor()
      }
      el.addEventListener(USER_MESSAGE_VISIBILITY_CHANGE_EVENT, onMessageVisibilityChange)
      el.addEventListener('wheel', cancelPrependLockOnInput, { passive: true })
      el.addEventListener('pointerdown', cancelPrependLockOnInput, { passive: true })
      el.addEventListener('touchstart', cancelPrependLockOnInput, { passive: true })
      onCleanup(() => {
        el.removeEventListener(USER_MESSAGE_VISIBILITY_CHANGE_EVENT, onMessageVisibilityChange)
        el.removeEventListener('wheel', cancelPrependLockOnInput)
        el.removeEventListener('pointerdown', cancelPrependLockOnInput)
        el.removeEventListener('touchstart', cancelPrependLockOnInput)
      })
      bindScrollFade(el, () => onMessagesScroll(el))
      observeMessagesContentSize(el)
      syncAutoStickToBottom(el)
      void nextTick(tryFillOlderUntilScrollable)
    }
  })

  watch(sidebarListRef, (el, prev) => {
    if (prev) unbindScrollFade(prev)
    if (el) {
      syncSessionPageSizeFromSidebar(el)
      bindScrollFade(el, () => {
        void maybeLoadMoreSessionsOnScroll(el)
      })
    }
  })

  onMounted(() => {
    window.addEventListener('resize', onWindowResizeForSidebarPageSize)
  })

  watch(
    () => store.currentSessionId,
    () => {
      clearPrependAnchor()
      autoStickToBottom.value = !store.focusedMessageId
      resetOlderHistoryScroll(messagesRef.value)
      queueScrollMessagesToBottom(true)
    },
  )

  watch(
    () => store.messages[0]?.id,
    (nextFirstId, prevFirstId) => {
      const el = messagesRef.value
      if (!el || !prevFirstId || !nextFirstId || nextFirstId === prevFirstId) return
      if (!store.messages.some((message) => message.id === prevFirstId)) return
      if (el.scrollHeight <= el.clientHeight) return
      if (autoStickToBottom.value && !olderHistoryBurst) return
      const anchor = findVisibleMessageAnchor(el)
      if (!anchor) return
      clearPrependAnchor()
      prependAnchor = anchor
      void nextTick(() => {
        restorePrependAnchor()
        void nextTick(() => {
          restorePrependAnchor()
          schedulePrependAnchorSettle(2)
        })
      })
    },
    { flush: 'pre' },
  )

  watch(
    () => store.messages.length,
    () => {
      if (!olderHistoryBurst && !prependAnchor) queueScrollMessagesToBottom()
      void nextTick(tryFillOlderUntilScrollable)
    },
  )

  watch(
    () => store.messages[store.messages.length - 1]?.content,
    () => {
      queueScrollMessagesToBottom()
    },
  )

  watch(
    () => [store.waiting, store.streamingStarted],
    () => {
      queueScrollMessagesToBottom()
    },
  )

  watch(
    () => store.replyBatches.length,
    () => {
      queueScrollMessagesToBottom()
    },
  )

  watch(
    () => {
      const batchId = store.currentBatchId
      if (!batchId) return 0
      const batch = store.replyBatches.find((b) => b.id === batchId)
      return batch?.timeline.length ?? 0
    },
    () => {
      queueScrollMessagesToBottom()
    },
  )

  watch(
    () => {
      const batchId = store.currentBatchId
      if (!batchId) return ''
      return getLiveReplyContentSignature(store.replyBatches.find((b) => b.id === batchId))
    },
    () => {
      queueScrollMessagesToBottom()
    },
  )

  watch(
    () => [
      store.pendingApprovalToolCallIds.join('|'),
      store.pendingQuestions?.toolCallId ?? '',
      getCurrentSessionPlanConfirmationId(),
    ],
    (next, previous) => {
      if (hasNewActionRequest(next, previous)) {
        const hasApprovalRequest = next[0] !== '' || next[1] !== ''
        if (hasApprovalRequest) {
          void scrollToBottomAfterActionExpansion()
          return
        }
        void scrollToActionTarget().then((handled) => {
          if (!handled) queueScrollMessagesToBottom(true)
        })
      }
    },
  )

  onUnmounted(() => {
    window.removeEventListener('resize', onWindowResizeForSidebarPageSize)
    olderHistoryBurst = undefined
    clearPrependAnchor()
    clearScrollToBottomPendingTimer()
    clearScrollToBottomEndHandler()
    unobserveMessagesContentSize()
    messagesResizeObserver?.disconnect()
    messagesResizeObserver = null
    unbindScrollFade(messagesRef.value)
    unbindScrollFade(sidebarListRef.value)
    scrollTimers.forEach((timer) => clearTimeout(timer))
    scrollTimers.clear()
    scrollHandlers.forEach((handler, el) => {
      el.removeEventListener('scroll', handler)
    })
    scrollHandlers.clear()
  })

  return {
    autoStickToBottom,
    showScrollToBottom,
    setMessagesRef,
    setSidebarListRef,
    scrollMessagesToBottom,
    queueScrollMessagesToBottom,
    scrollToBottomByButton,
    scrollToMessage,
    jumpToMessage,
  }
}
