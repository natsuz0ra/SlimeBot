<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronUp, X } from 'lucide-vue-next'
import type { BackgroundTaskData } from '@/api/chatSocket'

const props = defineProps<{
  tasks: BackgroundTaskData[]
  stopTask: (taskId: string) => Promise<boolean>
  stopAll: () => boolean
}>()

const { t } = useI18n()
const open = ref(false)
const rootRef = ref<HTMLElement | null>(null)
const stoppingIds = ref<Set<string>>(new Set())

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
  <div ref="rootRef" class="bg-tasks-bar relative z-20 mx-3 flex h-8 min-w-0 items-center rounded-t-xl px-2.5 text-xs">
    <button
      type="button"
      class="bg-tasks-trigger flex h-full w-full min-w-0 items-center gap-1.5 rounded-md px-1 text-left cursor-pointer"
      :aria-expanded="open"
      v-tooltip="t('backgroundTasksHint')"
      @click="open = !open"
    >
      <span class="bg-tasks-dot" aria-hidden="true" />
      <span class="truncate font-medium">{{ t('backgroundTasksTitle', { count: tasks.length }) }}</span>
      <ChevronUp
        :size="14"
        :stroke-width="1.85"
        class="bg-tasks-chevron ml-auto shrink-0"
        :class="open ? 'rotate-180' : ''"
        aria-hidden="true"
      />
    </button>

    <Transition name="bg-tasks-pop">
      <div
        v-if="open"
        class="bg-tasks-popover absolute bottom-[calc(100%+6px)] left-0 right-0 z-30 overflow-hidden rounded-xl"
        role="dialog"
        :aria-label="t('backgroundTasksTitle', { count: tasks.length })"
      >
        <div class="bg-tasks-popover-header flex items-center justify-between gap-2 px-3 py-2">
          <span class="text-xs font-semibold">{{ t('backgroundTasksTitle', { count: tasks.length }) }}</span>
          <button
            v-if="tasks.length > 1"
            type="button"
            class="bg-tasks-stop-all rounded-md px-2 py-0.5 text-[11px] font-medium cursor-pointer"
            @click="stopAllTasks"
          >
            {{ t('backgroundTaskStopAll') }}
          </button>
        </div>
        <div class="bg-tasks-list sb-scrollbar max-h-[min(220px,36dvh)] overflow-y-auto p-1.5">
          <div
            v-for="task in tasks"
            :key="task.taskId"
            class="bg-tasks-item flex items-center gap-2 rounded-lg px-2 py-1.5"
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
    </Transition>
  </div>
</template>

<style scoped>
.bg-tasks-bar {
  color: var(--text-secondary);
  background: var(--primary-alpha-05);
  border: 1px solid var(--input-border);
  border-bottom: 0;
}
.bg-tasks-trigger {
  color: var(--text-primary);
}
/* The trigger spans the whole row, so it gets no hover background; only the chevron tints. */
.bg-tasks-chevron {
  color: var(--text-secondary);
  transition: color 150ms ease, transform 150ms ease;
}
.bg-tasks-trigger:hover .bg-tasks-chevron,
.bg-tasks-trigger:focus-visible .bg-tasks-chevron {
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
.bg-tasks-popover {
  background: var(--glass-composer);
  backdrop-filter: blur(20px) saturate(125%);
  border: 1px solid var(--input-border);
  box-shadow: 0 5px 16px rgb(0 0 0 / 12%);
}
.bg-tasks-popover-header {
  color: var(--text-primary);
  border-bottom: 1px solid var(--border-subtle);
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
.bg-tasks-pop-enter-active,
.bg-tasks-pop-leave-active {
  transition: opacity 140ms ease, transform 140ms ease;
}
.bg-tasks-pop-enter-from,
.bg-tasks-pop-leave-to {
  opacity: 0;
  transform: translateY(4px);
}
@media (prefers-reduced-motion: reduce) {
  .bg-tasks-dot { animation: none; }
}
</style>
