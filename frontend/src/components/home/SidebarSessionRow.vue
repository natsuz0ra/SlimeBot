<script setup lang="ts">
import { Ellipsis } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SessionItem } from '@/api/chat'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import TruncationTooltip from '@/components/ui/TruncationTooltip.vue'
import { useSidebarSessionClock } from '@/composables/home/useSidebarSessionClock'
import { useChatStore } from '@/stores/chat'
import { formatCompactRelativeTime } from '@/utils/messageTime'
import { canManageSession } from '@/utils/messagePlatformSessions'

const props = defineProps<{ item: SessionItem; active: boolean; hasDraft?: boolean }>()
const emit = defineEmits<{ pick: []; menu: [event: MouseEvent] }>()
const { t, locale } = useI18n()
const store = useChatStore()
const now = useSidebarSessionClock()
const hasMenu = computed(() => canManageSession(props.item.id))
const running = computed(() => store.runningSessionIds.has(props.item.id))
const unread = computed(() => store.unreadSessionIds.has(props.item.id))
const relativeTime = computed(() => formatCompactRelativeTime(props.item.updatedAt, now.value, locale.value))
const draftLabel = computed(() => (props.hasDraft ? t('sessionHasDraft') : ''))

function openContextMenu(event: MouseEvent) {
  if (!hasMenu.value) return
  event.preventDefault()
  event.stopPropagation()
  emit('menu', event)
}
</script>

<template>
  <div
    class="workspace-session-row group group/tip relative flex h-9 min-w-0 items-center rounded-lg"
    :class="{ 'workspace-session-row-active': active, 'workspace-session-row--with-menu': hasMenu, 'workspace-session-row--draft': hasDraft }"
    :data-has-draft="hasDraft ? 'true' : undefined"
    @contextmenu="openContextMenu"
  >
    <button
      type="button"
      class="workspace-session-main relative flex h-full min-w-0 flex-1 items-center gap-2 rounded-lg px-2 text-left cursor-pointer"
      :aria-current="active ? 'page' : undefined"
      :aria-description="draftLabel || undefined"
      @click="emit('pick')"
    >
      <span v-if="active" class="session-active-indicator absolute left-0 top-1/2 -translate-y-1/2 w-[3px] h-4 rounded-r-full" />
      <TruncationTooltip inherit-group :text="item.name" wrapper-class="min-w-0 flex-1" content-class="text-sm" />
      <span
        v-if="unread && !running"
        class="flex h-4 w-4 shrink-0 items-center justify-center"
        role="img"
        :aria-label="t('sessionUnread')"
        v-tooltip="t('sessionUnread')"
      >
        <span class="session-unread-dot h-1.5 w-1.5 rounded-full" />
      </span>
      <span v-if="running || relativeTime || hasMenu" class="session-activity inline-flex shrink-0 items-center justify-end text-right">
        <span
          v-if="running"
          class="flex h-4 w-5 items-center justify-center"
          role="img"
          :aria-label="t('sessionRunning')"
          v-tooltip="t('sessionRunning')"
        >
          <LoadingSpinner size-class="w-3.5 h-3.5" class="session-running-spinner" aria-hidden="true" />
        </span>
        <time v-else-if="relativeTime" :datetime="item.updatedAt" class="sb-text-muted whitespace-nowrap text-[11px] tabular-nums">{{ relativeTime }}</time>
      </span>
    </button>
    <button
      v-if="hasMenu"
      type="button"
      class="workspace-session-menu flex h-7 w-7 shrink-0 items-center justify-center rounded-md cursor-pointer"
      :aria-label="t('sessionMenu')"
      @click.stop="emit('menu', $event)"
    ><Ellipsis :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
  </div>
</template>

<style scoped>
.session-activity {
  opacity: 1;
  transition: opacity 150ms ease;
}
.workspace-session-row--with-menu .session-activity {
  /* Leave room for the menu beyond the main button's right padding. */
  min-width: 1.5rem;
}
.workspace-session-menu {
  position: absolute;
  top: 50%;
  right: 0.25rem;
  transform: translateY(-50%);
  opacity: 0;
  pointer-events: none;
  transition: opacity 150ms ease, color 150ms ease, background-color 150ms ease;
}
.workspace-session-row:hover .workspace-session-menu,
.workspace-session-row:focus-within .workspace-session-menu {
  opacity: 1;
  pointer-events: auto;
}
.workspace-session-row--with-menu:hover .session-activity,
.workspace-session-row--with-menu:focus-within .session-activity {
  opacity: 0;
}
@media (hover: none) {
  .workspace-session-row .workspace-session-menu {
    position: static;
    margin-right: 0.25rem;
    transform: none;
    opacity: 1;
    pointer-events: auto;
  }
  .workspace-session-row--with-menu .session-activity {
    min-width: 0;
  }
  .session-activity:empty {
    display: none;
  }
  .workspace-session-row--with-menu:hover .session-activity,
  .workspace-session-row--with-menu:focus-within .session-activity {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .session-activity,
  .workspace-session-menu {
    transition: none;
  }
}
</style>
