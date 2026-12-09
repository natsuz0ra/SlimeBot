import { onScopeDispose, readonly, ref } from 'vue'

const now = ref(Date.now())
const clock = readonly(now)
let consumers = 0
let timer: ReturnType<typeof setInterval> | undefined

export function useSidebarSessionClock() {
  consumers += 1
  if (consumers === 1) {
    now.value = Date.now()
    timer = setInterval(() => {
      now.value = Date.now()
    }, 60_000)
  }

  onScopeDispose(() => {
    consumers -= 1
    if (consumers === 0) {
      clearInterval(timer)
      timer = undefined
    }
  })

  return clock
}
