<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowUpRight, ChevronDown, Link2 } from 'lucide-vue-next'
import type { WebCitation } from '@/utils/toolDisplay'

const props = defineProps<{ sources: WebCitation[] }>()
const { t } = useI18n()
const listId = useId()
const listRef = ref<HTMLUListElement | null>(null)
const expanded = ref(false)
const DEFAULT_VISIBLE_LIMIT = 4
const MIN_CARD_WIDTH = 200
const GRID_GAP = 6
const rowLimit = ref(DEFAULT_VISIBLE_LIMIT)
let resizeObserver: ResizeObserver | null = null

function updateRowLimit() {
  const width = listRef.value?.clientWidth ?? 0
  if (width <= 0) {
    rowLimit.value = DEFAULT_VISIBLE_LIMIT
    return
  }
  rowLimit.value = Math.max(1, Math.floor((width + GRID_GAP) / (MIN_CARD_WIDTH + GRID_GAP)))
}

onMounted(() => {
  updateRowLimit()
  if (typeof ResizeObserver !== 'undefined' && listRef.value) {
    resizeObserver = new ResizeObserver(updateRowLimit)
    resizeObserver.observe(listRef.value)
  }
})

onBeforeUnmount(() => {
  animation?.cancel()
  resizeObserver?.disconnect()
  resizeObserver = null
})

const hiddenCount = computed(() => Math.max(0, props.sources.length - rowLimit.value))
const showingAll = ref(false)
const visibleSources = computed(() => showingAll.value ? props.sources : props.sources.slice(0, rowLimit.value))
let animation: Animation | undefined

async function toggleSources() {
  const list = listRef.value
  const open = !expanded.value
  expanded.value = open
  const from = list?.getBoundingClientRect().height ?? 0
  animation?.cancel()
  if (!list?.animate || !from || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
    showingAll.value = open
    return
  }
  showingAll.value = true
  await nextTick()
  if (expanded.value !== open || !list.isConnected) return
  const to = open ? list.scrollHeight : list.firstElementChild?.getBoundingClientRect().height ?? 0
  animation = list.animate(
    [{ height: from + 'px', overflow: 'clip' }, { height: to + 'px', overflow: 'clip' }],
    { duration: 200, easing: 'cubic-bezier(0.16, 1, 0.3, 1)' },
  )
  animation.onfinish = () => {
    showingAll.value = expanded.value
    animation = undefined
  }
}
</script>

<template>
  <section class="web-citations" :aria-label="t('webSearchSources', { count: sources.length })">
    <div class="web-citations-header">
      <div class="web-citations-label">
        <Link2 :size="14" aria-hidden="true" />
        <span>{{ t('webSearchSources', { count: sources.length }) }}</span>
      </div>
      <button
        v-if="hiddenCount"
        type="button"
        class="web-citations-toggle"
        :aria-expanded="expanded"
        :aria-controls="listId"
        @click="toggleSources"
      >
        <span class="control-label">{{ expanded ? t('webSearchHideSources') : t('webSearchShowSources', { count: hiddenCount }) }}</span>
        <ChevronDown :size="13" :class="{ expanded }" aria-hidden="true" />
      </button>
    </div>
    <ul :id="listId" ref="listRef" class="web-citations-list">
      <li v-for="(source, index) in visibleSources" :key="source.url" :inert="!expanded && index >= rowLimit">
        <a
          :href="source.url"
          target="_blank"
          rel="noopener noreferrer"
          class="web-citation"
          v-tooltip="source.content ? [source.title, source.content].filter(Boolean).join('\n') : source.title || source.domain"
        >
          <span class="web-citation-domain">{{ source.domain }}</span>
          <span v-if="source.title && source.title !== source.domain" class="web-citation-title">{{ source.title }}</span>
          <ArrowUpRight :size="12" aria-hidden="true" />
        </a>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.web-citations {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
  width: 100%;
  margin-top: 10px;
}

.web-citations-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}

.web-citations-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 600;
}

.web-citations-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
  gap: 6px;
  min-width: 0;
  width: 100%;
  margin: 0;
  padding: 0;
  list-style: none;
}

.web-citations-list li {
  min-width: 0;
}

.web-citation {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-width: 0;
  min-height: 28px;
  padding: 4px 9px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--tool-section-bg);
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1.25;
  text-decoration: none;
}

.web-citations-toggle {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-height: 24px;
  padding: 2px 9px;
  border: 1px solid var(--border-subtle);
  border-radius: 999px;
  color: var(--text-secondary);
  font-size: 11px;
  line-height: 1.2;
  cursor: pointer;
}

.web-citation:hover,
.web-citations-toggle:hover {
  border-color: var(--tool-card-border-hover);
  background: var(--bg-hover);
  color: var(--text-primary);
}

.web-citation:focus-visible,
.web-citations-toggle:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.web-citation-domain,
.web-citation-title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.web-citation-domain { max-width: 96px; flex-shrink: 0; color: var(--text-primary); font-weight: 560; }
.web-citation-title { flex: 1; min-width: 0; }
.web-citations svg { flex-shrink: 0; }
@media (prefers-reduced-motion: no-preference) {
  .web-citations-toggle svg { transition: rotate 200ms var(--ease-out-expo); }
}
.web-citations-toggle svg.expanded { rotate: 180deg; }
</style>
