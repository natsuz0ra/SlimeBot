<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import AppToast from '@/components/ui/AppToast.vue'
import DesktopCloseDialog from '@/components/home/DesktopCloseDialog.vue'
import ImageLightbox from '@/components/chat/ImageLightbox.vue'
import { useTheme } from '@/composables/useTheme'
import { useLanguagePreference } from '@/composables/useLanguagePreference'
import { useToast } from '@/composables/useToast'
import { useChatStore } from '@/stores/chat'

const { init } = useTheme()
const { loadLanguage } = useLanguagePreference()
const route = useRoute()
const store = useChatStore()
const toast = useToast()
const skipFadeForChatSwitch = ref(false)
const closeDialogVisible = ref(false)
let disposeDesktopListeners: (() => void)[] = []

function beginClosing() {
  store.setAppClosing(true)
}

function cancelClosing(error?: string) {
  if (!store.appClosing && error) toast.error(error)
  store.setAppClosing(false)
}

function onPageShow(event: PageTransitionEvent) {
  if (event.persisted) cancelClosing()
}

async function handleCloseConfirm(payload: { action: 'tray' | 'quit'; remember: boolean }) {
  closeDialogVisible.value = false
  const respond = window.slimebotDesktop?.respondClose
  if (!respond) return
  if (payload.action === 'quit') beginClosing()
  try {
    await respond(payload)
  } catch (error) {
    if (payload.action === 'quit') cancelClosing()
    if (error instanceof Error) toast.error(error.message)
  }
}

function normalizePath(pathLike: string | undefined) {
  if (!pathLike) return ''
  return pathLike.split('?')[0]!.split('#')[0]!
}

function isHomeWorkspacePath(pathLike: string | undefined) {
  const normalized = normalizePath(pathLike)
  return normalized.startsWith('/chat/') || normalized === '/tasks'
}

function resolveRouteComponentKey(pathLike: string | undefined) {
  if (isHomeWorkspacePath(pathLike)) return 'chat-home'
  return pathLike || ''
}

const routeTransitionName = computed(() => {
  if (skipFadeForChatSwitch.value) return 'route-none'
  return 'route-fade'
})
const routeTransitionMode = computed<'out-in' | undefined>(() => (skipFadeForChatSwitch.value ? undefined : 'out-in'))

watch(
  () => route.fullPath,
  (fullPath, previousFullPath) => {
    skipFadeForChatSwitch.value = isHomeWorkspacePath(previousFullPath) && isHomeWorkspacePath(fullPath)
  },
  { immediate: true },
)

onMounted(() => {
  init()
  void loadLanguage({ allowRemote: true })
  const desktop = window.slimebotDesktop
  disposeDesktopListeners = [
    desktop?.onCloseRequested?.(() => { closeDialogVisible.value = true }),
    desktop?.onAppClosing?.(beginClosing),
    desktop?.onAppClosingCancelled?.(cancelClosing),
  ].filter(listener => listener !== undefined)
  window.addEventListener('beforeunload', beginClosing)
  window.addEventListener('pagehide', beginClosing)
  window.addEventListener('pageshow', onPageShow)
})

onUnmounted(() => {
  disposeDesktopListeners.forEach(dispose => dispose())
  window.removeEventListener('beforeunload', beginClosing)
  window.removeEventListener('pagehide', beginClosing)
  window.removeEventListener('pageshow', onPageShow)
})
</script>

<template>
  <router-view v-slot="{ Component, route: currentRoute }">
    <Transition :name="routeTransitionName" :mode="routeTransitionMode">
      <component :is="Component" :key="resolveRouteComponentKey(currentRoute.fullPath)"
        v-bind="isHomeWorkspacePath(currentRoute.path) ? { desktopCloseDialogVisible: closeDialogVisible } : {}" />
    </Transition>
  </router-view>
  <DesktopCloseDialog v-model:visible="closeDialogVisible" @confirm="handleCloseConfirm" />
  <ImageLightbox />
  <AppToast />
</template>

<style>
.route-fade-enter-active,
.route-fade-leave-active {
  transition: opacity 120ms ease;
}

.route-fade-enter-from,
.route-fade-leave-to {
  opacity: 0;
}

.route-none-enter-active,
.route-none-leave-active {
  transition: none;
}

.route-none-enter-from,
.route-none-leave-to {
  opacity: 1;
}
@media (prefers-reduced-motion: reduce) {
  .route-fade-enter-active,
  .route-fade-leave-active { transition: none; }
}
</style>
