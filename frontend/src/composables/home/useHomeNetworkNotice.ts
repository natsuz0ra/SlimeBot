import { computed, onUnmounted, ref, watch } from 'vue'
import type { useToast } from '@/composables/useToast'
import type { useChatStore } from '@/stores/chat'

const INITIAL_CONNECTION_NOTICE_DELAY_MS = 1500

export function useHomeNetworkNotice(options: {
  t: (key: string, params?: Record<string, unknown>) => string
  store: ReturnType<typeof useChatStore>
  toast: ReturnType<typeof useToast>
}) {
  const { t, store, toast } = options

  const hasConnectedOnce = ref(false)
  const showInitialConnectionNotice = ref(false)
  let initialConnectionNoticeTimer: number | undefined

  const shouldShowConnectionNotice = computed(() => {
    if (store.appClosing || !store.connectionRequested) return false
    if (store.connectionStatus === 'connected') return false
    return hasConnectedOnce.value || showInitialConnectionNotice.value
  })

  const networkStatusText = computed(() => {
    if (!shouldShowConnectionNotice.value) return ''
    if (store.connectionStatus === 'reconnecting') return t('networkReconnecting')
    if (store.connectionStatus === 'disconnected') return t('networkDisconnected')
    return ''
  })

  function showWarning(status: typeof store.connectionStatus) {
    if (store.appClosing) return
    toast.warning(t(status === 'reconnecting' ? 'networkReconnectingToast' : 'networkDisconnectedToast'))
  }

  function clearInitialConnectionNoticeTimer() {
    if (initialConnectionNoticeTimer !== undefined) {
      window.clearTimeout(initialConnectionNoticeTimer)
      initialConnectionNoticeTimer = undefined
    }
  }

  function scheduleInitialConnectionNotice(sessionId: string | undefined) {
    if (showInitialConnectionNotice.value || initialConnectionNoticeTimer !== undefined) return
    const timer = window.setTimeout(() => {
      if (initialConnectionNoticeTimer !== timer) return
      initialConnectionNoticeTimer = undefined
      if (store.appClosing || sessionId !== store.currentSessionId || !store.connectionRequested || store.connectionStatus === 'connected') return
      showInitialConnectionNotice.value = true
      showWarning(store.connectionStatus)
    }, INITIAL_CONNECTION_NOTICE_DELAY_MS)
    initialConnectionNoticeTimer = timer
  }

  watch(
    [() => store.connectionStatus, () => store.currentSessionId, () => store.connectionRequested, () => store.appClosing],
    ([status, sessionId, requested, closing], [previousStatus, previousSessionId]) => {
      if (closing || !requested || sessionId !== previousSessionId) {
        hasConnectedOnce.value = false
        showInitialConnectionNotice.value = false
        clearInitialConnectionNoticeTimer()
      }
      if (closing || !requested) return
      if (status === 'connected') {
        hasConnectedOnce.value = true
        showInitialConnectionNotice.value = false
        clearInitialConnectionNoticeTimer()
        return
      }
      if (!hasConnectedOnce.value) {
        scheduleInitialConnectionNotice(sessionId)
        return
      }
      if (status !== previousStatus) showWarning(status)
    },
    { immediate: true },
  )

  watch(() => store.appClosing, closing => {
    if (closing) {
      hasConnectedOnce.value = false
      showInitialConnectionNotice.value = false
      clearInitialConnectionNoticeTimer()
    }
  }, { flush: 'sync' })

  onUnmounted(() => {
    clearInitialConnectionNoticeTimer()
  })

  return {
    networkStatusText,
  }
}
