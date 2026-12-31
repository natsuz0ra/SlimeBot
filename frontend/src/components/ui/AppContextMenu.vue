<script lang="ts">
import type { Component } from 'vue'

export interface AppContextMenuItem {
  id: string
  label: string
  icon: Component
  shortcut?: string
  disabled?: boolean
  danger?: boolean
  action: () => void
}
</script>

<script setup lang="ts">
import { ref, watch } from 'vue'

const props = defineProps<{
  position: { x: number; y: number }
  items: AppContextMenuItem[]
  label: string
}>()
const emit = defineEmits<{ close: [] }>()
const menu = ref<HTMLElement | null>(null)
const coordinates = ref(props.position)

function close() {
  emit('close')
}

function activate(item: AppContextMenuItem) {
  if (item.disabled) return
  close()
  item.action()
}

watch([menu, () => props.position], ([element, position], _, onCleanup) => {
  if (!element) return
  const width = element.offsetWidth
  const height = element.offsetHeight
  coordinates.value = {
    x: Math.max(8, Math.min(position.x, window.innerWidth - width - 8)),
    y: Math.max(8, Math.min(position.y, window.innerHeight - height - 8)),
  }
  const outside = (event: MouseEvent) => {
    if (event.target instanceof Node && !element.contains(event.target)) close()
  }
  const keydown = (event: KeyboardEvent) => {
    if (event.key !== 'Escape') return
    event.preventDefault()
    event.stopPropagation()
    close()
  }
  document.addEventListener('mousedown', outside, true)
  document.addEventListener('click', outside, true)
  window.addEventListener('keydown', keydown, true)
  window.addEventListener('scroll', close, true)
  window.addEventListener('resize', close)
  onCleanup(() => {
    document.removeEventListener('mousedown', outside, true)
    document.removeEventListener('click', outside, true)
    window.removeEventListener('keydown', keydown, true)
    window.removeEventListener('scroll', close, true)
    window.removeEventListener('resize', close)
  })
}, { flush: 'post' })
</script>

<template>
  <Teleport to="body">
    <div
      ref="menu" class="app-context-menu fixed z-[85] flex flex-col gap-0.5 p-[5px]"
      :style="{ left: `${coordinates.x}px`, top: `${coordinates.y}px` }"
      role="group" :aria-label="label" @contextmenu.prevent
    >
      <button
        v-for="item in items" :key="item.id" type="button" :disabled="item.disabled"
        class="app-context-menu-item flex w-full items-center gap-2.5 px-2.5 text-left text-[13px]"
        :class="{ 'app-context-menu-item--danger': item.danger }"
        @mousedown.prevent @click="activate(item)"
      >
        <component :is="item.icon" :size="15" class="shrink-0" aria-hidden="true" />
        <span class="flex-1">{{ item.label }}</span>
        <span v-if="item.shortcut" class="app-context-menu-shortcut">{{ item.shortcut }}</span>
      </button>
    </div>
  </Teleport>
</template>

<style scoped>
.app-context-menu {
  min-width: 168px;
  max-width: calc(100vw - 16px);
  max-height: calc(100vh - 16px);
  overflow: auto;
  border: 0.5px solid var(--glass-menu-border);
  border-radius: 14px;
  background: var(--glass-menu-bg);
  -webkit-backdrop-filter: var(--glass-menu-blur);
  backdrop-filter: var(--glass-menu-blur);
  box-shadow: var(--glass-menu-shadow);
}
.app-context-menu-item {
  min-height: 32px;
  border-radius: 9px;
  color: var(--text-primary);
  cursor: pointer;
  transition: background-color 110ms ease, color 110ms ease;
}
.app-context-menu-item--danger { color: var(--color-danger); }
.app-context-menu-item:not(:disabled):not(.app-context-menu-item--danger):is(:hover, :focus-visible) {
  background: var(--glass-menu-active-bg);
  color: var(--glass-menu-active-fg);
}
.app-context-menu-item:not(:disabled):not(.app-context-menu-item--danger):is(:hover, :focus-visible) .app-context-menu-shortcut {
  color: var(--glass-menu-active-muted);
}
.app-context-menu-item--danger:not(:disabled):is(:hover, :focus-visible) {
  background: var(--glass-menu-danger-hover);
}
.app-context-menu-item:disabled { opacity: 0.45; cursor: default; }
.app-context-menu-shortcut {
  padding-inline-start: 10px;
  color: var(--text-muted);
  font-size: 11px;
  white-space: nowrap;
}
</style>
