<script setup lang="ts">
import { computed, useId } from 'vue'
import { Check, ChevronRight, Circle, ListTodo, LoaderCircle } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type { RuntimeTodoItem } from '@/api/chatSocket'

const props = defineProps<{ items: RuntimeTodoItem[]; open: boolean; note?: string }>()
const emit = defineEmits<{ toggle: [] }>()
const { t } = useI18n()
const listId = useId()
const completed = computed(() => props.items.filter(item => item.status === 'completed').length)
const icons = { pending: Circle, in_progress: LoaderCircle, completed: Check }
const statusKeys = { pending: 'replyTodoPending', in_progress: 'replyTodoWorking', completed: 'replyTodoDone' } as const
</script>

<template>
  <section v-if="items.length" class="todo-panel glass-card" :aria-label="t('toolTodo')">
    <button type="button" class="todo-panel-toggle" :aria-expanded="open" :aria-controls="open ? listId : undefined" @click="emit('toggle')">
      <ListTodo :size="16" aria-hidden="true" />
      <span>{{ t('toolTodo') }}</span>
      <code :aria-label="t('replyTodoProgress', { completed, total: items.length })">{{ completed }}/{{ items.length }}</code>
      <ChevronRight :size="13" class="todo-panel-chevron" aria-hidden="true" />
    </button>
    <Transition name="sb-collapse">
      <div v-if="open" :id="listId" class="sb-collapse-shell">
        <div class="sb-collapse-inner">
          <div class="todo-panel-body">
            <div class="todo-progress" aria-hidden="true"><div :style="{ width: `${completed / items.length * 100}%` }" /></div>
            <p v-if="note" class="todo-panel-note">{{ note }}</p>
            <ul class="todo-panel-list">
              <li v-for="item in items" :key="item.id" class="todo-panel-item" :class="`todo-panel-item--${item.status}`">
                <component :is="icons[item.status]" :size="13" aria-hidden="true" />
                <span class="sr-only">{{ t(statusKeys[item.status]) }}</span>
                <span class="todo-panel-text">{{ item.content }}</span>
              </li>
            </ul>
          </div>
        </div>
      </div>
    </Transition>
  </section>
</template>

<style scoped>
.todo-panel { flex: 0 0 auto; min-width: 0; padding: 6px; border-radius: 12px; pointer-events: auto; }
.todo-panel-toggle { display: flex; align-items: center; gap: 8px; width: 100%; min-height: 30px; padding: 6px 8px; border-radius: 7px; color: var(--text-secondary); font-size: 12px; text-align: left; cursor: pointer; }
.todo-panel-toggle:hover { background: var(--bg-hover); }
.todo-panel-toggle:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: -2px; }
.todo-panel-toggle > span { flex: 1; }
.todo-panel-toggle svg { flex-shrink: 0; color: var(--text-muted); }
.todo-panel-toggle code { font: 11px var(--font-mono); }
.todo-panel-chevron { transition: transform 150ms ease; }
.todo-panel-toggle[aria-expanded='true'] .todo-panel-chevron { transform: rotate(90deg); }
.todo-panel-body { padding: 3px 8px 6px; }
.todo-progress { margin: 2px 0 8px; height: 3px; overflow: hidden; border-radius: 4px; background: var(--bg-hover); }
.todo-progress > div { height: 100%; border-radius: inherit; background: var(--sb-brand); transition: width 180ms ease; }
.todo-panel-note { margin: 0 0 6px; color: var(--text-muted); font-size: 11px; overflow-wrap: anywhere; }
.todo-panel-list { display: flex; flex-direction: column; gap: 6px; }
.todo-panel-item { display: grid; grid-template-columns: 14px minmax(0, 1fr); align-items: start; gap: 7px; color: var(--text-secondary); font-size: 12px; line-height: 1.45; }
.todo-panel-item svg { margin-top: 2px; color: var(--text-muted); }
.todo-panel-item--in_progress { color: var(--text-primary); font-weight: 500; }
.todo-panel-item--in_progress svg { color: var(--sb-brand); animation: todo-spin 1s linear infinite; }
.todo-panel-item--completed svg { color: var(--tool-success-dot); }
.todo-panel-item--completed .todo-panel-text { color: var(--text-muted); text-decoration: line-through; }
.todo-panel-text { min-width: 0; overflow-wrap: anywhere; }
@keyframes todo-spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) {
  .todo-panel-chevron, .todo-progress > div { transition: none; }
  .todo-panel-item--in_progress svg { animation: none; }
}
</style>
