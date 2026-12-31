<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useId, watch } from 'vue'
import { isAxiosError } from 'axios'
import { ChevronDown, GitBranch, Search } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { workspaceAPI, type WorkspaceGitBranch } from '@/api/workspace'
import { useToast } from '@/composables/useToast'

const props = defineProps<{ sessionId?: string; branch: string; available: boolean; busy?: boolean }>()
const emit = defineEmits<{ switched: [sessionId: string, branch: string] }>()
const { t } = useI18n()
const toast = useToast()
const menuId = useId()
const trigger = ref<HTMLButtonElement>()
const menu = ref<HTMLElement>()
const search = ref<HTMLInputElement>()
const open = ref(false)
const query = ref('')
const branches = ref<WorkspaceGitBranch[]>([])
const active = ref(0)
const loading = ref(false)
const loadFailed = ref(false)
const switching = ref('')
const switchError = ref('')
const position = ref<Record<string, string>>({})
let request: AbortController | undefined

const filtered = computed(() => {
  const term = query.value.trim().toLowerCase()
  const rank = (branch: WorkspaceGitBranch) => branch.current ? 0 : branch.default ? 1 : 2
  return branches.value.filter(branch => branch.name.toLowerCase().includes(term)).sort((a, b) => rank(a) - rank(b))
})

function close(restoreFocus = false) {
  open.value = false
  request?.abort()
  if (restoreFocus) trigger.value?.focus()
}

async function loadBranches() {
  const id = props.sessionId
  if (!id) return
  request?.abort()
  const controller = new AbortController()
  request = controller
  loading.value = true
  loadFailed.value = false
  try {
    const items = await workspaceAPI.branches(id, controller.signal)
    if (!controller.signal.aborted) branches.value = items
  } catch {
    if (!controller.signal.aborted) loadFailed.value = true
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}

async function toggle() {
  if (open.value) { close(true); return }
  const rect = trigger.value?.getBoundingClientRect()
  if (!rect || !props.sessionId) return
  const width = Math.min(window.innerWidth - 16, Math.max(240, rect.width))
  const below = window.innerHeight - rect.bottom - 14
  const above = rect.top - 14
  const flip = below < 220 && above > below
  position.value = {
    width: `${width}px`,
    left: `${Math.max(8, Math.min(rect.right - width, window.innerWidth - width - 8))}px`,
    maxHeight: `${Math.min(332, flip ? above : below)}px`,
    ...(flip ? { bottom: `${window.innerHeight - rect.top + 6}px` } : { top: `${rect.bottom + 6}px` }),
  }
  query.value = ''
  branches.value = []
  switchError.value = ''
  open.value = true
  void loadBranches()
  await nextTick()
  search.value?.focus()
}

async function select(branch: WorkspaceGitBranch) {
  const id = props.sessionId
  if (!id || props.busy || switching.value) return
  if (branch.current) { close(true); return }
  switching.value = branch.name
  switchError.value = ''
  try {
    await workspaceAPI.switchBranch(id, branch.name)
    emit('switched', id, branch.name)
    if (props.sessionId === id) close(true)
    toast.success(t('workspaceBranchSwitched', { branch: branch.name }))
  } catch (err) {
    if (open.value && props.sessionId === id) {
      const detail = isAxiosError<{ error?: string }>(err) ? err.response?.data?.error : undefined
      switchError.value = detail || t('workspaceBranchSwitchFailed')
    } else {
      toast.error(t('workspaceBranchSwitchFailed'))
    }
  } finally {
    switching.value = ''
  }
}

function onKeydown(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'Escape') {
    event.stopPropagation()
    event.preventDefault()
    close(true)
    return
  }
  if (event.key === 'Tab') { close(true); return }
  const count = filtered.value.length
  if (!count || !['ArrowDown', 'ArrowUp', 'Enter'].includes(event.key)) return
  event.preventDefault()
  if (event.key === 'Enter') {
    const branch = filtered.value[active.value]
    if (branch) void select(branch)
  } else {
    active.value = (active.value + (event.key === 'ArrowDown' ? 1 : -1) + count) % count
  }
}

function outside(event: PointerEvent) {
  const target = event.target as Node
  if (open.value && !trigger.value?.contains(target) && !menu.value?.contains(target)) close()
}

function onScroll(event: Event) {
  if (open.value && !menu.value?.contains(event.target as Node)) close()
}

function onResize() { if (open.value) close() }

watch(() => props.sessionId, () => close())
watch(filtered, () => { active.value = 0 })
watch(active, async () => {
  await nextTick()
  const row = menu.value?.querySelector<HTMLElement>('[data-highlighted="true"]')
  const list = row?.parentElement
  if (!row || !list) return
  const rowRect = row.getBoundingClientRect()
  const listRect = list.getBoundingClientRect()
  if (rowRect.bottom > listRect.bottom) list.scrollTop += rowRect.bottom - listRect.bottom
  if (rowRect.top < listRect.top) list.scrollTop -= listRect.top - rowRect.top
})
onMounted(() => {
  document.addEventListener('pointerdown', outside)
  window.addEventListener('scroll', onScroll, true)
  window.addEventListener('resize', onResize)
})
onUnmounted(() => {
  request?.abort()
  document.removeEventListener('pointerdown', outside)
  window.removeEventListener('scroll', onScroll, true)
  window.removeEventListener('resize', onResize)
})
</script>

<template>
  <button ref="trigger" type="button" class="branch-trigger" :disabled="!available || !sessionId"
    v-tooltip.truncate="branch" :aria-label="`${t('workspaceSwitchBranch')}: ${branch}`" :aria-expanded="open" :aria-controls="open ? menuId : undefined"
    @click="toggle">
    <GitBranch :size="15" aria-hidden="true" /><code>{{ branch }}</code>
    <ChevronDown v-if="available && sessionId" :size="13" aria-hidden="true" />
  </button>
  <Teleport to="body">
    <Transition name="sb-popover">
      <div v-if="open" :id="menuId" ref="menu" class="branch-menu" :style="position" @keydown="onKeydown">
        <label class="branch-search">
          <Search :size="15" aria-hidden="true" />
          <input ref="search" v-model="query" type="text" autocomplete="off" :placeholder="t('workspaceSearchBranches')"
            role="combobox" :aria-label="t('workspaceSearchBranches')" aria-expanded="true" :aria-controls="`${menuId}-list`"
            :aria-activedescendant="filtered.length ? `${menuId}-${active}` : undefined">
        </label>
        <p v-if="switching" class="branch-state" role="status">{{ t('workspaceBranchSwitching', { branch: switching }) }}</p>
        <p v-else-if="switchError" class="branch-state branch-error" role="alert">{{ switchError }}</p>
        <p v-else-if="busy" class="branch-state" role="status">{{ t('workspaceBranchBusy') }}</p>
        <p v-if="loading" class="branch-state" role="status">{{ t('loading') }}</p>
        <button v-else-if="loadFailed" class="branch-state branch-retry" type="button" @click="loadBranches">{{ t('workspaceBranchLoadFailed') }}</button>
        <p v-else-if="!filtered.length" class="branch-state" role="status">{{ t('workspaceNoBranches') }}</p>
        <div :id="`${menuId}-list`" class="branch-list sb-scrollbar" role="listbox" :aria-label="t('workspaceSwitchBranch')">
          <button v-for="(item, index) in filtered" :id="`${menuId}-${index}`" :key="item.name" role="option" type="button" tabindex="-1"
            :aria-selected="Boolean(item.current)" :disabled="busy || Boolean(switching)" :data-highlighted="index === active" v-tooltip.truncate="item.name"
            @pointermove="active = index" @mousedown.prevent @click="select(item)">
            <code>{{ item.name }}</code>
            <span v-if="item.current">{{ t('workspaceCurrentBranch') }}</span>
            <span v-else-if="item.default">{{ t('workspaceDefaultBranch') }}</span>
          </button>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.branch-trigger { display: flex; align-items: center; gap: 8px; width: 100%; min-height: 31px; min-width: 0; padding: 6px 9px; border-radius: 9px; color: var(--text-primary); text-align: left; font-size: 12.5px; transition: background-color 110ms ease, color 110ms ease; }
.branch-trigger svg, .branch-search svg { flex-shrink: 0; color: var(--text-muted); transition: color 110ms ease; }
.branch-trigger code, .branch-list code { min-width: 0; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: var(--font-mono); }
.branch-trigger:not(:disabled):hover, .branch-trigger[aria-expanded='true'] { background: var(--bg-hover); }
.branch-trigger:disabled { color: var(--text-secondary); opacity: 0.55; }
.branch-trigger:focus-visible { outline: 2px solid var(--sb-brand); outline-offset: -2px; }
.branch-menu { position: fixed; z-index: 9999; display: flex; flex-direction: column; gap: 4px; overflow: hidden; padding: 5px; border: 0.5px solid var(--glass-menu-border); border-radius: 14px; color: var(--text-primary); background: var(--glass-menu-bg); -webkit-backdrop-filter: var(--glass-menu-blur); backdrop-filter: var(--glass-menu-blur); box-shadow: var(--glass-menu-shadow); }
.branch-search { display: flex; flex: 0 0 auto; align-items: center; gap: 7px; padding: 6px 8px; border-bottom: 1px solid var(--glass-menu-sep); }
.branch-search:focus-within { border-color: var(--sb-brand); }
.branch-search input { width: 100%; min-width: 0; background: transparent; outline: 0; font-size: 13px; }
.branch-search input::placeholder { color: var(--text-muted); }
.branch-list { min-height: 0; overflow-y: auto; display: flex; flex-direction: column; gap: 1px; }
.branch-list button { display: flex; align-items: center; gap: 8px; width: 100%; padding: 6px 9px; border-radius: 9px; font-size: 12.5px; text-align: left; color: var(--text-primary); transition: background-color 110ms ease, color 110ms ease; }
.branch-list button[aria-selected='true'] { color: var(--sb-brand); font-weight: 500; }
.branch-list button[data-highlighted='true']:not(:disabled) { background: var(--glass-menu-active-bg); color: var(--glass-menu-active-fg); }
.branch-list button[data-highlighted='true']:not(:disabled) span { color: var(--glass-menu-active-muted); }
.branch-list button:disabled { opacity: .65; }
.branch-list span { flex-shrink: 0; color: var(--text-muted); font-size: 11px; }
.branch-state { padding: 7px 6px; color: var(--text-muted); font-size: 12px; overflow-wrap: anywhere; }
.branch-error { flex-shrink: 0; max-height: 110px; overflow-y: auto; color: var(--color-danger); white-space: pre-wrap; }
.branch-retry { text-align: left; color: var(--sb-brand); }
</style>
