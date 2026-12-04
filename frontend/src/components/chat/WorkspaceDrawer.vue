<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import hljs from 'highlight.js/lib/common'
import { ChevronRight, ChevronsDownUp, Copy, Eye, EyeOff, FileText, Folder, GitBranch, MessageSquarePlus, RefreshCw, History } from 'lucide-vue-next'
import { workspaceAPI, type WorkspaceFile, type WorkspaceGitDiff, type WorkspaceGitStatus, type WorkspaceTreeEntry } from '@/api/workspace'
import CheckpointDiff from '@/components/chat/CheckpointDiff.vue'
import { formatSize } from '@/utils/format'
import { isWindowsWorkspacePath, selectWorkspaceChange, type WorkspaceFileRequest } from '@/utils/workspaceInspector'
import type { LocalFileTarget } from '@/utils/localFileLink'
import { useToast } from '@/composables/useToast'
import { copyTextToClipboard } from '@/utils/clipboard'

const props = defineProps<{
  sessionId: string; directory: string; status?: WorkspaceGitStatus; statusLoading: boolean
  statusFailed: boolean; tab: 'git' | 'files'; canQuote: boolean
  requestedPath?: string; requestedFile?: WorkspaceFileRequest; canCheckpoint?: boolean
}>()
const emit = defineEmits<{ refresh: []; quote: [path: string]; checkpoints: [] }>()
const { t } = useI18n()
const toast = useToast()
const hidden = ref(false)
const folders = reactive(new Map<string, WorkspaceTreeEntry[]>())
const expanded = reactive(new Set<string>())
const loading = reactive(new Set<string>())
const folderErrors = reactive(new Set<string>())
const folderRequests = new Map<string, { controller: AbortController; done: Promise<void> }>()
const file = ref<WorkspaceFile>()
const diff = ref<WorkspaceGitDiff>()
const activePath = ref('')
const activeChange = ref('')
const previewBusy = ref(false)
const previewFailed = ref(false)
const codePane = ref<HTMLElement>()
const requestedLines = ref<Pick<LocalFileTarget, 'lineStart' | 'lineEnd'>>()
let previewRequest: AbortController | undefined

const directoryName = computed(() => props.directory.split(/[\\/]/).filter(Boolean).pop() || props.directory)
const caseInsensitive = computed(() => isWindowsWorkspacePath(props.directory))
function samePath(first: string, second: string) {
  return caseInsensitive.value ? first.toLowerCase() === second.toLowerCase() : first === second
}

const gitGroups = computed(() => {
  const changes = props.status?.changes ?? []
  return [
    { key: 'staged', items: changes.filter(item => !!item.staged).map(item => ({ ...item, code: item.staged, staged: true, stats: item.stagedStats })) },
    { key: 'changes', items: changes.filter(item => !!item.unstaged).map(item => ({ ...item, code: item.unstaged, staged: false, stats: item.unstagedStats })) },
    { key: 'untracked', items: changes.filter(item => item.untracked).map(item => ({ ...item, code: '?', staged: false, stats: item.unstagedStats })) },
  ].filter(group => group.items.length)
})

const visibleEntries = computed(() => {
  const result: { entry: WorkspaceTreeEntry; depth: number }[] = []
  function visit(path: string, depth: number) {
    for (const entry of folders.get(path) ?? []) {
      result.push({ entry, depth })
      if (expanded.has(entry.path)) visit(entry.path, depth + 1)
    }
  }
  visit('', 0)
  return result
})

const fileText = computed(() => (file.value?.content ?? '').replace(/\r\n/g, '\n'))
const lineCount = computed(() => fileText.value.split('\n').length)
const fileLines = computed(() => Array.from({ length: lineCount.value }, (_, index) => index + 1).join('\n'))
const highlightedLines = computed(() => {
  const lineStart = requestedLines.value?.lineStart
  if (!file.value || file.value.binary || !lineStart || lineStart > lineCount.value) return
  return {
    start: lineStart,
    end: Math.min(requestedLines.value?.lineEnd ?? lineStart, lineCount.value),
  }
})
const highlightedCode = computed(() => {
  const language = file.value?.language
  if (!language || !hljs.getLanguage(language)) return undefined
  return hljs.highlight(fileText.value, { language, ignoreIllegals: true }).value
})

function clearFiles() {
  for (const { controller } of folderRequests.values()) controller.abort()
  folderRequests.clear()
  folders.clear()
  expanded.clear()
  loading.clear()
  folderErrors.clear()
}

function clearPreview() {
  previewRequest?.abort()
  previewRequest = undefined
  activeChange.value = activePath.value = ''
  previewBusy.value = previewFailed.value = false
  file.value = diff.value = undefined
  requestedLines.value = undefined
}

function loadFolder(path: string) {
  const existing = folderRequests.get(path)
  if (existing) return existing.done
  const controller = new AbortController()
  loading.add(path)
  folderErrors.delete(path)
  const done = workspaceAPI.tree(props.sessionId, path, hidden.value, controller.signal)
    .then(items => {
      if (!controller.signal.aborted) folders.set(path, items)
    })
    .catch(() => {
      if (!controller.signal.aborted) folderErrors.add(path)
    })
    .finally(() => {
      if (folderRequests.get(path)?.controller === controller) {
        folderRequests.delete(path)
        loading.delete(path)
      }
    })
  folderRequests.set(path, { controller, done })
  return done
}

function toggleFolder(path: string) {
  if (expanded.delete(path)) return
  expanded.add(path)
  if (!folders.has(path)) void loadFolder(path)
}

async function selectFile(path: string, lines?: Pick<LocalFileTarget, 'lineStart' | 'lineEnd'>) {
  clearPreview()
  activePath.value = path
  requestedLines.value = lines
  const request = new AbortController()
  previewRequest = request
  previewBusy.value = true
  try {
    const content = await workspaceAPI.file(props.sessionId, path, request.signal)
    if (!request.signal.aborted) file.value = content
  } catch {
    if (!request.signal.aborted) previewFailed.value = true
  } finally {
    if (!request.signal.aborted) previewBusy.value = false
  }
}

async function revealRequestedFile(requested: WorkspaceFileRequest) {
  void selectFile(requested.path, requested)
  if (isWindowsWorkspacePath(requested.path) || requested.path.startsWith('/')) return
  const request = previewRequest
  const ancestors = requested.path.split('/').slice(0, -1)
  let parent = ''
  for (const name of ancestors) {
    if (!folders.has(parent)) await loadFolder(parent)
    if (request !== previewRequest) return
    const path = parent ? parent + '/' + name : name
    parent = folders.get(parent)?.find(entry => entry.isDirectory && samePath(entry.path, path))?.path ?? path
    expanded.add(parent)
  }
  if (!folders.has(parent)) await loadFolder(parent)
}

async function selectChange(path: string, staged: boolean) {
  clearPreview()
  activeChange.value = `${staged}:${path}`
  const request = new AbortController()
  previewRequest = request
  previewBusy.value = true
  try {
    const change = props.status?.changes.find(item => item.path === path)
    const oldPath = (staged ? change?.staged : change?.unstaged) === 'R' ? change?.oldPath : undefined
    const content = await workspaceAPI.diff(props.sessionId, path, staged, request.signal, oldPath)
    if (!request.signal.aborted) diff.value = content
  } catch {
    if (!request.signal.aborted) previewFailed.value = true
  } finally {
    if (!request.signal.aborted) previewBusy.value = false
  }
}

function refresh() {
  emit('refresh')
  clearFiles()
  if (props.tab === 'files') {
    void loadFolder('')
    if (activePath.value) void selectFile(activePath.value, requestedLines.value)
  }
}

function resetWorkspace() {
  clearFiles()
  clearPreview()
  if (props.tab === 'files') void loadFolder('')
}

watch([() => props.sessionId, () => props.directory], resetWorkspace, { immediate: true })
watch(() => props.status?.branch, (branch, previous) => {
  if (branch && previous && branch !== previous) resetWorkspace()
})
watch([codePane, highlightedLines], ([pane, range]) => {
  if (!pane || !range) return
  const lineHeight = Number.parseFloat(getComputedStyle(pane).lineHeight)
  const top = 8 + (range.start - 1) * lineHeight - pane.clientHeight / 3
  const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  pane.scrollTo({ top: Math.max(0, top), behavior: reducedMotion ? 'instant' : 'smooth' })
}, { flush: 'post' })
watch(() => props.tab, tab => {
  clearPreview()
  if (tab === 'files' && !folders.has('')) void loadFolder('')
})
watch(hidden, () => {
  clearFiles()
  clearPreview()
  void loadFolder('')
})
watch([() => props.tab, () => props.requestedFile], ([tab, requested]) => {
  if (tab === 'files' && requested) void revealRequestedFile(requested)
}, { immediate: true })
watch([() => props.tab, () => props.status, () => props.requestedPath], ([tab, status, requested], [, , oldRequested]) => {
  if (tab !== 'git') return
  const changes = status?.changes ?? []
  if (requested === oldRequested && activeChange.value) {
    const stage = activeChange.value.startsWith('true:')
    const path = activeChange.value.slice(stage ? 5 : 6)
    const change = changes.find(item => item.path === path)
    if (stage ? change?.staged : change?.unstaged || change?.untracked) {
      void selectChange(path, stage)
      return
    }
  }
  const selected = selectWorkspaceChange(changes, requested)
  if (selected) void selectChange(selected.path, selected.staged)
  else clearPreview()
}, { immediate: true })
onBeforeUnmount(() => { clearFiles(); clearPreview() })

async function copyPath(path: string) {
  if (await copyTextToClipboard(path)) toast.success(t('messageCopySuccess'))
  else toast.error(t('messageCopyFailed'))
}

</script>

<template>
  <section class="workspace-drawer" :aria-label="t('workspaceDrawer')">
    <header class="workspace-header">
      <code class="workspace-path" v-tooltip="directory">{{ directoryName }}</code>
      <button type="button" class="workspace-icon" v-tooltip="t('workspaceRefresh')" :aria-label="t('workspaceRefresh')" @click="refresh"><RefreshCw :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
      <button v-if="tab === 'git' && canCheckpoint" type="button" class="workspace-icon" :aria-label="t('checkpoints.title')" v-tooltip="t('checkpoints.title')" @click="emit('checkpoints')"><History :size="15" aria-hidden="true" /></button>
    </header>
    <template v-if="tab === 'git'">
      <p v-if="statusLoading && !status" class="workspace-state">{{ t('loading') }}</p>
      <p v-else-if="statusFailed" class="workspace-state" role="alert">{{ t('workspaceLoadFailed') }}</p>
      <p v-else-if="!status?.isRepo" class="workspace-state">{{ t('workspaceNoGit') }}</p>
      <template v-else>
        <div class="workspace-summary">
          <GitBranch :size="14" :stroke-width="1.75" aria-hidden="true" /><code>{{ status.branch }}</code>
          <span v-if="status.ahead" v-tooltip="t('workspaceAhead')">↑{{ status.ahead }}</span>
          <span v-if="status.behind" v-tooltip="t('workspaceBehind')">↓{{ status.behind }}</span>
          <span>{{ t('workspaceChangeCount', { count: status.changes.length, suffix: status.truncated ? '+' : '' }) }}</span>
        </div>
        <p v-if="!gitGroups.length" class="workspace-state">{{ t('workspaceClean') }}</p>
        <div v-else class="workspace-list sb-scrollbar">
          <div v-for="group in gitGroups" :key="group.key">
            <div class="workspace-group-title">{{ t(`workspaceGitGroup.${group.key}`) }} ({{ group.items.length }})</div>
            <button v-for="change in group.items" :key="change.path" type="button" class="workspace-row" :aria-pressed="activeChange === `${change.staged}:${change.path}`" v-tooltip="change.oldPath ? `${change.oldPath} → ${change.path}` : change.path" @click="selectChange(change.path, change.staged)">
              <span class="workspace-change" :data-code="change.code">{{ change.code }}</span>
              <span class="truncate grow">{{ change.path }}</span>
              <span v-if="change.stats && !change.stats.binary" class="workspace-line-stats">
                <span>+{{ change.stats.added }}</span> <span>−{{ change.stats.deleted }}</span>
              </span>
            </button>
          </div>
        </div>
        <div v-if="activeChange" class="workspace-preview sb-scrollbar">
          <p v-if="previewBusy" class="workspace-state">{{ t('loading') }}</p>
          <p v-else-if="previewFailed" class="workspace-state" role="alert">{{ t('workspaceLoadFailed') }}</p>
          <p v-else-if="diff?.binary" class="workspace-state">{{ t('workspaceBinaryDiff') }}</p>
          <template v-else-if="diff">
            <p v-if="diff.truncated" class="workspace-truncated" role="status">{{ t('workspaceTruncated') }}</p>
            <CheckpointDiff v-if="diff.diff" class="workspace-diff" :diff="diff.diff" />
            <p v-else-if="!diff.truncated" class="workspace-state">{{ t('workspaceEmptyDiff') }}</p>
          </template>
        </div>
      </template>
    </template>
    <template v-else>
      <div class="workspace-file-tools">
        <button type="button" class="workspace-icon" v-tooltip="t('workspaceHidden')" :aria-label="t('workspaceHidden')" :aria-pressed="hidden" @click="hidden = !hidden"><component :is="hidden ? Eye : EyeOff" :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
        <button type="button" class="workspace-icon" v-tooltip="t('workspaceCollapse')" :aria-label="t('workspaceCollapse')" @click="expanded.clear()"><ChevronsDownUp :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
      </div>
      <div class="workspace-list workspace-tree sb-scrollbar" :class="{ 'workspace-tree--full': !activePath }">
        <p v-if="loading.has('')" class="workspace-state">{{ t('loading') }}</p>
        <p v-else-if="folderErrors.has('')" class="workspace-state" role="alert">{{ t('workspaceLoadFailed') }}</p>
        <p v-else-if="!visibleEntries.length" class="workspace-state">{{ t('workspaceEmptyDirectory') }}</p>
        <template v-for="{ entry, depth } in visibleEntries" :key="entry.path">
          <button
            type="button" class="workspace-row" :style="{ paddingLeft: `${8 + depth * 14}px` }" v-tooltip="entry.path"
            :aria-expanded="entry.isDirectory ? expanded.has(entry.path) : undefined" :aria-pressed="entry.isDirectory ? undefined : samePath(activePath, entry.path)"
            @click="entry.isDirectory ? toggleFolder(entry.path) : selectFile(entry.path)"
          >
            <ChevronRight v-if="entry.isDirectory" :size="13" :stroke-width="1.75" class="shrink-0" :class="{ 'rotate-90': expanded.has(entry.path) }" aria-hidden="true" />
            <span v-else class="w-[13px] shrink-0" />
            <component :is="entry.isDirectory ? Folder : FileText" :size="14" :stroke-width="1.75" class="shrink-0" aria-hidden="true" />
            <span class="truncate">{{ entry.name }}</span>
          </button>
          <p v-if="expanded.has(entry.path) && (loading.has(entry.path) || folderErrors.has(entry.path) || folders.get(entry.path)?.length === 0)" class="workspace-tree-hint" :style="{ paddingLeft: `${36 + depth * 14}px` }">{{ t(loading.has(entry.path) ? 'loading' : folderErrors.has(entry.path) ? 'workspaceLoadFailed' : 'workspaceEmptyDirectory') }}</p>
        </template>
      </div>
      <div v-if="activePath" class="workspace-preview">
        <div class="workspace-preview-bar">
          <code class="workspace-path" v-tooltip="activePath">{{ activePath }}</code>
          <button type="button" class="workspace-icon" v-tooltip="t('workspaceCopyPath')" :aria-label="t('workspaceCopyPath')" @click="copyPath(activePath)"><Copy :size="14" :stroke-width="1.75" aria-hidden="true" /></button>
          <button type="button" class="workspace-icon" :disabled="!canQuote" v-tooltip="t('workspaceQuotePath')" :aria-label="t('workspaceQuotePath')" @click="emit('quote', activePath)"><MessageSquarePlus :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
        </div>
        <p v-if="previewBusy" class="workspace-state">{{ t('loading') }}</p>
        <p v-else-if="previewFailed" class="workspace-state" role="alert">{{ t('workspaceLoadFailed') }}</p>
        <p v-else-if="file?.binary" class="workspace-state">{{ t('workspaceBinary', { size: formatSize(file.size) }) }}</p>
        <template v-else-if="file">
          <p v-if="file.truncated" class="workspace-truncated" role="status">{{ t('workspaceTruncated') }}</p>
          <div
            ref="codePane" class="workspace-code sb-scrollbar" tabindex="0" :aria-label="activePath"
            :class="{ 'workspace-code--highlighted': highlightedLines }"
            :style="highlightedLines ? { '--line-offset': highlightedLines.start - 1, '--line-end': highlightedLines.end } : undefined"
          >
            <pre aria-hidden="true" class="workspace-lines">{{ fileLines }}</pre>
            <pre v-if="highlightedCode !== undefined"><code class="hljs" v-html="highlightedCode" /></pre>
            <pre v-else><code>{{ fileText }}</code></pre>
          </div>
        </template>
      </div>
    </template>
  </section>
</template>

<style scoped>
.workspace-drawer { display: flex; flex-direction: column; flex: 1; min-height: 0; color: var(--text-primary); font-size: 13px; }
.workspace-line-stats { flex-shrink: 0; font-size: 11px; }
.workspace-line-stats span:first-child { color: var(--tool-success-text); }
.workspace-line-stats span:last-child { color: var(--tool-error-text); }
.workspace-header, .workspace-preview-bar, .workspace-summary, .workspace-file-tools { display: flex; align-items: center; gap: 6px; min-width: 0; flex-shrink: 0; min-height: 34px; padding: 0 8px; border-bottom: 1px solid var(--border-subtle); }
.workspace-header { min-height: 44px; }
.workspace-tabs { display: flex; padding: 2px; gap: 2px; background: var(--bg-subtle); border-radius: 8px; }
.workspace-tabs button { padding: 4px 7px; border-radius: 6px; color: var(--text-secondary); font-size: 12px; white-space: nowrap; cursor: pointer; }
.workspace-tabs button[aria-pressed="true"], .workspace-icon[aria-pressed="true"] { background: var(--primary-alpha-10); color: var(--sb-brand); font-weight: 500; }
.workspace-count { padding: 0 2px; font: 11px var(--font-mono); }
.workspace-path { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-muted); font: 12px var(--font-mono); }
.workspace-icon { display: grid; place-items: center; flex: 0 0 26px; height: 26px; border-radius: 6px; color: var(--text-secondary); cursor: pointer; }
.workspace-icon:hover, .workspace-row:hover { background: var(--bg-hover); }
.workspace-icon:disabled { opacity: .45; cursor: default; }
.workspace-summary { color: var(--text-secondary); font-size: 12px; }
.workspace-summary code { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.workspace-summary span:last-child { margin-left: auto; white-space: nowrap; }
.workspace-list { flex-shrink: 0; max-height: 38%; overflow: auto; padding: 2px 4px 6px; }
.workspace-tree--full { flex: 1; max-height: none; }
.workspace-group-title { padding: 6px 8px 2px; font-size: 11px; font-weight: 600; color: var(--text-muted); }
.workspace-row { display: flex; align-items: center; gap: 5px; width: 100%; height: 28px; min-width: 0; padding: 0 8px; border-radius: 6px; text-align: left; font: 12px var(--font-mono); cursor: pointer; }
.workspace-row[aria-pressed="true"] { background: var(--primary-alpha-08); color: var(--sb-brand); }
.workspace-change { flex: 0 0 16px; color: var(--text-secondary); text-align: center; font-weight: 600; }
.workspace-change[data-code="M"] { color: var(--color-warning); }
.workspace-change[data-code="A"], .workspace-change[data-code="?"] { color: var(--color-success); }
.workspace-change[data-code="D"], .workspace-change[data-code="U"] { color: var(--color-danger); }
.workspace-change[data-code="R"] { color: var(--sb-brand); }
.workspace-preview { display: flex; flex-direction: column; flex: 1; min-height: 0; border-top: 1px solid var(--border-subtle); overflow: auto; }
.workspace-diff { flex: 1; max-height: none; border: 0; border-radius: 0; }
.workspace-state, .workspace-tree-hint { padding: 10px 12px; color: var(--text-secondary); font-size: 12px; }
.workspace-tree-hint { padding-top: 2px; padding-bottom: 4px; }
.workspace-truncated { padding: 6px 8px; flex-shrink: 0; background: var(--warning-alpha-12); color: var(--tool-pending-text); font-size: 12px; }
.workspace-code { display: flex; align-items: flex-start; flex: 1; min-height: 0; overflow: auto; color: var(--text-primary); background: var(--bg-subtle); font: 12px/1.6 var(--font-mono); }
.workspace-code pre { flex: 1 0 auto; min-width: max-content; min-height: 100%; padding: 8px; tab-size: 4; }
.workspace-code :deep(.hljs-keyword), .workspace-code :deep(.hljs-type) { color: var(--sb-brand); }
.workspace-code :deep(.hljs-string) { color: var(--tool-success-text); }
.workspace-code :deep(.hljs-comment) { color: var(--text-muted); }
.workspace-code :deep(.hljs-number) { color: var(--tool-pending-text); }
.workspace-code .workspace-lines { position: sticky; left: 0; flex: 0 0 auto; padding-inline: 10px; text-align: right; color: var(--text-muted); background: var(--bg-subtle); user-select: none; }
.workspace-code--highlighted pre {
  --highlight-from: calc(8px + var(--line-offset) * 1lh);
  --highlight-through: calc(8px + var(--line-end) * 1lh);
  background-image: linear-gradient(transparent var(--highlight-from), var(--primary-alpha-18) var(--highlight-from) var(--highlight-through), transparent var(--highlight-through));
}
.workspace-drawer button:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: -2px; }
</style>
