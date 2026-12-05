<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import AppToast from '@/components/ui/AppToast.vue'
import DesktopCloseDialog from '@/components/home/DesktopCloseDialog.vue'
import ImageLightbox from '@/components/chat/ImageLightbox.vue'
import VoiceRecordingIndicator from '@/components/chat/VoiceRecordingIndicator.vue'
import { useTheme } from '@/composables/useTheme'
import { useLanguagePreference } from '@/composables/useLanguagePreference'

const { init } = useTheme()
const { loadLanguage } = useLanguagePreference()
const route = useRoute()
const skipFadeForChatSwitch = ref(false)
const closeDialogVisible = ref(false)
let disposeCloseListener: (() => void) | undefined

async function handleCloseConfirm(payload: { action: 'tray' | 'quit'; remember: boolean }) {
  closeDialogVisible.value = false
  await window.slimebotDesktop?.respondClose?.(payload)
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
  disposeCloseListener = window.slimebotDesktop?.onCloseRequested?.(() => {
    closeDialogVisible.value = true
  })
})

onUnmounted(() => {
  disposeCloseListener?.()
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
  <VoiceRecordingIndicator />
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
