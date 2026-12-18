<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronUp, Copy, Square, X } from 'lucide-vue-next'
import type { BackgroundTaskData } from '@/api/chatSocket'
import AppContextMenu, { type AppContextMenuItem } from '@/components/ui/AppContextMenu.vue'
import { useToast } from '@/composables/useToast'
import { copyTextToClipboard } from '@/utils/clipboard'

const props = defineProps<{
  tasks: BackgroundTaskData[]
  stopTask: (taskId: string) => Promise<boolean>
  stopAll: () => boolean
}>()

const { t } = useI18n()
const open = ref(false)
const rootRef = ref<HTMLElement | null>(null)
const stoppingIds = ref<Set<string>>(new Set())
const toast = useToast()
const taskMenu = ref<{ taskId: string; x: number; y: number } | null>(null)
const selectedTask = computed(() => props.tasks.find(task => task.taskId === taskMenu.value?.taskId))

watch([open, selectedTask], ([visible, task]) => {
  if (!visible || !task) taskMenu.value = null
})

function showTaskMenu(event: MouseEvent, taskId: string) {
  taskMenu.value = { taskId, x: event.clientX, y: event.clientY }
}

const taskMenuItems = computed<AppContextMenuItem[]>(() => {
  const task = selectedTask.value
  if (!task) return []
  return [
    {
      id: 'copy', label: t('contextMenuCopy'), icon: Copy,
      action: async () => {
        if (!await copyTextToClipboard(taskTitle(task))) toast.error(t('messageCopyFailed'))
      },
    },
    {
      id: 'stop', label: t('backgroundTaskStopOne'), icon: Square, danger: true,
      disabled: stoppingIds.value.has(task.taskId), action: () => stopOne(task.taskId),
    },
  ]
})

watch(() => props.tasks, (nextTasks) => {
  const active = new Set(nextTasks.map(task => task.taskId))
  for (const id of [...stoppingIds.value]) {
    if (!active.has(id)) stoppingIds.value.delete(id)
  }
  if (nextTasks.length === 0) open.value = false
})

function statusLabel(status: string) {
  switch (status) {
    case 'queued':
      return t('backgroundTaskStatusQueued')
    case 'waking':
      return t('backgroundTaskStatusWaking')
    default:
      return t('backgroundTaskStatusRunning')
  }
}

function taskTitle(task: BackgroundTaskData) {
  const command = task.command?.trim()
  if (command) return command
  return task.processId || task.taskId
}

async function stopOne(taskId: string) {
  if (stoppingIds.value.has(taskId)) return
  stoppingIds.value.add(taskId)
  try {
    if (await props.stopTask(taskId)) return
  } catch {
    // A failed request leaves the task available to stop again.
  }
  stoppingIds.value.delete(taskId)
}

function stopAllTasks() {
  if (!props.stopAll()) return
  for (const task of props.tasks) stoppingIds.value.add(task.taskId)
}

function onGlobalClick(e: MouseEvent) {
  if (!open.value) return
  if (taskMenu.value && e.target instanceof Element && e.target.closest('.app-context-menu')) return
  const target = e.target as Node | null
  if (target && rootRef.value?.contains(target)) return
  open.value = false
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && open.value && !e.defaultPrevented) {
    e.preventDefault()
    e.stopPropagation()
    open.value = false
  }
}

onMounted(() => {
  document.addEventListener('click', onGlobalClick, true)
  document.addEventListener('keydown', onKeydown)
})

onUnmounted(() => {
  document.removeEventListener('click', onGlobalClick, true)
  document.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div ref="rootRef" class="bg-tasks-anchor relative z-0 mx-3 h-8 min-w-0 text-xs">
    <div
      class="bg-tasks-bar rounded-t-xl"
      :class="{ 'is-open bg-tasks-popover': open }"
      :role="open ? 'dialog' : undefined"
      :aria-label="open ? t('backgroundTasksTitle', { count: tasks.length }) : undefined"
    >
      <div class="bg-tasks-header flex h-[31px] min-w-0 items-center gap-1 px-2.5 cursor-pointer" @click="open = !open">
        <button
          type="button"
          class="bg-tasks-trigger flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-md px-1.5 text-left cursor-pointer"
          :aria-expanded="open"
          v-tooltip="t('backgroundTasksHint')"
          @click.stop="open = !open"
        >
          <span class="bg-tasks-dot" aria-hidden="true" />
          <span class="truncate font-medium">{{ t('backgroundTasksTitle', { count: tasks.length }) }}</span>
        </button>
        <button
          v-if="open && tasks.length > 1"
          type="button"
          class="bg-tasks-stop-all shrink-0 rounded-md px-2 py-0.5 text-[11px] font-medium cursor-pointer"
          @click.stop="stopAllTasks"
        >
          {{ t('backgroundTaskStopAll') }}
        </button>
        <ChevronUp
          :size="14"
          :stroke-width="1.85"
          class="bg-tasks-chevron mr-1 shrink-0 pointer-events-none"
          :class="open ? 'rotate-180' : ''"
          aria-hidden="true"
        />
      </div>

      <div class="bg-tasks-drawer" :aria-hidden="!open">
        <div class="bg-tasks-drawer-inner">
          <div class="bg-tasks-list sb-scrollbar max-h-[min(220px,36dvh)] overflow-y-auto p-1.5">
            <div
              v-for="task in tasks"
              :key="task.taskId"
              class="bg-tasks-item flex items-center gap-2 rounded-lg px-2 py-1.5"
              @contextmenu.prevent.stop="showTaskMenu($event, task.taskId)"
            >
              <span class="bg-tasks-status shrink-0 rounded px-1.5 py-0.5 text-[10.5px] font-medium">
                {{ statusLabel(task.status) }}
              </span>
              <span class="bg-tasks-cmd min-w-0 flex-1 truncate font-mono text-xs" v-tooltip.truncate="taskTitle(task)">
                {{ taskTitle(task) }}
              </span>
              <button
                type="button"
                class="bg-tasks-kill flex h-6 w-6 shrink-0 items-center justify-center rounded-md cursor-pointer disabled:opacity-45 disabled:cursor-default"
                :disabled="stoppingIds.has(task.taskId)"
                v-tooltip="t('backgroundTaskStopOne')"
                :aria-label="`${t('backgroundTaskStopOne')}: ${taskTitle(task)}`"
                @click.stop="stopOne(task.taskId)"
              >
                <X :size="14" :stroke-width="2.2" aria-hidden="true" />
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
    <AppContextMenu v-if="taskMenu && selectedTask" :position="taskMenu" :items="taskMenuItems"
      :label="taskTitle(selectedTask)" @close="taskMenu = null" />
  </div>
</template>

<style scoped>
.bg-tasks-bar {
  position: absolute;
  right: 0;
  bottom: 0;
  left: 0;
  overflow: hidden;
  color: var(--text-secondary);
  background: var(--glass-composer);
  backdrop-filter: blur(20px) saturate(125%);
  border: 1px solid var(--input-border);
  border-bottom: 0;
}
.bg-tasks-header {
  background: var(--primary-alpha-05);
  border-bottom: 1px solid transparent;
  transition: border-color 180ms ease;
}
.bg-tasks-bar.is-open .bg-tasks-header {
  border-bottom-color: var(--border-subtle);
}
.bg-tasks-trigger {
  color: var(--text-primary);
}
/* The trigger spans the header row, so it gets no hover background; only the chevron tints. */
.bg-tasks-chevron {
  color: var(--text-secondary);
  transition: color 150ms ease, transform 180ms var(--ease-out-expo, ease);
}
.bg-tasks-header:hover .bg-tasks-chevron,
.bg-tasks-trigger:focus-visible ~ .bg-tasks-chevron {
  color: var(--text-primary);
}
.bg-tasks-trigger:focus-visible {
  outline: none;
  box-shadow: inset 0 0 0 2px var(--sb-brand);
}
.bg-tasks-kill:focus-visible,
.bg-tasks-stop-all:focus-visible {
  box-shadow: 0 0 0 2px var(--sb-brand);
}
.bg-tasks-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--sb-brand);
  flex-shrink: 0;
  animation: bg-tasks-pulse 1.8s ease-in-out infinite;
}
@keyframes bg-tasks-pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.35; }
}
.bg-tasks-drawer {
  display: grid;
  grid-template-rows: 0fr;
  opacity: 0;
  visibility: hidden;
  pointer-events: none;
  transition:
    grid-template-rows 200ms var(--ease-out-expo, cubic-bezier(0.16, 1, 0.3, 1)),
    opacity 160ms ease,
    visibility 0s linear 200ms;
}
.bg-tasks-bar.is-open .bg-tasks-drawer {
  grid-template-rows: 1fr;
  opacity: 1;
  visibility: visible;
  pointer-events: auto;
  transition:
    grid-template-rows 200ms var(--ease-out-expo, cubic-bezier(0.16, 1, 0.3, 1)),
    opacity 160ms ease,
    visibility 0s linear 0s;
}
.bg-tasks-drawer-inner {
  min-height: 0;
  overflow: hidden;
}
.bg-tasks-stop-all {
  color: var(--color-danger, #ef4444);
  transition: background 150ms ease;
}
.bg-tasks-stop-all:hover {
  background: rgba(239, 68, 68, 0.12);
}
.bg-tasks-item {
  transition: background 150ms ease;
}
.bg-tasks-item:hover {
  background: var(--bg-hover);
}
.bg-tasks-status {
  color: var(--sb-brand);
  background: var(--primary-alpha-10);
}
.bg-tasks-cmd {
  color: var(--text-primary);
}
.bg-tasks-kill {
  color: var(--color-danger, #ef4444);
  transition: background 150ms ease, color 150ms ease;
}
.bg-tasks-kill:hover:not(:disabled) {
  background: rgba(239, 68, 68, 0.14);
  color: var(--color-danger);
}
@media (prefers-reduced-motion: reduce) {
  .bg-tasks-dot { animation: none; }
  .bg-tasks-header,
  .bg-tasks-chevron,
  .bg-tasks-drawer,
  .bg-tasks-bar.is-open .bg-tasks-drawer {
    transition: none;
  }
}
</style>
