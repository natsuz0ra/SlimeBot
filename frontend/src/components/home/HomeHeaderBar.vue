<script setup lang="ts">
import { computed, ref } from 'vue'
import { ChevronDown, Download, Folder, History, PanelLeftOpen, Pencil, Pin, PinOff, RotateCcw, ShieldOff, Trash2 } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { SessionItem } from '@/api/chat'
import TruncationTooltip from '@/components/ui/TruncationTooltip.vue'
import PlatformIcon from '@/components/ui/PlatformIcon.vue'
import { platformFromSessionId } from '@/utils/messagePlatformSessions'
import { workspaceDirectoryName } from '@/utils/sessionGroups'
import { detectMacPlatform, formatActionShortcut, formatTooltipWithShortcut } from '@/utils/shortcuts'
import { useShortcutSettings } from '@/composables/useShortcutSettings'

const props = defineProps<{
  currentSession?: SessionItem
  workingDirectory?: string
  canManageCurrentSession: boolean
  topMenuVisible: boolean
  sidebarOpen?: boolean
  networkStatusText: string
  connectionStatus: string
  acpAgentName?: string
}>()

const emit = defineEmits<{
  toggleSidebar: []
  'update:topMenuVisible': [visible: boolean]
  renameCurrent: []
  pinCurrent: []
  exportCurrent: []
  removeCurrent: []
  openCheckpoints: []
  clearPrivacyMappings: []
  resetACPSession: []
}>()

const { t } = useI18n()
const isMac = detectMacPlatform()
const isDesktop = typeof window !== 'undefined' && Boolean(window.slimebotDesktop)
const { shortcutOverrides } = useShortcutSettings()
const toggleSidebarTooltip = computed(() =>
  formatTooltipWithShortcut(t('scheduleToggleSidebar'), formatActionShortcut('toggle-sidebar', isMac, isDesktop, shortcutOverrides.value)),
)
const titleButton = ref<HTMLButtonElement>()
const effectiveWorkingDirectory = computed(() => props.currentSession?.workingDirectory?.trim() || props.workingDirectory?.trim() || '')
const projectName = computed(() => workspaceDirectoryName(effectiveWorkingDirectory.value))
const platform = computed(() => platformFromSessionId(props.currentSession?.id))

function toggleTopMenu() {
  emit('update:topMenuVisible', !props.topMenuVisible)
}

function onRenameClick() {
  emit('renameCurrent')
  emit('update:topMenuVisible', false)
}

function dismissTopMenu() {
  if (!props.topMenuVisible) return
  titleButton.value?.focus()
  emit('update:topMenuVisible', false)
}

function onCheckpointsClick() {
  dismissTopMenu()
  emit('openCheckpoints')
}

function onClearPrivacyClick() {
  dismissTopMenu()
  emit('clearPrivacyMappings')
}
</script>

<template>
  <header class="header-bar desktop-drag relative z-30 flex items-center h-10 flex-shrink-0 px-3" @keydown.esc="dismissTopMenu">
    <span
      class="header-sidebar-toggle-wrap"
      :class="{ 'header-sidebar-toggle-wrap--hidden': sidebarOpen }"
      :aria-hidden="sidebarOpen ? 'true' : undefined"
    >
      <button
        type="button"
        class="sb-text-muted w-7 h-7 flex shrink-0 items-center justify-center rounded-lg hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] transition-colors duration-150 cursor-pointer"
        :tabindex="sidebarOpen ? -1 : 0"
        :aria-label="t('scheduleToggleSidebar')"
        v-tooltip="toggleSidebarTooltip"
        @click.stop="emit('toggleSidebar')"
      >
        <PanelLeftOpen :size="17" :stroke-width="1.75" aria-hidden="true" />
      </button>
    </span>

    <div class="min-w-0 flex flex-1 items-center gap-1.5 mr-2">
      <template v-if="projectName">
        <span class="header-project-crumb" v-tooltip="{ text: effectiveWorkingDirectory, truncate: effectiveWorkingDirectory === projectName }">
          <Folder :size="14" :stroke-width="1.75" class="header-project-icon" aria-hidden="true" />
          <span class="truncate">{{ projectName }}</span>
        </span>
        <span class="header-crumb-sep" aria-hidden="true">/</span>
      </template>
      <div v-if="currentSession && canManageCurrentSession" class="relative flex min-w-0 max-w-full items-center">
        <button
          ref="titleButton"
          type="button"
          :aria-expanded="topMenuVisible"
          class="group/tip flex min-w-0 items-center gap-1.5 px-2 py-1 rounded-lg transition-colors duration-150 cursor-pointer max-w-full header-title-btn"
          @click.stop="toggleTopMenu"
        >
          <PlatformIcon v-if="platform" :platform="platform" :size="15" />
          <TruncationTooltip
            inherit-group
            :text="currentSession.name"
            wrapper-class="min-w-0 flex-1 text-left"
            content-class="sb-text-primary text-sm font-semibold"
          />
          <ChevronDown
            :size="14"
            :stroke-width="1.75"
            class="sb-text-muted flex-shrink-0 transition-transform duration-200"
            :class="topMenuVisible ? 'rotate-180' : ''"
            aria-hidden="true"
          />
        </button>

        <Transition name="top-menu-pop">
          <div
            v-if="topMenuVisible"
            class="absolute top-[calc(100%+6px)] left-0 w-max min-w-44 max-w-[calc(100vw-2rem)] origin-top-left rounded-lg py-1 overflow-hidden z-[85] top-menu-glass"
            @click.stop
          >
            <button
              v-if="!platform"
              type="button"
              class="w-full flex items-center gap-2.5 px-3 h-9 text-sm cursor-pointer menu-item"
              @click="dismissTopMenu(); emit('pinCurrent')"
            >
              <component :is="currentSession.isPinned ? PinOff : Pin" :size="14" :stroke-width="1.75" aria-hidden="true" />
              {{ t(currentSession.isPinned ? 'sessionUnpin' : 'sessionPin') }}
            </button>
            <button
              type="button"
              class="w-full flex items-center gap-2.5 px-3 h-9 text-sm transition-colors duration-150 cursor-pointer menu-item"
              @click="onRenameClick"
            >
              <Pencil :size="14" :stroke-width="1.75" aria-hidden="true" />
              <span>{{ t('rename') }}</span>
            </button>
            <button
              type="button"
              class="w-full flex items-center gap-2.5 px-3 h-9 text-sm cursor-pointer menu-item"
              @click="dismissTopMenu(); emit('exportCurrent')"
            >
              <Download :size="14" :stroke-width="1.75" aria-hidden="true" />
              {{ t('sessionExport') }}
            </button>
            <button
              v-if="acpAgentName"
              type="button"
              class="w-full flex items-center gap-2.5 px-3 h-9 text-sm transition-colors duration-150 cursor-pointer menu-item"
              @click="dismissTopMenu(); emit('resetACPSession')"
            >
              <RotateCcw :size="14" :stroke-width="1.75" aria-hidden="true" />
              <span>{{ t('acpRestartSession') }}</span>
            </button>
            <button
              v-if="currentSession.workingDirectory?.trim()"
              type="button"
              class="w-full flex items-center gap-2.5 px-3 h-9 text-sm transition-colors duration-150 cursor-pointer menu-item"
              @click="onCheckpointsClick"
            >
              <History :size="14" :stroke-width="1.75" aria-hidden="true" />
              <span>{{ t('checkpoints.title') }}</span>
            </button>
            <button
              v-if="!platform"
              type="button"
              class="w-full flex items-center gap-2.5 px-3 h-9 text-sm text-left transition-colors duration-150 cursor-pointer menu-item"
              @click="onClearPrivacyClick"
            >
              <ShieldOff :size="14" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
              <span>{{ t('sessionPrivacyDestroyTitle') }}</span>
            </button>
            <button
              type="button"
              class="w-full flex items-center gap-2.5 px-3 h-9 text-sm border-t border-[var(--border-subtle)] transition-colors duration-150 cursor-pointer menu-item-danger"
              @click="emit('removeCurrent')"
            >
              <Trash2 :size="14" :stroke-width="1.75" aria-hidden="true" />
              <span>{{ t('delete') }}</span>
            </button>
          </div>
        </Transition>
      </div>
      <div
        v-else-if="currentSession"
        class="group/tip flex min-w-0 items-center gap-1.5 px-3 py-1.5 rounded-xl max-w-[260px]"
      >
        <PlatformIcon v-if="platform" :platform="platform" :size="15" />
        <TruncationTooltip
          inherit-group
          :text="currentSession.name"
          wrapper-class="min-w-0 flex-1"
          content-class="sb-text-primary text-sm font-semibold"
        />
      </div>
      <span v-else-if="projectName" class="sb-text-primary text-sm font-semibold truncate px-1">
        {{ t('newSession') }}
      </span>
      <span v-if="acpAgentName" class="acp-header-badge" v-tooltip="t('acpStatusHint')">ACP · {{ acpAgentName }}</span>
    </div>

    <div class="flex shrink-0 items-center gap-1.5">
      <div
        v-if="networkStatusText"
        class="flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-medium"
        :class="connectionStatus === 'reconnecting' ? 'status-warning' : 'status-error'"
      >
        <span class="w-1.5 h-1.5 rounded-full animate-pulse" :class="connectionStatus === 'reconnecting' ? 'bg-amber-400' : 'bg-red-400'" />
        <span class="max-sm:sr-only">{{ networkStatusText }}</span>
      </div>
      <slot name="right" />
    </div>
  </header>
</template>

<style scoped>
.header-bar {
  background: transparent;
  backdrop-filter: none;
}

/* Keep the header blur off the dropdown's ancestor. */
.header-bar::before {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  pointer-events: none;
  background: var(--glass-titlebar);
  backdrop-filter: var(--glass-blur-l1);
}

.header-project-crumb {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  max-width: 180px;
  flex-shrink: 1;
  color: var(--text-secondary);
  font-size: 13.5px;
  font-weight: 500;
  line-height: 1.25;
}

.header-project-icon {
  flex-shrink: 0;
  color: var(--text-muted);
}

.header-crumb-sep {
  flex-shrink: 0;
  margin: 0 2px;
  color: var(--text-muted);
  font-size: 13px;
  opacity: 0.65;
  user-select: none;
}

.acp-header-badge {
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  max-width: 160px;
  padding: 2px 7px;
  overflow: hidden;
  border: 1px solid var(--primary-alpha-22);
  border-radius: 6px;
  background: var(--primary-alpha-08);
  color: var(--sb-brand);
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.header-title-btn:focus-visible,
.top-menu-glass button:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
}
</style>
