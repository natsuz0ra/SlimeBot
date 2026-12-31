<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { File } from 'lucide-vue-next'

const props = defineProps<{ id: string; files: string[]; active: number; status: string }>()
const emit = defineEmits<{ select: [path: string]; highlight: [index: number] }>()
const { t } = useI18n()
const panel = ref<HTMLElement>()

watch(() => props.active, async () => {
  await nextTick()
  const box = panel.value
  const option = box?.querySelector<HTMLElement>('[aria-selected="true"]')
  if (!box || !option) return
  const item = option.getBoundingClientRect()
  const viewport = box.getBoundingClientRect()
  if (item.bottom > viewport.bottom) box.scrollTop += item.bottom - viewport.bottom
  if (item.top < viewport.top) box.scrollTop -= viewport.top - item.top
})
</script>

<template>
  <div class="composer-suggestion-menu file-mention-menu">
    <div class="file-mention-heading">{{ t('fileMentionMenu') }}</div>
    <div v-if="files.length" :id="id" ref="panel" class="file-mention-options sb-scrollbar" role="listbox" :aria-label="t('fileMentionMenu')">
      <button
        v-for="(path, index) in files" :id="`${id}-${index}`" :key="path"
        type="button" role="option" tabindex="-1" :aria-selected="index === active" v-tooltip.truncate="path"
        @pointermove="emit('highlight', index)" @mousedown.prevent @click="emit('select', path)"
      >
        <File :size="15" aria-hidden="true" /><span>{{ path }}</span>
      </button>
    </div>
    <div v-else class="file-mention-status" role="status">{{ status }}</div>
    <div v-if="files.length" class="file-mention-hint">{{ t('slashKeys') }}</div>
  </div>
</template>

<style scoped>
.file-mention-heading { padding: 8px 12px 4px; color: var(--text-muted); font-size: 11px; font-weight: 600; }
.file-mention-options { max-height: min(240px, 32dvh); overflow-y: auto; padding: 2px 5px 5px; display: flex; flex-direction: column; gap: 1px; }
.file-mention-options button { display: flex; align-items: center; gap: 8px; width: 100%; min-height: 32px; padding: 4px 9px; border-radius: 9px; color: var(--text-primary); text-align: left; cursor: pointer; transition: background-color 110ms ease, color 110ms ease; }
.file-mention-options button[aria-selected="true"] { background: var(--glass-menu-active-bg); color: var(--glass-menu-active-fg); }
.file-mention-options svg { flex-shrink: 0; }
.file-mention-options span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12px; }
.file-mention-status, .file-mention-hint { padding: 6px 12px; color: var(--text-muted); font-size: 11px; }
.file-mention-hint { border-top: 1px solid var(--glass-menu-sep); }
</style>
