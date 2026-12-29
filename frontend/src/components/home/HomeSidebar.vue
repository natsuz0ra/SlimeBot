<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowDown, CalendarClock, ChevronDown, ChevronUp, CircleAlert, CircleArrowUp, Folder, MessageSquareText, Moon, PanelLeftClose, Pin, Plus, RotateCw, Search, SlidersHorizontal, SquarePen, Sun } from 'lucide-vue-next'
import type { SessionItem } from '@/api/chat'
import PlatformIcon from '@/components/ui/PlatformIcon.vue'
import AppLogo from '@/components/ui/AppLogo.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import SidebarDirectoryFilter, { type DirectoryFilterOption } from '@/components/home/SidebarDirectoryFilter.vue'
import SidebarSessionRow from '@/components/home/SidebarSessionRow.vue'
import { useChatStore } from '@/stores/chat'
import { buildSidebarSessionGroups, type SessionGroup } from '@/utils/sessionGroups'
import { groupPlatformSessions, isMessagePlatformSessionId } from '@/utils/messagePlatformSessions'
import { detectMacPlatform, formatActionShortcut, formatTooltipWithShortcut } from '@/utils/shortcuts'
import { useShortcutSettings } from '@/composables/useShortcutSettings'
import { useResizablePanel } from '@/composables/home/useResizablePanel'
import type { UpdateJobStatus } from '@/types/update'
import { formatUpdateBytes } from '@/utils/updateStatus'

const INITIAL_GROUP_SESSION_COUNT = 6

const props = defineProps<{
  tasksActive?: boolean
  sessions: SessionItem[]
  currentSessionId?: string
  isDark: boolean
  hasUpdateNotice: boolean
  updateAvailable?: boolean
  updateLatestVersion?: string
  updateCanApply?: boolean
  updateJob: UpdateJobStatus
  setSidebarListRef: (el: unknown) => void
  draftSessionIds?: string[]
}>()

const emit = defineEmits<{
  createSession: [workingDirectory?: string]
  pickSession: [sessionId: string]
  toggleSessionMenu: [sessionId: string, event: MouseEvent]
  toggleSidebar: []
  toggleTheme: [event: MouseEvent]
  quickUpdate: []
  openSettings: []
  openSearch: []
  openTasks: []
}>()

const { t } = useI18n()
const store = useChatStore()
const isMac = detectMacPlatform()
const isDesktop = typeof window !== 'undefined' && Boolean(window.slimebotDesktop)
const { shortcutOverrides } = useShortcutSettings()
const toggleSidebarTooltip = computed(() =>
  formatTooltipWithShortcut(t('scheduleToggleSidebar'), formatActionShortcut('toggle-sidebar', isMac, isDesktop, shortcutOverrides.value)),
)
const newChatTooltip = computed(() =>
  formatTooltipWithShortcut(t('shortcutNewChat'), formatActionShortcut('new-session', isMac, isDesktop, shortcutOverrides.value)),
)
const searchTooltip = computed(() =>
  formatTooltipWithShortcut(t('chatSearch'), formatActionShortcut('toggle-search', isMac, isDesktop, shortcutOverrides.value)),
)
const settingsTooltip = computed(() =>
  formatTooltipWithShortcut(t('settings'), formatActionShortcut('toggle-settings', isMac, isDesktop, shortcutOverrides.value)),
)
const updateLoading = computed(() => props.updateJob.phase === 'downloading' || props.updateJob.phase === 'checking')
const updateInstalling = computed(() => props.updateJob.phase === 'installing' || props.updateJob.phase === 'restarting')
const updateButtonState = computed(() => {
  if (updateLoading.value) return 'download'
  if (updateInstalling.value) return 'installing'
  if (props.updateJob.phase === 'ready' || props.updateJob.phase === 'failed') return props.updateJob.phase
  return props.updateAvailable ? 'available' : ''
})
const updateTooltip = computed(() => {
  const job = props.updateJob
  const version = job.phase === 'idle' ? props.updateLatestVersion : job.target || props.updateLatestVersion
  const versionSuffix = version ? ` ${version}` : ''
  if (job.phase === 'checking') return t('updateQuickChecking')
  if (job.phase === 'downloading') {
    const downloaded = formatUpdateBytes(job.downloadedBytes)
    return job.totalBytes > 0
      ? t('updateQuickProgress', { version: versionSuffix, percent: job.progressPercent, downloaded, total: formatUpdateBytes(job.totalBytes) })
      : t('updateQuickUnknownTotal', { version: versionSuffix, downloaded })
  }
  if (job.phase === 'ready') return version ? t('updateQuickReadyVersion', { version }) : t('updateQuickReady')
  if (updateInstalling.value) return t('updateQuickInstalling', { version: versionSuffix })
  if (job.phase === 'failed') return t('updateQuickFailed')
  if (props.updateCanApply === false) return t('updateManualOnly')
  return version ? t('updateQuickActionVersion', { version }) : t('updateQuickAction')
})

const SIDEBAR_COLLAPSED_GROUPS_KEY = 'slimebot:sidebar-collapsed-groups'

function readStoredCollapsedGroups(): string[] {
  if (typeof window === 'undefined') return []
  try {
    const raw = window.localStorage.getItem(SIDEBAR_COLLAPSED_GROUPS_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? [...new Set(parsed.filter((item): item is string => typeof item === 'string'))] : []
  } catch {
    return []
  }
}

function writeStoredCollapsedGroups(groups: string[]) {
  if (typeof window === 'undefined') return
  const normalized = [...new Set(groups)]
  void window.slimebotDesktop?.setCollapsedSidebarGroups?.(normalized).catch(() => {})
  try {
    if (normalized.length) window.localStorage.setItem(SIDEBAR_COLLAPSED_GROUPS_KEY, JSON.stringify(normalized))
    else window.localStorage.removeItem(SIDEBAR_COLLAPSED_GROUPS_KEY)
  } catch {
    // Ignore storage quota or private mode errors.
  }
}

const collapsed = ref<string[]>(readStoredCollapsedGroups())
let collapsedInteracted = false
if (typeof window !== 'undefined') {
  void window.slimebotDesktop?.getCollapsedSidebarGroups?.().then(saved => {
    if (collapsedInteracted || !Array.isArray(saved)) return
    collapsed.value = [...new Set(saved.filter((item): item is string => typeof item === 'string'))]
  }).catch(() => {})
}
const platformCollapsed = ref(true)
const expandedPlatforms = ref<string[]>([])
const expandedPlatformSessions = ref(new Set<string>())
const groupSessionLimits = ref<Record<string, number>>({})
const pinnedCollapsed = ref(false)
const directoryFilter = ref('all')
const filteredDirectory = computed(() => directoryFilter.value.startsWith('dir:') ? directoryFilter.value.slice(4) : undefined)
const nonPlatformSessions = computed(() => props.sessions.filter(session => !isMessagePlatformSessionId(session.id)))
const hasDraft = (id: string) => (props.draftSessionIds ?? []).includes(id)
const sidebarGroups = computed(() => buildSidebarSessionGroups(
  nonPlatformSessions.value,
  t('workspaceUnclassified'),
  filteredDirectory.value,
  hasDraft,
))
const directoryOptions = computed<DirectoryFilterOption[]>(() => [
  { value: 'all', label: t('sessionAllDirectories'), count: nonPlatformSessions.value.length, isAll: true },
  ...sidebarGroups.value.directories.map(group => ({
    value: `dir:${group.path}`,
    label: group.name,
    path: group.path || undefined,
    count: group.sessions.length,
  })),
])
watch(directoryOptions, options => {
  if (!options.some(option => option.value === directoryFilter.value)) directoryFilter.value = 'all'
})
const platformGroups = computed(() => groupPlatformSessions(props.sessions, t))
const totalPlatformSessionCount = computed(() => platformGroups.value.reduce((sum, group) => sum + group.sessions.length, 0))
const {
  width: sidebarWidth,
  resizing: sidebarResizing,
  startResize: startSidebarResize,
  resetWidth: resetSidebarWidth,
} = useResizablePanel({
  storageKey: 'slimebot:sidebar-width',
  defaultWidth: 222,
  minWidth: 190,
  maxWidth: () => (typeof window === 'undefined' ? 420 : Math.min(440, Math.round(window.innerWidth * 0.4))),
  edge: 'right',
})

function sessionLimit(path: string) {
  return groupSessionLimits.value[path] || INITIAL_GROUP_SESSION_COUNT
}

function visibleSessions(group: SessionGroup) {
  return group.sessions.slice(0, sessionLimit(group.path))
}

function isGroupExpanded(path: string) {
  return !collapsed.value.includes(path)
}

function showMoreSessions(group: SessionGroup) {
  groupSessionLimits.value[group.path] = Math.min(group.sessions.length, sessionLimit(group.path) + INITIAL_GROUP_SESSION_COUNT)
}

function showFewerSessions(path: string) {
  delete groupSessionLimits.value[path]
}

function toggleGroup(path: string) {
  collapsedInteracted = true
  const target = collapsed
  if (isGroupExpanded(path)) {
    target.value = [...target.value, path]
    showFewerSessions(path)
  } else {
    target.value = target.value.filter((item) => item !== path)
  }
  writeStoredCollapsedGroups(target.value)
}

function isPlatformExpanded(platform: string) {
  return expandedPlatforms.value.includes(platform)
}

function togglePlatformGroup(platform: string) {
  if (isPlatformExpanded(platform)) {
    expandedPlatforms.value = expandedPlatforms.value.filter((item) => item !== platform)
    expandedPlatformSessions.value.delete(platform)
  } else {
    expandedPlatforms.value = [...expandedPlatforms.value, platform]
  }
}

function togglePlatformSessions(platform: string) {
  if (!expandedPlatformSessions.value.delete(platform)) expandedPlatformSessions.value.add(platform)
}

</script>

<template>
  <aside
    class="sidebar-panel relative flex flex-col z-30"
    :class="{ 'sidebar-panel--resizing': sidebarResizing }"
    :style="{ '--sidebar-width': `${sidebarWidth}px` }"
  >
    <div class="sidebar-header desktop-drag flex shrink-0 items-center justify-between px-2.5 h-10">
      <div class="flex items-center gap-1.5 min-w-0">
        <button
          type="button"
          class="sidebar-header-btn sb-text-muted w-7 h-7 flex shrink-0 items-center justify-center rounded-lg transition-colors duration-150 cursor-pointer"
          :aria-label="t('scheduleToggleSidebar')"
          v-tooltip="toggleSidebarTooltip"
          @click="emit('toggleSidebar')"
        >
          <PanelLeftClose :size="17" :stroke-width="1.75" aria-hidden="true" />
        </button>
        <AppLogo :size="20" />
        <span class="sb-text-primary text-[15px] font-semibold brand-tech-font sidebar-brand-name truncate">SlimeBot</span>
      </div>

      <div class="flex items-center gap-0.5 flex-shrink-0">
        <button
          type="button"
          class="sidebar-header-btn sb-text-muted w-7 h-7 flex items-center justify-center rounded-lg transition-all duration-150 cursor-pointer group"
          :aria-label="t('shortcutNewChat')"
          v-tooltip="newChatTooltip"
          @click="emit('createSession', filteredDirectory || undefined)"
        >
          <Plus :size="18" :stroke-width="1.75" class="group-hover:scale-110 transition-transform duration-150" aria-hidden="true" />
        </button>
        <button
          type="button"
          class="sidebar-header-btn sb-text-muted w-7 h-7 flex items-center justify-center rounded-lg transition-all duration-150 cursor-pointer group"
          :aria-label="t('chatSearch')"
          v-tooltip="searchTooltip"
          @click="emit('openSearch')"
        >
          <Search :size="17" :stroke-width="1.75" class="group-hover:scale-110 transition-transform duration-150" aria-hidden="true" />
        </button>
      </div>
    </div>

    <nav class="sidebar-primary-nav motion-cascade" :aria-label="t('scheduleNavigation')">
      <button type="button" class="sidebar-task-link" :class="{ active: tasksActive }" :aria-current="tasksActive ? 'page' : undefined" @click="emit('openTasks')">
        <CalendarClock :size="19" :stroke-width="1.75" aria-hidden="true" />
        <span>{{ t('scheduleSettings') }}</span>
      </button>
    </nav>
    <div :ref="setSidebarListRef" class="sidebar-scroll-area flex-1 overflow-y-auto overflow-x-hidden py-2 px-1">
      <div v-if="directoryOptions.length > 2 || directoryFilter !== 'all'" class="px-1 pb-2">
        <SidebarDirectoryFilter
          v-model="directoryFilter"
          :options="directoryOptions"
          :label="t('sessionAllDirectories')"
          :clear-label="t('sessionClearDirectoryFilter')"
        />
      </div>
      <section v-if="sidebarGroups.pinnedSessions.length" class="motion-cascade mb-1 border-b border-[var(--border-subtle)] pb-1">
        <button
          type="button" class="workspace-group flex h-9 w-full items-center gap-1.5 rounded-lg px-2 text-left text-sm font-semibold cursor-pointer"
          :aria-expanded="!pinnedCollapsed" @click="pinnedCollapsed = !pinnedCollapsed"
        >
          <Pin :size="14" :stroke-width="1.75" aria-hidden="true" />
          {{ t('sessionPinned') }} <span class="sb-text-muted ml-1 text-xs">{{ sidebarGroups.pinnedSessions.length }}</span>
        </button>
        <div class="desktop-accordion" :data-collapsed="pinnedCollapsed" :inert="pinnedCollapsed">
          <div class="workspace-session-list ml-3.5 mt-0.5 space-y-0.5 border-l pl-2">
          <SidebarSessionRow
            v-for="item in sidebarGroups.pinnedSessions" :key="item.id" :item="item" :active="item.id === currentSessionId" :has-draft="hasDraft(item.id)"
            @pick="emit('pickSession', item.id)" @menu="emit('toggleSessionMenu', item.id, $event)"
          />
          </div>
        </div>
      </section>
      <section v-for="(group, index) in sidebarGroups.directoryGroups" :style="{ '--reveal-index': index + 2 }" :key="group.path || 'unclassified'" class="motion-cascade mb-1">
        <div class="workspace-group-row mx-0.5 flex h-9 items-center gap-1 rounded-lg px-1 min-w-0">
          <button
            type="button"
            class="workspace-group-trigger flex h-full flex-1 min-w-0 items-center gap-1.5 rounded-md px-0.5 text-left text-sm font-semibold cursor-pointer"
            v-tooltip="{ text: group.path || group.name, truncate: !group.path }"
            :aria-expanded="isGroupExpanded(group.path)"
            @click="toggleGroup(group.path)"
          >
            <Folder :size="18" :stroke-width="1.75" class="flex-shrink-0" aria-hidden="true" />
            <span class="min-w-0 truncate">{{ group.name }}</span>
          </button>
          <button
            v-if="group.path"
            type="button"
            class="workspace-group-add flex h-7 w-7 shrink-0 items-center justify-center rounded-md opacity-65 transition-colors hover:opacity-100 focus-visible:opacity-100 cursor-pointer"
            v-tooltip="t('workspaceNewChat')"
            :aria-label="t('workspaceNewChat')"
            @click.stop="emit('createSession', group.path)"
          ><SquarePen :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
        </div>
        <div class="desktop-accordion" :data-collapsed="!isGroupExpanded(group.path)" :inert="!isGroupExpanded(group.path)">
          <div class="workspace-session-list ml-3.5 mt-0.5 space-y-0.5 border-l pl-2">
          <SidebarSessionRow
            v-for="item in visibleSessions(group)" :key="item.id" :item="item" :active="item.id === currentSessionId" :has-draft="hasDraft(item.id)"
            @pick="emit('pickSession', item.id)" @menu="emit('toggleSessionMenu', item.id, $event)"
          />
          <div v-if="group.sessions.length > INITIAL_GROUP_SESSION_COUNT" class="workspace-session-actions w-full">
            <button
              v-if="visibleSessions(group).length < group.sessions.length"
              type="button"
              class="workspace-session-more flex h-8 w-full items-center rounded-lg px-2 text-left text-xs cursor-pointer"
              @click="showMoreSessions(group)"
            >{{ t('workspaceShowMore') }}</button>
            <button
              v-else-if="sessionLimit(group.path) > INITIAL_GROUP_SESSION_COUNT"
              type="button"
              class="workspace-session-more flex h-8 w-full items-center rounded-lg px-2 text-left text-xs cursor-pointer"
              @click="showFewerSessions(group.path)"
            >{{ t('workspaceShowLess') }}</button>
          </div>
          </div>
        </div>
      </section>

      <button
        v-if="store.hasMoreSessions"
        type="button"
        class="workspace-load-more flex w-full items-center justify-center gap-2 rounded-lg py-2 text-xs cursor-pointer disabled:cursor-default"
        :disabled="store.loadingMoreSessions"
        @click="store.loadMoreSessions()"
      >
        <LoadingSpinner v-if="store.loadingMoreSessions" size-class="size-4" />
        {{ t('workspaceLoadMoreSessions') }}
      </button>
    </div>

    <section v-if="platformGroups.length" class="platform-dock shrink-0">
      <div class="px-2 py-1.5">
        <button
          type="button"
          class="platform-dock-trigger flex h-9 w-full min-w-0 items-center gap-2.5 rounded-xl px-3 text-left text-sm transition-all duration-150 cursor-pointer"
          :aria-expanded="!platformCollapsed"
          @click="platformCollapsed = !platformCollapsed"
        >
          <MessageSquareText :size="18" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
          <span class="min-w-0 flex-1 truncate font-medium">{{ t('messagePlatformSettings') }}</span>
          <span class="platform-dock-count shrink-0 text-xs font-medium">{{ totalPlatformSessionCount }}</span>
          <ChevronUp :size="14" :stroke-width="1.75" class="shrink-0 transition-transform duration-150" :class="platformCollapsed ? '' : 'rotate-180'" aria-hidden="true" />
        </button>
      </div>
      <div class="desktop-accordion" :data-collapsed="platformCollapsed" :inert="platformCollapsed">
        <div class="min-w-0">
          <div class="platform-dock-panel sidebar-scroll-area max-h-[42vh] overflow-y-auto overflow-x-hidden px-1 py-1.5">
            <div v-for="group in platformGroups" :key="group.platform" class="px-0.5">
              <button
                type="button"
                class="workspace-group flex h-8 w-full min-w-0 items-center gap-1.5 rounded-lg px-1.5 text-left text-sm font-normal cursor-pointer"
                v-tooltip.truncate="group.label"
                :aria-expanded="isPlatformExpanded(group.platform)"
                @click="togglePlatformGroup(group.platform)"
              >
                <ChevronDown :size="12" :stroke-width="1.75" class="shrink-0 transition-transform duration-150" :class="!isPlatformExpanded(group.platform) ? '-rotate-90' : ''" aria-hidden="true" />
                <PlatformIcon :platform="group.platform" :size="15" />
                <span class="min-w-0 truncate">{{ group.label }}</span>
                <span class="sb-text-muted ml-auto shrink-0 px-1 text-xs font-medium">{{ group.sessions.length }}</span>
              </button>
              <div class="desktop-accordion" :data-collapsed="!isPlatformExpanded(group.platform)" :inert="!isPlatformExpanded(group.platform)">
                <div class="workspace-session-list ml-3.5 mt-0.5 space-y-0.5 border-l pl-2">
                  <SidebarSessionRow
                    v-for="item in expandedPlatformSessions.has(group.platform) ? group.sessions : group.sessions.slice(0, INITIAL_GROUP_SESSION_COUNT)"
                    :key="item.id" :item="item" :active="item.id === currentSessionId"
                    @pick="emit('pickSession', item.id)" @menu="emit('toggleSessionMenu', item.id, $event)"
                  />
                  <button
                    v-if="group.sessions.length > INITIAL_GROUP_SESSION_COUNT"
                    type="button"
                    class="workspace-session-more flex h-8 w-full items-center rounded-lg px-2 text-left text-xs cursor-pointer"
                    @click="togglePlatformSessions(group.platform)"
                  >{{ t(expandedPlatformSessions.has(group.platform) ? 'workspaceShowLess' : 'workspaceShowMore') }}</button>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>

    <div class="sidebar-footer p-2">
      <div class="flex items-center gap-1">
        <button
          type="button"
          class="settings-action-btn flex-1 min-w-0 flex items-center gap-2.5 px-3 h-9 rounded-xl text-sm transition-all duration-150 cursor-pointer"
          v-tooltip="settingsTooltip"
          @click="emit('openSettings')"
        >
          <SlidersHorizontal :size="19" :stroke-width="1.75" aria-hidden="true" />
          <span class="font-medium truncate">{{ t('settings') }}</span>
          <span v-if="hasUpdateNotice" class="update-notice-dot" aria-hidden="true" />
        </button>
        <span
          v-if="updateButtonState"
          class="sidebar-quick-update-slot"
          :data-installing="updateInstalling"
          :data-dark="isDark"
          v-tooltip="updateInstalling ? updateTooltip : undefined"
        >
          <button
            type="button"
            class="sidebar-quick-update-btn"
            :data-state="updateButtonState"
            :disabled="updateInstalling"
            :aria-label="updateTooltip"
            v-tooltip="updateInstalling ? undefined : updateTooltip"
            @click="emit('quickUpdate')"
          >
            <template v-if="updateLoading">
              <svg
                class="sidebar-update-ring"
                :class="{ 'sidebar-update-ring-indeterminate': updateJob.totalBytes <= 0 }"
                viewBox="0 0 32 32"
                fill="none"
                stroke-width="2"
                aria-hidden="true"
              >
                <circle class="sidebar-update-ring-track" cx="16" cy="16" r="14" />
                <circle
                  v-if="updateJob.totalBytes <= 0 || updateJob.progressPercent > 0"
                  class="sidebar-update-ring-arc"
                  cx="16" cy="16" r="14"
                  pathLength="100"
                  stroke-linecap="round"
                  :stroke-dasharray="`${updateJob.totalBytes > 0 ? updateJob.progressPercent : 24} 100`"
                />
              </svg>
              <ArrowDown :size="14" :stroke-width="2" aria-hidden="true" />
            </template>
            <RotateCw v-else-if="updateButtonState === 'ready'" :size="15" :stroke-width="2" aria-hidden="true" />
            <LoadingSpinner v-else-if="updateInstalling" size-class="size-4 motion-reduce:animate-none" tone="current" />
            <CircleAlert v-else-if="updateButtonState === 'failed'" :size="17" :stroke-width="2" aria-hidden="true" />
            <CircleArrowUp v-else :size="18" :stroke-width="2" aria-hidden="true" />
          </button>
        </span>
        <button
          type="button"
          class="sidebar-theme-btn sb-text-muted w-9 h-9 flex items-center justify-center rounded-xl transition-all duration-150 cursor-pointer flex-shrink-0"
          v-tooltip="t('toggleTheme')"
          :aria-label="t('toggleTheme')"
          @click="emit('toggleTheme', $event)"
        >
          <component :is="isDark ? Sun : Moon" :size="19" :stroke-width="1.75" aria-hidden="true" />
        </button>
      </div>
    </div>
    <div
      class="sidebar-resize-handle"
      :class="{ 'is-resizing': sidebarResizing }"
      role="separator"
      aria-orientation="vertical"
      :aria-label="t('workspaceResize')"
      @pointerdown="startSidebarResize($event)"
      @dblclick="resetSidebarWidth"
    />
  </aside>
</template>

<style scoped>
.sidebar-scroll-area {
  scrollbar-width: none;
  -ms-overflow-style: none;
}
.sidebar-scroll-area::-webkit-scrollbar {
  display: none;
  width: 0;
  height: 0;
}

.sidebar-primary-nav { padding: 8px 8px 4px; }
.sidebar-task-link { width: 100%; display: flex; align-items: center; gap: 10px; padding: 8px 10px; border-radius: 8px; font-size: 13px; font-weight: 500; color: var(--text-secondary); cursor: pointer; transition: background 150ms, color 150ms; }
.sidebar-task-link:hover { background: var(--bg-hover); color: var(--text-primary); }
.sidebar-task-link.active { background: var(--primary-alpha-10); color: var(--sb-brand); font-weight: 600; }
.sidebar-task-link:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: -2px; }

.workspace-group-row { color: var(--text-primary); transition: background 150ms ease, color 150ms ease; }
.workspace-group-row:hover, .workspace-group-row:focus-within { background: var(--bg-hover); }
.workspace-group-trigger { color: var(--text-primary); }
.workspace-group-trigger:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: -2px; }
.workspace-group { color: var(--text-primary); transition: background 150ms ease, color 150ms ease; }
.workspace-group:hover, .workspace-group:focus-visible { color: var(--text-primary); background: var(--bg-hover); }
.workspace-group-add { color: var(--text-muted); }
.workspace-group-add:hover, .workspace-group-add:focus-visible { color: var(--sb-brand); background: var(--primary-alpha-10); }
.workspace-group-add:focus-visible, .platform-dock-trigger:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: -2px; }
.platform-dock { border-top: 1px solid var(--sidebar-border); }
.platform-dock-panel { border-top: 1px solid var(--border-subtle); }
.platform-dock-trigger { color: var(--text-secondary); }
.platform-dock-trigger:hover, .platform-dock-trigger:focus-visible { background: var(--bg-hover); color: var(--text-primary); }
.platform-dock-count { color: var(--text-muted); }
.workspace-session-list { border-color: var(--border-subtle); }
.workspace-session-more, .workspace-load-more { color: var(--text-muted); transition: background 150ms ease, color 150ms ease; }
.workspace-session-more:hover, .workspace-session-more:focus-visible, .workspace-load-more:hover:not(:disabled), .workspace-load-more:focus-visible { color: var(--text-primary); background: var(--bg-hover); }
.update-notice-dot {
  width: 7px;
  height: 7px;
  flex: 0 0 auto;
  border-radius: 999px;
  background: #ef4444;
  box-shadow: 0 0 0 2px var(--sidebar-bg);
}
.sidebar-quick-update-slot {
  display: flex;
  flex: 0 0 32px;
  height: 32px;
}
.sidebar-quick-update-slot[data-installing="true"] {
  cursor: not-allowed;
}
.sidebar-quick-update-btn {
  position: relative;
  display: grid;
  place-items: center;
  box-sizing: border-box;
  padding: 0;
  line-height: 0;
  width: 32px;
  height: 32px;
  border: 1px solid transparent;
  border-radius: 50%;
  cursor: pointer;
  transition: background-color 150ms ease, color 150ms ease, border-color 150ms ease;
}
.sidebar-quick-update-btn > svg:not(.sidebar-update-ring) {
  position: absolute;
  top: 50%;
  left: 50%;
  translate: -50% -50%;
}
.sidebar-quick-update-btn:disabled {
  pointer-events: none;
}
.sidebar-quick-update-btn[data-state="available"] {
  color: var(--tool-success-dot);
  background: var(--tool-success-bg);
  border-color: var(--tool-success-border);
}
.sidebar-quick-update-btn[data-state="available"]:hover {
  color: var(--tool-success-text);
  background: var(--tool-success-bg-hover);
}
.sidebar-quick-update-btn[data-state="download"],
.sidebar-quick-update-btn[data-state="installing"] {
  color: var(--sb-brand);
  background: var(--primary-alpha-08);
}
.sidebar-quick-update-slot[data-dark="true"] .sidebar-quick-update-btn[data-state="download"],
.sidebar-quick-update-slot[data-dark="true"] .sidebar-quick-update-btn[data-state="installing"] {
  background: var(--tool-running-bg);
}
.sidebar-quick-update-btn[data-state="ready"] {
  color: white;
  background: #16a34a;
}
.sidebar-quick-update-slot[data-dark="true"] .sidebar-quick-update-btn[data-state="ready"] {
  color: #052e16;
  background: #4ade80;
}
.sidebar-quick-update-btn[data-state="failed"] {
  color: var(--tool-error-text);
  background: var(--tool-error-bg);
  border-color: var(--tool-error-border);
}
.sidebar-update-ring {
  position: absolute;
  inset: -1px;
  width: 32px;
  height: 32px;
  transform: rotate(-90deg);
  pointer-events: none;
}
.sidebar-update-ring-track { stroke: var(--primary-alpha-18); }
.sidebar-update-ring-arc {
  stroke: var(--sb-brand);
  transition: stroke-dasharray 180ms ease-out;
}
.sidebar-update-ring-indeterminate { animation: sidebar-update-spin 1.15s linear infinite; }
@keyframes sidebar-update-spin {
  to { transform: rotate(270deg); }
}
@media (prefers-reduced-motion: reduce) {
  .sidebar-quick-update-btn, .sidebar-update-ring-arc { transition: none; }
  .sidebar-update-ring-indeterminate { animation: none; }
}
.sidebar-quick-update-btn:focus-visible,
.sidebar-theme-btn:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
}
.sidebar-theme-btn:hover,
.sidebar-header-btn:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.sidebar-resize-handle {
  position: absolute;
  top: 0;
  right: -3px;
  bottom: 0;
  width: 7px;
  z-index: 40;
  cursor: col-resize;
  -webkit-app-region: no-drag;
}
.sidebar-resize-handle::after {
  content: '';
  position: absolute;
  top: 0;
  bottom: 0;
  left: 3px;
  width: 2px;
  background: transparent;
  transition: background 140ms ease;
}
.sidebar-resize-handle:hover::after,
.sidebar-resize-handle.is-resizing::after {
  background: var(--primary-alpha-38);
}
</style>

<style>
.workspace-session-row { color: var(--text-secondary); border: 1px solid transparent; transition: background 150ms ease, color 150ms ease, border-color 150ms ease; }
.workspace-session-row:hover, .workspace-session-row:focus-within { color: var(--text-primary); background: var(--bg-hover); }
.workspace-session-row-active { color: var(--sb-brand); background: var(--primary-alpha-08); border-color: var(--primary-alpha-18); }
.workspace-session-row--draft::before { content: ''; position: absolute; left: 0; top: 50%; width: 3px; height: 16px; transform: translateY(-50%); border-radius: 0 999px 999px 0; background: var(--draft-highlight); pointer-events: none; }
.workspace-session-row--draft .session-active-indicator { background: var(--draft-highlight); }
.workspace-session-row-active:hover, .workspace-session-row-active:focus-within { color: var(--sb-brand); background: var(--primary-alpha-10); }
.session-running-spinner.loading-spinner-accent { color: var(--text-muted); }
.session-unread-dot { background: var(--sb-brand); }
@media (prefers-reduced-motion: reduce) { .session-running-spinner { animation-duration: 2.5s; } }
.workspace-session-row-active .workspace-session-main { font-weight: 600; }
.workspace-session-main:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: -2px; }
.workspace-session-menu { color: var(--text-muted); }
.workspace-session-menu:hover, .workspace-session-menu:focus-visible { color: var(--text-primary); background: var(--bg-hover); }
</style>
