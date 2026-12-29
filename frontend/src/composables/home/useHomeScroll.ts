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
import { followAfterChatScroll, isChatAtBottom, type ChatScrollGeometry } from '@/utils/chatBottomFollow'

const MAX_OLDER_HISTORY_PAGES_PER_BURST = 3
const SIDEBAR_BOTTOM_LOAD_THRESHOLD_PX = 80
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
  const scrollTimers = new Map<HTMLElement, ReturnType<typeof setTimeout>>()
  const scrollHandlers = new Map<HTMLElement, () => void>()
  let messagesResizeObserver: ResizeObserver | null = null
  let prependAnchor: { el: HTMLElement; topOffset: number } | null = null
  let prependSettleFrame: number | null = null
  let sessionBottomSettleFrame: number | null = null
  let olderHistoryBurst: symbol | undefined
  let previousGeometry: ChatScrollGeometry = { top: 0, height: 0, viewport: 0 }
  let scrollInputUntil = 0
  let prevScrollAt = 0
  let lastOlderLoadAt = -Infinity
  let lastScrollWasDown = false
  let scrollQueued = false
  let scrollQueuedForce = false
  let programmaticJumpTarget: HTMLElement | null = null
  let programmaticJumpUntil = 0
  let programmaticJumpCleanup: (() => void) | null = null
  let smoothBottomFrame: number | null = null
  let readingRevision = 0
  let approvalFrame: number | undefined
  const queuedApprovals = new Set<string>()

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

  function geometry(el: HTMLElement | null): ChatScrollGeometry {
    return el ? { top: el.scrollTop, height: el.scrollHeight, viewport: el.clientHeight } : { top: 0, height: 0, viewport: 0 }
  }

  function isFollowingLatest() {
    return autoStickToBottom.value && !store.focusedMessageId && !store.hasNewerHistory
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

  function clearPrependAnchor() {
    if (prependSettleFrame !== null) {
      cancelAnimationFrame(prependSettleFrame)
      prependSettleFrame = null
    }
    prependAnchor = null
  }

  function clearSessionBottomSettle() {
    if (sessionBottomSettleFrame !== null) {
      if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(sessionBottomSettleFrame)
      sessionBottomSettleFrame = null
    }
  }

  // Keep newly mounted / switched sessions pinned across initial layout shifts
  // (e.g. composer footer height measurement, web fonts, and async media).
  function scheduleSessionBottomSettle(remainingFrames = 2) {
    clearSessionBottomSettle()
    if (remainingFrames <= 0 || !isFollowingLatest() || prependAnchor || typeof requestAnimationFrame !== 'function') return
    sessionBottomSettleFrame = requestAnimationFrame(() => {
      sessionBottomSettleFrame = null
      if (!isFollowingLatest() || prependAnchor) return
      scrollMessagesToBottom(true)
      if (remainingFrames > 1) scheduleSessionBottomSettle(remainingFrames - 1)
    })
  }

  function clearProgrammaticJump() {
    programmaticJumpTarget = null
    programmaticJumpUntil = 0
    programmaticJumpCleanup?.()
    programmaticJumpCleanup = null
  }

  function clearSmoothBottomScroll() {
    if (smoothBottomFrame !== null) cancelAnimationFrame(smoothBottomFrame)
    smoothBottomFrame = null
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
      previousGeometry = geometry(el)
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

  function observeMessagesContentSize(el: HTMLElement) {
    if (typeof ResizeObserver === 'undefined') return
    messagesResizeObserver = new ResizeObserver(() => {
      if (prependAnchor) restorePrependAnchor()
      else if (isFollowingLatest()) scrollMessagesToBottom()
      else if (performance.now() > scrollInputUntil) {
        const { height, viewport } = geometry(el)
        previousGeometry = { top: previousGeometry.top, height, viewport }
      }
    })
    messagesResizeObserver.observe(el)
    const content = el.querySelector('.chat-messages-body')
    if (content) {
      // Observe border-box so changes to padding-block-end (--chat-composer-height)
      // trigger a re-pin when the composer mounts right after startup.
      try {
        messagesResizeObserver.observe(content, { box: 'border-box' })
      } catch {
        messagesResizeObserver.observe(content)
      }
    }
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

  function scrollMessagesToBottom(force = false, smooth = false) {
    const el = messagesRef.value
    if (!el) return
    if (store.focusedMessageId || store.hasNewerHistory || prependAnchor) return
    if (!force) {
      if (!isFollowingLatest()) return
      const current = geometry(el)
      if (!followAfterChatScroll(true, previousGeometry, current, false)) {
        // A scrollbar drag can move the viewport before its scroll event.
        autoStickToBottom.value = false
        clearSmoothBottomScroll()
        previousGeometry = current
        return
      }
      if (smoothBottomFrame !== null) return
    }
    autoStickToBottom.value = true
    const reducedMotion = typeof window !== 'undefined'
      && typeof window.matchMedia === 'function'
      && window.matchMedia('(prefers-reduced-motion: reduce)').matches
    const useSmooth = smooth && !reducedMotion && !isChatAtBottom(geometry(el))
    clearSmoothBottomScroll()
    if (!useSmooth) {
      el.scrollTo({ top: el.scrollHeight, behavior: 'instant' })
      previousGeometry = geometry(el)
      return
    }

    // A scrollend from the preceding wheel gesture can arrive after the click.
    // Own the animation and distribute any new content over the remaining frames.
    const duration = Math.min(480, 220 + Math.sqrt(el.scrollHeight - el.clientHeight - el.scrollTop) * 3)
    let start: number | undefined
    let remaining = 1
    const step = (now: number) => {
      smoothBottomFrame = null
      if (!isFollowingLatest() || prependAnchor || messagesRef.value !== el) return
      start ??= now
      const nextRemaining = Math.max(0, 1 - (now - start) / duration) ** 3
      const distance = el.scrollHeight - el.clientHeight - el.scrollTop
      el.scrollTop += distance * (1 - nextRemaining / remaining)
      previousGeometry = geometry(el)
      remaining = nextRemaining
      if (remaining > 0) smoothBottomFrame = requestAnimationFrame(step)
    }
    smoothBottomFrame = requestAnimationFrame(step)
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

  async function scrollToMessage(id: string) {
    readingRevision++
    clearSessionBottomSettle()
    clearSmoothBottomScroll()
    autoStickToBottom.value = false
    await nextTick()
    await waitForAnimationFrame()
    const target = Array.from(messagesRef.value?.querySelectorAll<HTMLElement>('[data-message-id]') || [])
      .find((item) => item.dataset.messageId === id)
    target?.scrollIntoView({ block: 'center', behavior: 'instant' })
    previousGeometry = geometry(messagesRef.value)
  }

  async function returnToLatest(sessionId: string, stillRequested: () => boolean, smooth = false) {
    if (!stillRequested()) return
    olderHistoryBurst = undefined
    clearPrependAnchor()
    clearProgrammaticJump()
    clearSmoothBottomScroll()
    clearSessionBottomSettle()
    const reloadedHistory = store.hasNewerHistory
    if (reloadedHistory) await store.selectSession(sessionId, undefined, stillRequested)
    if (!stillRequested()) return
    store.focusedMessageId = ''
    await nextTick()
    if (stillRequested()) {
      clearPrependAnchor()
      scrollMessagesToBottom(true, smooth && !reloadedHistory)
    }
  }

  function scrollToBottomByButton() {
    const sessionId = store.currentSessionId
    const revision = readingRevision
    if (sessionId) return returnToLatest(sessionId, () => store.currentSessionId === sessionId && readingRevision === revision, true)
  }

  function cancelQueuedApprovals() {
    if (approvalFrame !== undefined) cancelAnimationFrame(approvalFrame)
    approvalFrame = undefined
    queuedApprovals.clear()
  }

  function jumpToMessage(target: HTMLElement, smooth = false, range?: Range) {
    const el = messagesRef.value
    if (!el?.contains(target)) return
    readingRevision++
    olderHistoryBurst = undefined
    clearPrependAnchor()
    clearSessionBottomSettle()
    clearProgrammaticJump()
    clearSmoothBottomScroll()
    scrollQueued = false
    scrollQueuedForce = false
    autoStickToBottom.value = false

    const computeTargetTop = () => {
      const rangeTop = range && typeof range.getBoundingClientRect === 'function' && target.contains(range.startContainer)
        ? range.getBoundingClientRect().top : undefined
      const offset = (rangeTop ?? target.getBoundingClientRect().top) - el.getBoundingClientRect().top
      const pad = rangeTop !== undefined ? Math.max(24, el.clientHeight * 0.25) : 24
      const maxTop = Math.max(0, el.scrollHeight - el.clientHeight)
      return Math.min(maxTop, Math.max(0, el.scrollTop + offset - pad))
    }

    const reducedMotion = typeof window.matchMedia === 'function'
      && window.matchMedia('(prefers-reduced-motion: reduce)').matches
    const useSmooth = smooth && !reducedMotion
    programmaticJumpTarget = target
    programmaticJumpUntil = performance.now() + (useSmooth ? 1200 : 160)

    el.scrollTo({ top: computeTargetTop(), behavior: useSmooth ? 'smooth' : 'instant' })
    previousGeometry = geometry(el)

    // Exact text-range jumps (e.g. in-session search) should perform a single direct scroll
    // without a secondary settle animation jumping back and forth.
    if (range) return

    let settled = false
    const settle = () => {
      if (settled) return
      settled = true
      if (programmaticJumpTarget !== target || !el.contains(target)) {
        clearProgrammaticJump()
        return
      }
      const correctedTop = computeTargetTop()
      const drift = Math.abs(correctedTop - el.scrollTop)
      clearProgrammaticJump()
      if (drift > 16) {
        programmaticJumpUntil = performance.now() + (useSmooth ? 600 : 120)
        el.scrollTo({ top: correctedTop, behavior: useSmooth ? 'smooth' : 'instant' })
        previousGeometry = geometry(el)
      }
    }

    if (useSmooth) {
      let idleTimer: ReturnType<typeof setTimeout> | null = setTimeout(settle, 240)
      const maxTimer = setTimeout(settle, 2500)
      const onScroll = () => {
        if (programmaticJumpTarget !== target) return
        programmaticJumpUntil = Math.max(programmaticJumpUntil, performance.now() + 260)
        if (idleTimer !== null) clearTimeout(idleTimer)
        idleTimer = setTimeout(settle, 180)
      }
      const onScrollEnd = () => settle()
      el.addEventListener('scroll', onScroll, { passive: true })
      el.addEventListener('scrollend', onScrollEnd, { once: true })
      programmaticJumpCleanup = () => {
        if (idleTimer !== null) clearTimeout(idleTimer)
        clearTimeout(maxTimer)
        el.removeEventListener('scroll', onScroll)
        el.removeEventListener('scrollend', onScrollEnd)
      }
    } else {
      const frame = requestAnimationFrame(settle)
      programmaticJumpCleanup = () => cancelAnimationFrame(frame)
    }
  }

  function resetOlderHistoryScroll(el: HTMLElement | null) {
    olderHistoryBurst = undefined
    previousGeometry = geometry(el)
    scrollInputUntil = 0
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
    const current = geometry(el)
    const upwardDistance = previousGeometry.top - current.top
    const scrollInterval = now - prevScrollAt
    if (upwardDistance > 1 && now <= scrollInputUntil) readingRevision++
    if (!prependAnchor && !store.hasNewerHistory) {
      const userScroll = now <= scrollInputUntil
      const follows = followAfterChatScroll(isFollowingLatest(), previousGeometry, current, userScroll)
      if (follows && !autoStickToBottom.value) store.focusedMessageId = ''
      autoStickToBottom.value = follows
      if (userScroll && upwardDistance !== 0) scrollInputUntil = Math.max(scrollInputUntil, now + 180)
    }
    previousGeometry = current
    if (upwardDistance !== 0) {
      prevScrollAt = now
      lastScrollWasDown = upwardDistance < 0
    }
    if (prependAnchor || now <= programmaticJumpUntil) return
    // Stay pinned at bottom without triggering older-history loads on transient layout shifts.
    if (isFollowingLatest()) return
    if (shouldPrefetchOlderHistory(el.scrollTop, el.clientHeight, upwardDistance)) {
      const pageSize = getOlderHistoryPageSize(upwardDistance, scrollInterval, now - lastOlderLoadAt)
      void loadOlderHistory(el, pageSize)
    }
  }

  function innerScrollerHandles(target: EventTarget | null, el: HTMLElement, up: boolean) {
    let inner = target instanceof Element ? target : null
    while (inner && inner !== el) {
      if (inner instanceof HTMLElement && inner.scrollHeight > inner.clientHeight) {
        const style = getComputedStyle(inner)
        if (/auto|scroll/.test(style.overflowY)) {
          const canScroll = up ? inner.scrollTop > 0 : inner.scrollTop + inner.clientHeight < inner.scrollHeight - 1
          if (canScroll || style.overscrollBehaviorY !== 'auto') return true
        }
      }
      inner = inner.parentElement
    }
    return false
  }

  function bindMessageScrollInput(el: HTMLElement) {
    let touchY: number | undefined
    const recordInput = (target: EventTarget | null, up: boolean) => {
      if (innerScrollerHandles(target, el, up)) return
      if (up) readingRevision++
      clearPrependAnchor()
      clearSessionBottomSettle()
      clearProgrammaticJump()
      clearSmoothBottomScroll()
      scrollInputUntil = Math.max(scrollInputUntil, performance.now() + 180)
      if (up && el.scrollTop > 1) autoStickToBottom.value = false
      if (!up && !store.hasNewerHistory && !isFollowingLatest() && isChatAtBottom(geometry(el))) {
        store.focusedMessageId = ''
        scrollMessagesToBottom(true)
      }
    }
    const onWheel = (event: WheelEvent) => {
      if (!event.ctrlKey && event.deltaY) recordInput(event.target, event.deltaY < 0)
    }
    const onTouchStart = (event: TouchEvent) => { touchY = event.touches[0]?.clientY }
    const onTouchMove = (event: TouchEvent) => {
      const nextY = event.touches[0]?.clientY
      if (nextY !== undefined && touchY !== undefined && Math.abs(nextY - touchY) >= 1) {
        recordInput(event.target, nextY > touchY)
      }
      touchY = nextY
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || (event.target instanceof Element && event.target.closest('input,textarea,select,[contenteditable="true"]'))) return
      if (event.key === ' ' && event.target instanceof Element && event.target.closest('button,a')) return
      const up = ['ArrowUp', 'PageUp', 'Home'].includes(event.key) || (event.key === ' ' && event.shiftKey)
      if (up || ['ArrowDown', 'PageDown', 'End', ' '].includes(event.key)) recordInput(event.target, up)
    }
    let scrollbarPointer: number | undefined
    const onPointerDown = (event: PointerEvent) => {
      if (prependAnchor) clearPrependAnchor()
      clearSessionBottomSettle()
      clearProgrammaticJump()
      clearSmoothBottomScroll()
      if (event.button !== 0 || event.target !== el || el.scrollHeight <= el.clientHeight) return
      const rect = el.getBoundingClientRect()
      const scrollbarWidth = Math.max(12, el.offsetWidth - el.clientWidth)
      const scrollbarDistance = getComputedStyle(el).direction === 'rtl'
        ? event.clientX - rect.left : rect.right - event.clientX
      if (scrollbarDistance > scrollbarWidth) return
      scrollbarPointer = event.pointerId
      scrollInputUntil = Infinity
    }
    const onPointerEnd = (event: PointerEvent) => {
      if (scrollbarPointer !== event.pointerId) return
      scrollbarPointer = undefined
      scrollInputUntil = performance.now() + 180
    }
    el.addEventListener('wheel', onWheel, { passive: true })
    el.addEventListener('touchstart', onTouchStart, { passive: true })
    el.addEventListener('touchmove', onTouchMove, { passive: true })
    el.addEventListener('keydown', onKeyDown)
    el.addEventListener('pointerdown', onPointerDown, { passive: true })
    window.addEventListener('pointerup', onPointerEnd, true)
    window.addEventListener('pointercancel', onPointerEnd, true)
    return () => {
      el.removeEventListener('wheel', onWheel)
      el.removeEventListener('touchstart', onTouchStart)
      el.removeEventListener('touchmove', onTouchMove)
      el.removeEventListener('keydown', onKeyDown)
      el.removeEventListener('pointerdown', onPointerDown)
      window.removeEventListener('pointerup', onPointerEnd, true)
      window.removeEventListener('pointercancel', onPointerEnd, true)
    }
  }

  function tryFillOlderUntilScrollable() {
    const el = messagesRef.value
    if (!el || store.recentHistoryFill === 'pending' || isEmptySession.value || el.scrollHeight > el.clientHeight) return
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
    messagesResizeObserver?.disconnect()
    messagesResizeObserver = null
    clearPrependAnchor()
    clearSessionBottomSettle()
    clearProgrammaticJump()
    clearSmoothBottomScroll()
    resetOlderHistoryScroll(el)
    if (el) {
      store.setHistoryViewportNeedsFill?.(() => el.scrollHeight <= el.clientHeight)
      onCleanup(() => store.setHistoryViewportNeedsFill?.(null))
      onCleanup(bindMessageScrollInput(el))
      const onMediaLoad = () => {
        if (isFollowingLatest()) scrollMessagesToBottom()
      }
      el.addEventListener('load', onMediaLoad, true)
      onCleanup(() => el.removeEventListener('load', onMediaLoad, true))
      bindScrollFade(el, () => onMessagesScroll(el))
      observeMessagesContentSize(el)
      if (isFollowingLatest()) {
        queueScrollMessagesToBottom(true)
        scheduleSessionBottomSettle()
      }
      void nextTick(tryFillOlderUntilScrollable)
    }
  }, { flush: 'post' })

  watch([messagesRef, isFollowingLatest], ([el, following]) => {
    el?.classList.toggle('is-following-bottom', following)
  }, { flush: 'post' })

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
      readingRevision++
      cancelQueuedApprovals()
      clearPrependAnchor()
      clearSessionBottomSettle()
      clearProgrammaticJump()
      clearSmoothBottomScroll()
      autoStickToBottom.value = !store.focusedMessageId && !store.hasNewerHistory
      resetOlderHistoryScroll(messagesRef.value)
      if (isFollowingLatest()) {
        queueScrollMessagesToBottom(true)
        scheduleSessionBottomSettle()
      }
    },
  )

  watch(() => store.liveManualApproval, (approval) => {
    if (!approval || !store.isSessionVisible(approval.sessionId)) return
    queuedApprovals.add(approval.toolCallId)
    if (approvalFrame !== undefined) return
    const revision = readingRevision
    approvalFrame = requestAnimationFrame(() => {
      const ids = new Set(queuedApprovals)
      cancelQueuedApprovals()
      const valid = () => readingRevision === revision && store.isSessionVisible(approval.sessionId) &&
        store.pendingApprovalToolCallIds.some(id => ids.has(id))
      void returnToLatest(approval.sessionId, valid).catch(() => {})
    })
  }, { flush: 'sync' })

  watch(
    () => store.messages[0]?.id,
    (nextFirstId, prevFirstId) => {
      const el = messagesRef.value
      if (!el || !prevFirstId || !nextFirstId || nextFirstId === prevFirstId) return
      if (!store.messages.some((message) => message.id === prevFirstId)) return
      if (autoStickToBottom.value && !olderHistoryBurst) {
        queueScrollMessagesToBottom(true)
        return
      }
      if (el.scrollHeight <= el.clientHeight) return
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

  watch(() => store.recentHistoryFill, state => {
    if (state === 'complete') void nextTick(tryFillOlderUntilScrollable)
  })

  watch(
    [() => store.currentSessionId, () => store.messages.length],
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

  onUnmounted(() => {
    readingRevision++
    cancelQueuedApprovals()
    window.removeEventListener('resize', onWindowResizeForSidebarPageSize)
    olderHistoryBurst = undefined
    clearPrependAnchor()
    clearSessionBottomSettle()
    clearProgrammaticJump()
    clearSmoothBottomScroll()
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
    isFollowingLatest,
    setMessagesRef,
    setSidebarListRef,
    scrollMessagesToBottom,
    queueScrollMessagesToBottom,
    scrollToBottomByButton,
    scrollToMessage,
    jumpToMessage,
    settleToolExpansion: () => {
      if (isFollowingLatest()) scrollMessagesToBottom()
    },
  }
}
