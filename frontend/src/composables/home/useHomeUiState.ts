import { onMounted, onUnmounted, ref, watch } from 'vue'

const SIDEBAR_OPEN_STORAGE_KEY = 'slimebot:layout:sidebar-open'

function readStoredBoolean(key: string, fallback: boolean) {
  if (typeof localStorage === 'undefined') return fallback
  try {
    const raw = localStorage.getItem(key)
    if (raw === 'true') return true
    if (raw === 'false') return false
  } catch {
    // Ignore storage read errors.
  }
  return fallback
}

export function useHomeUiState() {
  const drawerOpen = ref(readStoredBoolean(SIDEBAR_OPEN_STORAGE_KEY, true))
  watch(drawerOpen, (open) => {
    if (typeof localStorage === 'undefined') return
    try {
      localStorage.setItem(SIDEBAR_OPEN_STORAGE_KEY, String(open))
    } catch {
      // Ignore storage write errors.
    }
  })
  const renameVisible = ref(false)
  const renameValue = ref('')
  const renameTargetId = ref('')
  const inputValue = ref('')
  const pendingFiles = ref<File[]>([])
  const loading = ref(false)
  const settingsVisible = ref(false)
  const activeSessionMenu = ref<{ id: string; x: number; y: number } | null>(null)
  const topMenuVisible = ref(false)
  const deleteConfirmVisible = ref(false)
  const deleteTargetId = ref('')

  function onGlobalClick() {
    activeSessionMenu.value = null
    topMenuVisible.value = false
  }

  function toggleSidebar() {
    drawerOpen.value = !drawerOpen.value
  }

  function toggleSessionMenu(sessionId: string, event: MouseEvent) {
    const target = event.currentTarget as HTMLElement | null
    if (!target) return
    const isContextMenu = event.type === 'contextmenu'
    if (!isContextMenu && activeSessionMenu.value?.id === sessionId) {
      activeSessionMenu.value = null
      return
    }
    const rect = target.getBoundingClientRect()
    const rawX = isContextMenu ? event.clientX + 4 : rect.right + 6
    const rawY = isContextMenu ? event.clientY + 4 : rect.top
    activeSessionMenu.value = {
      id: sessionId,
      x: Math.max(8, Math.min(rawX, window.innerWidth - 168)),
      y: Math.max(8, Math.min(rawY, window.innerHeight - 200)),
    }
  }

  onMounted(() => {
    document.addEventListener('click', onGlobalClick)
    document.addEventListener('contextmenu', onGlobalClick)
  })

  onUnmounted(() => {
    document.removeEventListener('click', onGlobalClick)
    document.removeEventListener('contextmenu', onGlobalClick)
  })

  return {
    drawerOpen,
    renameVisible,
    renameValue,
    renameTargetId,
    inputValue,
    pendingFiles,
    loading,
    settingsVisible,
    activeSessionMenu,
    topMenuVisible,
    deleteConfirmVisible,
    deleteTargetId,
    toggleSidebar,
    toggleSessionMenu,
  }
}
