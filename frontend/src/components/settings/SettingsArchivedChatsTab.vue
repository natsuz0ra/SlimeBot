<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Archive, Folder, Search, X } from 'lucide-vue-next'
import { sessionAPI, type SessionItem } from '@/api/chat'
import AppSelect, { type SelectOption } from '@/components/ui/AppSelect.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import { useChatStore } from '@/stores/chat'
import { useToast } from '@/composables/useToast'
import { workspaceDirectoryName } from '@/utils/sessionGroups'

const emit = defineEmits<{
  openSession: [sessionId: string]
}>()

const { t, locale } = useI18n()
const store = useChatStore()
const toast = useToast()

const sessions = ref<SessionItem[]>([])
const loading = ref(false)
const query = ref('')
const sortOrder = ref<'archived' | 'updated'>('archived')
const projectFilter = ref('all')
const busyIds = ref(new Set<string>())
const confirmDeleteId = ref<string | null>(null)

const dateFormatter = computed(() =>
  new Intl.DateTimeFormat(locale.value, {
    year: 'numeric',
    month: 'long',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }),
)

function formatTime(value?: string) {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return dateFormatter.value.format(date)
}

const sortOptions = computed<SelectOption[]>(() => [
  { value: 'archived', label: t('archivedSortRecentArchived') },
  { value: 'updated', label: t('archivedSortRecentActive') },
])

const projectOptions = computed<SelectOption[]>(() => {
  const dirs = new Map<string, string>()
  let hasUnclassified = false
  for (const session of sessions.value) {
    const dir = (session.workingDirectory ?? '').trim()
    if (!dir) {
      hasUnclassified = true
    } else if (!dirs.has(dir)) {
      dirs.set(dir, workspaceDirectoryName(dir) || dir)
    }
  }
  const options: SelectOption[] = [{ value: 'all', label: t('archivedAllProjects') }]
  for (const [path, label] of dirs.entries()) {
    options.push({ value: `dir:${path}`, label })
  }
  if (hasUnclassified) {
    options.push({ value: 'none', label: t('archivedNoProject') })
  }
  return options
})

const groupedSessions = computed(() => {
  const needle = query.value.trim().toLowerCase()
  const filtered = sessions.value.filter((session) => {
    const dir = (session.workingDirectory ?? '').trim()
    if (projectFilter.value === 'none' && dir !== '') return false
    if (projectFilter.value.startsWith('dir:') && dir !== projectFilter.value.slice(4)) return false
    if (!needle) return true
    const projectLabel = dir ? workspaceDirectoryName(dir).toLowerCase() : ''
    return session.name.toLowerCase().includes(needle) || projectLabel.includes(needle)
  })

  const sorted = [...filtered].sort((a, b) => {
    if (sortOrder.value === 'updated') {
      return (b.updatedAt || '').localeCompare(a.updatedAt || '')
    }
    return (b.archivedAt || b.updatedAt || '').localeCompare(a.archivedAt || a.updatedAt || '')
  })

  const groups = new Map<string, { key: string; name: string; path: string; sessions: SessionItem[] }>()
  for (const session of sorted) {
    const path = (session.workingDirectory ?? '').trim()
    const key = path || '__none__'
    if (!groups.has(key)) {
      groups.set(key, {
        key,
        path,
        name: path ? (workspaceDirectoryName(path) || path) : t('archivedNoProject'),
        sessions: [],
      })
    }
    groups.get(key)!.sessions.push(session)
  }

  return [...groups.values()].sort((a, b) => {
    if (a.path === '' && b.path !== '') return 1
    if (a.path !== '' && b.path === '') return -1
    return 0
  })
})

async function loadArchived() {
  loading.value = true
  try {
    const res = await sessionAPI.list({ limit: 500, offset: 0, archived: true })
    sessions.value = res.sessions
  } catch {
    toast.error(t('archivedLoadFailed'))
  } finally {
    loading.value = false
  }
}

async function unarchive(session: SessionItem) {
  if (busyIds.value.has(session.id)) return
  busyIds.value.add(session.id)
  try {
    await store.setSessionArchived(session.id, false)
    sessions.value = sessions.value.filter(item => item.id !== session.id)
    if (confirmDeleteId.value === session.id) confirmDeleteId.value = null
    toast.success(t('archivedRestoredSuccess'))
  } catch {
    toast.error(t('sessionArchiveFailed'))
  } finally {
    busyIds.value.delete(session.id)
  }
}

async function removeSession(session: SessionItem) {
  if (busyIds.value.has(session.id)) return
  if (confirmDeleteId.value !== session.id) {
    confirmDeleteId.value = session.id
    return
  }
  busyIds.value.add(session.id)
  try {
    await store.deleteSession(session.id)
    sessions.value = sessions.value.filter(item => item.id !== session.id)
    confirmDeleteId.value = null
    toast.success(t('archivedDeletedSuccess'))
  } catch {
    toast.error(t('archivedDeleteFailed'))
  } finally {
    busyIds.value.delete(session.id)
  }
}

async function openArchived(session: SessionItem) {
  emit('openSession', session.id)
}

onMounted(() => {
  void loadArchived()
})
</script>

<template>
  <div class="archived-page">
    <header class="archived-header">
      <h2 class="archived-title">{{ t('archivedChatsSettings') }}</h2>
      <p class="archived-subtitle">{{ t('archivedChatsSubtitle') }}</p>
    </header>

    <div class="archived-toolbar">
      <div class="archived-search">
        <Search :size="15" class="archived-search-icon" aria-hidden="true" />
        <input
          v-model="query"
          type="search"
          class="archived-search-input"
          :placeholder="t('archivedSearchPlaceholder')"
          :aria-label="t('archivedSearchPlaceholder')"
        />
        <button
          v-if="query"
          type="button"
          class="archived-search-clear"
          :aria-label="t('clear')"
          @click="query = ''"
        >
          <X :size="13" aria-hidden="true" />
        </button>
      </div>

      <div class="archived-filters">
        <AppSelect
          class="archived-filter-select"
          :model-value="sortOrder"
          :options="sortOptions"
          :aria-label="t('archivedSortLabel')"
          @update:model-value="sortOrder = $event as 'archived' | 'updated'"
        />
        <AppSelect
          class="archived-filter-select"
          :model-value="projectFilter"
          :options="projectOptions"
          :aria-label="t('archivedAllProjects')"
          @update:model-value="projectFilter = String($event)"
        />
      </div>
    </div>

    <div v-if="loading && sessions.length === 0" class="archived-state">
      <LoadingSpinner size-class="w-5 h-5" />
    </div>

    <div v-else-if="sessions.length === 0" class="archived-state">
      <span class="archived-empty-icon">
        <Archive :size="22" :stroke-width="1.6" aria-hidden="true" />
      </span>
      <p class="archived-empty-title">{{ t('archivedEmptyTitle') }}</p>
      <p class="archived-empty-hint">{{ t('archivedEmptyHint') }}</p>
    </div>

    <div v-else-if="groupedSessions.length === 0" class="archived-state">
      <p class="archived-empty-title">{{ t('archivedNoMatch') }}</p>
    </div>

    <div v-else class="archived-groups">
      <section v-for="group in groupedSessions" :key="group.key" class="archived-group">
        <div class="archived-group-header">
          <div class="archived-group-name" v-tooltip.truncate="group.path || group.name">
            <Folder :size="15" :stroke-width="1.75" class="archived-group-icon" aria-hidden="true" />
            <span class="truncate">{{ group.name }}</span>
          </div>
          <span class="archived-group-count">{{ t('archivedGroupCount', { count: group.sessions.length }) }}</span>
        </div>

        <ul class="archived-list">
          <li v-for="session in group.sessions" :key="session.id" class="archived-row">
            <button type="button" class="archived-row-main" @click="openArchived(session)">
              <span class="archived-row-title">{{ session.name }}</span>
              <time class="archived-row-time" :datetime="session.archivedAt || session.updatedAt">
                {{ formatTime(session.archivedAt || session.updatedAt) }}
              </time>
            </button>

            <div class="archived-row-actions">
              <button
                type="button"
                class="archived-btn archived-btn--restore"
                :disabled="busyIds.has(session.id)"
                @click="unarchive(session)"
              >
                <span class="control-label">{{ t('sessionUnarchive') }}</span>
              </button>
              <button
                type="button"
                class="archived-btn archived-btn--delete"
                :class="{ 'archived-btn--confirm': confirmDeleteId === session.id }"
                :disabled="busyIds.has(session.id)"
                @click="removeSession(session)"
                @blur="confirmDeleteId === session.id && (confirmDeleteId = null)"
              >
                <span class="control-label">{{ confirmDeleteId === session.id ? t('archivedConfirmDelete') : t('delete') }}</span>
              </button>
            </div>
          </li>
        </ul>
      </section>
    </div>
  </div>
</template>

<style scoped>
.archived-page {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.archived-header {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.archived-title {
  margin: 0;
  font-size: 20px;
  font-weight: 650;
  color: var(--text-primary);
  line-height: 1.3;
}

.archived-subtitle {
  margin: 0;
  font-size: 13px;
  color: var(--text-secondary);
  line-height: 1.45;
}

.archived-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.archived-search {
  position: relative;
  flex: 1;
  min-width: 220px;
  display: flex;
  align-items: center;
}

.archived-search-icon {
  position: absolute;
  left: 12px;
  color: var(--text-muted);
  pointer-events: none;
}

.archived-search-input {
  width: 100%;
  height: 36px;
  padding: 0 30px 0 34px;
  border-radius: 999px;
  border: 1px solid var(--border-default, var(--border-subtle));
  background: var(--input-bg, var(--bg-main));
  color: var(--text-primary);
  font-size: 13px;
  outline: none;
  transition: border-color 140ms ease, box-shadow 140ms ease;
}

.archived-search-input::placeholder {
  color: var(--text-muted);
}

.archived-search-input:focus {
  border-color: var(--sb-brand);
  box-shadow: 0 0 0 2px var(--primary-alpha-12, rgba(99, 102, 241, 0.14));
}

.archived-search-clear {
  position: absolute;
  right: 8px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}

.archived-search-clear:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.archived-filters {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.archived-filter-select :deep(.select-trigger) {
  height: 36px;
  padding: 0 13px;
  border-radius: 999px;
  font-size: 13px;
  line-height: 1.25;
  max-width: 180px;
}

.archived-groups {
  display: flex;
  flex-direction: column;
  gap: 22px;
}

.archived-group {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.archived-group-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 4px 2px 8px;
  border-bottom: 1px solid var(--border-subtle);
}

.archived-group-name {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
}

.archived-group-icon {
  color: var(--text-secondary);
  flex-shrink: 0;
}

.archived-group-count {
  font-size: 12px;
  color: var(--text-muted);
  flex-shrink: 0;
  font-variant-numeric: tabular-nums;
}

.archived-list {
  list-style: none;
  margin: 0;
  padding: 0;
}

.archived-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 12px 4px;
  border-bottom: 1px solid var(--border-subtle);
  transition: background-color 120ms ease;
}

.archived-row:hover {
  background: var(--bg-subtle);
  border-radius: 8px;
  padding-inline: 8px;
  margin-inline: -4px;
}

.archived-row-main {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
  min-width: 0;
  flex: 1;
  border: 0;
  padding: 0;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.archived-row-title {
  max-width: 100%;
  font-size: 14px;
  font-weight: 500;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.archived-row-time {
  font-size: 12px;
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}

.archived-row-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.archived-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 28px;
  padding: 0 12px;
  border-radius: 7px;
  border: 1px solid transparent;
  font-size: 12px;
  font-weight: 500;
  line-height: 1.25;
  cursor: pointer;
  transition: background-color 130ms ease, color 130ms ease, border-color 130ms ease, opacity 130ms ease;
}

.archived-btn:disabled {
  opacity: 0.45;
  cursor: default;
}

.archived-btn--restore {
  background: var(--bg-subtle);
  border-color: var(--border-subtle);
  color: var(--text-primary);
}

.archived-btn--restore:hover:not(:disabled) {
  background: var(--bg-hover);
  border-color: var(--border-default, var(--border-subtle));
}

.archived-btn--delete {
  background: rgba(239, 68, 68, 0.1);
  color: #dc2626;
}

.archived-btn--delete:hover:not(:disabled) {
  background: rgba(239, 68, 68, 0.16);
}

.archived-btn--confirm {
  background: #dc2626;
  color: #ffffff;
}

.archived-btn--confirm:hover:not(:disabled) {
  background: #b91c1c;
}

.archived-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 44px 16px;
  text-align: center;
}

.archived-empty-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 44px;
  height: 44px;
  border-radius: 11px;
  background: var(--icon-tile-bg);
  border: 1px solid var(--icon-tile-border);
  box-shadow: var(--icon-tile-shadow);
  color: var(--icon-tile-color);
}

.archived-empty-title {
  margin: 0;
  font-size: 14px;
  font-weight: 500;
  color: var(--text-secondary);
}

.archived-empty-hint {
  margin: 0;
  font-size: 13px;
  color: var(--text-muted);
}
</style>
