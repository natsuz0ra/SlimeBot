import { computed, nextTick, onUnmounted, ref, watch, type CSSProperties, type Ref, type WatchSource } from 'vue'

export function useSlidingIndicator(
  container: Ref<HTMLElement | null | undefined>,
  deps: WatchSource<unknown> | WatchSource<unknown>[],
  selector = 'button.active',
) {
  const rect = ref<{ left: number; top: number; width: number; height: number } | null>(null)
  const animate = ref(false)
  let rafId = 0

  function measure(allowAnimation: boolean) {
    const el = container.value
    const active = el?.querySelector<HTMLElement>(selector)
    if (!el || !active || (active.offsetWidth === 0 && active.offsetHeight === 0)) {
      rect.value = null
      animate.value = false
      return
    }
    const hadRect = rect.value !== null
    rect.value = {
      left: active.offsetLeft,
      top: active.offsetTop,
      width: active.offsetWidth,
      height: active.offsetHeight,
    }
    if (!allowAnimation || !hadRect) {
      animate.value = false
      if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(rafId)
      if (typeof requestAnimationFrame === 'function') {
        rafId = requestAnimationFrame(() => {
          animate.value = true
        })
      }
    } else {
      animate.value = true
    }
  }

  watch(container, (el, _, onCleanup) => {
    if (!el) {
      rect.value = null
      animate.value = false
      return
    }
    void nextTick(() => measure(false))
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(() => measure(false))
    observer.observe(el)
    onCleanup(() => {
      observer.disconnect()
      if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(rafId)
    })
  }, { immediate: true, flush: 'post' })

  watch(deps, () => {
    void nextTick(() => measure(true))
  }, { flush: 'post' })

  onUnmounted(() => {
    if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(rafId)
  })

  const indicatorStyle = computed<CSSProperties>(() => {
    if (!rect.value) return { opacity: 0 }
    return {
      width: `${rect.value.width}px`,
      height: `${rect.value.height}px`,
      transform: `translate3d(${rect.value.left}px, ${rect.value.top}px, 0)`,
      opacity: 1,
    }
  })

  return {
    indicatorStyle,
    indicatorAnimated: animate,
    syncIndicator: (allowAnimation = false) => void nextTick(() => measure(allowAnimation)),
  }
}
