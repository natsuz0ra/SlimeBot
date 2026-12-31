<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { isAxiosError } from 'axios'
import hljs from 'highlight.js/lib/common'
import { Check, ChevronDown, ChevronRight, ChevronsDownUp, Copy, Eye, EyeOff, FileText, Folder, GitBranch, RefreshCw, History, WrapText } from 'lucide-vue-next'
import { workspaceAPI, type WorkspaceFile, type WorkspaceGitDiff, type WorkspaceGitStatus, type WorkspaceTreeEntry } from '@/api/workspace'
import CheckpointDiff from '@/components/chat/CheckpointDiff.vue'
import { formatSize } from '@/utils/format'
import { isWindowsWorkspacePath, resolveWorkspaceFilePreviewPath, selectWorkspaceChange, type WorkspaceFileRequest } from '@/utils/workspaceInspector'
import { buildFileBreadcrumbs, isMarkdownFile, splitHighlightedLines } from '@/utils/workspaceFileViewer'
import { renderMarkdown } from '@/utils/markdown'
import type { LocalFileTarget } from '@/utils/localFileLink'
import { useToast } from '@/composables/useToast'
import { copyTextToClipboard } from '@/utils/clipboard'

const props = defineProps<{
  sessionId: string; directory: string; status?: WorkspaceGitStatus; statusLoading: boolean
  statusFailed: boolean; statusAccessDenied?: boolean; tab: 'git' | 'files'; canQuote: boolean
  requestedPath?: string; requestedFile?: WorkspaceFileRequest; canCheckpoint?: boolean
  editorAvailable?: boolean
}>()
const emit = defineEmits<{ refresh: []; quote: [path: string]; checkpoints: []; accessDenied: [directory: string] }>()
const { t } = useI18n()
const toast = useToast()
const hidden = ref(false)
const folders = reactive(new Map<string, WorkspaceTreeEntry[]>())
const expanded = reactive(new Set<string>())
const loading = reactive(new Set<string>())
const folderErrors = reactive(new Set<string>())
const deniedFolders = reactive(new Set<string>())
const folderRequests = new Map<string, { controller: AbortController; done: Promise<void> }>()
const file = ref<WorkspaceFile>()
const diff = ref<WorkspaceGitDiff>()
const activePath = ref('')
const activeChange = ref('')
const previewBusy = ref(false)
const previewFailed = ref(false)
const previewAccessDenied = ref(false)
const codePane = ref<HTMLElement>()
const requestedLines = ref<Pick<LocalFileTarget, 'lineStart' | 'lineEnd'>>()
const markdownPreview = ref(false)
const editorMenuOpen = ref(false)
const editorMenu = ref<HTMLElement>()
const contentCopied = ref(false)
let previewRequest: AbortController | undefined
let copyTimer: ReturnType<typeof setTimeout> | undefined
const desktop = typeof window === 'undefined' ? undefined : window.slimebotDesktop
const deferLinkedFileTree = computed(() => desktop?.platform === 'darwin' && Boolean(props.requestedFile))
const showPermissionSettings = computed(() => desktop?.platform === 'darwin' && desktop.openWorkspacePermissionSettings && (
  props.tab === 'git' ? props.statusAccessDenied || previewAccessDenied.value : deniedFolders.size > 0 || previewAccessDenied.value
))

function openPermissionSettings() {
  void desktop?.openWorkspacePermissionSettings?.().catch(() => toast.error(t('workspacePermissionDenied')))
}

const WORD_WRAP_STORAGE_KEY = 'slimebot:workspace-file-wrap'
function readWordWrap() {
  if (typeof localStorage === 'undefined') return true
  try {
    const saved = localStorage.getItem(WORD_WRAP_STORAGE_KEY)
    return saved === null ? true : saved === 'true'
  } catch {
    return true
  }
}
const wordWrap = ref(readWordWrap())
watch(wordWrap, value => {
  if (typeof localStorage === 'undefined') return
  try { localStorage.setItem(WORD_WRAP_STORAGE_KEY, String(value)) } catch { /* ignore storage failures */ }
})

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
const codeLines = computed(() => splitHighlightedLines(highlightedCode.value ?? fileText.value
  .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')))
const fileBreadcrumbs = computed(() => buildFileBreadcrumbs(props.directory, activePath.value))
const markdownFile = computed(() => isMarkdownFile(activePath.value, file.value?.language))
const renderedMarkdown = computed(() => renderMarkdown(fileText.value, { codeCopyButton: true, sessionId: props.sessionId }))
const canOpenEditor = computed(() => Boolean(props.editorAvailable && desktop?.openFileInEditor))
const canRevealFile = computed(() => Boolean(desktop?.revealFile))
const revealLabel = computed(() => t(desktop?.platform === 'darwin' ? 'workspaceRevealInFinder' : 'workspaceRevealInExplorer'))
const editorTooltip = computed(() => {
  if (!desktop) return t('desktopRequiresApp')
  return props.editorAvailable ? t('workspaceOpenInVSCode') : t('desktopEditorUnavailable')
})
watch(markdownFile, value => { if (!value) markdownPreview.value = false })

function clearFiles() {
  for (const { controller } of folderRequests.values()) controller.abort()
  folderRequests.clear()
  folders.clear()
  expanded.clear()
  loading.clear()
  folderErrors.clear()
  deniedFolders.clear()
}

function clearPreview() {
  previewRequest?.abort()
  previewRequest = undefined
  activeChange.value = activePath.value = ''
  previewBusy.value = previewFailed.value = false
  previewAccessDenied.value = false
  file.value = diff.value = undefined
  requestedLines.value = undefined
  markdownPreview.value = false
  editorMenuOpen.value = false
  contentCopied.value = false
  if (copyTimer) clearTimeout(copyTimer)
}

function closeFileView() {
  clearPreview()
  if (!folders.has('') && !folderRequests.has('')) void loadFolder('')
}

async function revealFolder(folderPath: string) {
  closeFileView()
  let parent = ''
  for (const name of folderPath.split('/').filter(Boolean)) {
    if (!folders.has(parent)) await loadFolder(parent)
    if (folderErrors.has(parent)) return
    const path = parent ? `${parent}/${name}` : name
    parent = folders.get(parent)?.find(entry => entry.isDirectory && samePath(entry.path, path))?.path ?? path
    expanded.add(parent)
  }
  if (!folders.has(parent)) await loadFolder(parent)
}

function loadFolder(path: string) {
  const existing = folderRequests.get(path)
  if (existing) return existing.done
  const controller = new AbortController()
  loading.add(path)
  folderErrors.delete(path)
  deniedFolders.delete(path)
  const done = workspaceAPI.tree(props.sessionId, path, hidden.value, controller.signal, props.directory)
    .then(items => {
      if (!controller.signal.aborted) folders.set(path, items)
    })
    .catch(error => {
      if (controller.signal.aborted) return
      folderErrors.add(path)
      if (isAxiosError(error) && error.response?.status === 403) {
        deniedFolders.add(path)
        emit('accessDenied', props.directory)
      }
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
    const content = await workspaceAPI.file(props.sessionId, path, request.signal, props.directory)
    if (!request.signal.aborted) file.value = content
  } catch (error) {
    if (request.signal.aborted) return
    previewFailed.value = true
    previewAccessDenied.value = isAxiosError(error) && error.response?.status === 403
  } finally {
    if (!request.signal.aborted) previewBusy.value = false
  }
}

async function revealRequestedFile(requested: WorkspaceFileRequest) {
  void selectFile(requested.path, requested)
  if (deferLinkedFileTree.value || isWindowsWorkspacePath(requested.path) || requested.path.startsWith('/')) return
  const request = previewRequest
  const ancestors = requested.path.split('/').slice(0, -1)
  let parent = ''
  for (const name of ancestors) {
    if (!folders.has(parent)) await loadFolder(parent)
    if (request !== previewRequest || folderErrors.has(parent)) return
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
  } catch (error) {
    if (request.signal.aborted) return
    previewFailed.value = true
    if (isAxiosError(error) && error.response?.status === 403) {
      previewAccessDenied.value = true
      emit('accessDenied', props.directory)
    }
  } finally {
    if (!request.signal.aborted) previewBusy.value = false
  }
}

function refresh() {
  emit('refresh')
  clearFiles()
  if (props.tab === 'files') {
    if (activePath.value) void selectFile(activePath.value, requestedLines.value)
    if (!activePath.value || !deferLinkedFileTree.value) void loadFolder('')
  }
}

function resetWorkspace() {
  clearFiles()
  clearPreview()
  if (props.tab === 'files' && !deferLinkedFileTree.value) void loadFolder('')
}

watch([() => props.sessionId, () => props.directory], resetWorkspace, { immediate: true })
watch(() => props.status?.branch, (branch, previous) => {
  if (branch && previous && branch !== previous) resetWorkspace()
})
watch([codePane, highlightedLines, codeLines, activePath, wordWrap, markdownPreview], () => {
  const pane = codePane.value
  const range = highlightedLines.value
  if (!pane || !range) return
  const row = pane.querySelector<HTMLElement>(`[data-line="${range.start}"]`)
  if (!row) return
  const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  pane.scrollTo({ top: Math.max(0, row.offsetTop - pane.clientHeight / 3), behavior: reducedMotion ? 'instant' : 'smooth' })
}, { flush: 'post' })
watch(() => props.tab, tab => {
  clearPreview()
  if (tab === 'files' && !deferLinkedFileTree.value && !folders.has('')) void loadFolder('')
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

function closeEditorMenuOnOutsideClick(event: PointerEvent) {
  if (event.target instanceof Node && !editorMenu.value?.contains(event.target)) editorMenuOpen.value = false
}
watch(editorMenuOpen, open => {
  if (typeof document === 'undefined') return
  if (open) document.addEventListener('pointerdown', closeEditorMenuOnOutsideClick)
  else document.removeEventListener('pointerdown', closeEditorMenuOnOutsideClick)
})
function handleViewerKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || !editorMenuOpen.value) return
  event.preventDefault()
  event.stopPropagation()
  editorMenuOpen.value = false
}
onBeforeUnmount(() => {
  clearFiles()
  clearPreview()
  if (copyTimer) clearTimeout(copyTimer)
  if (typeof document !== 'undefined') document.removeEventListener('pointerdown', closeEditorMenuOnOutsideClick)
})

async function openViewedFileInEditor() {
  if (!canOpenEditor.value) return
  editorMenuOpen.value = false
  try {
    await desktop!.openFileInEditor(fileBreadcrumbs.value.fullPath, highlightedLines.value?.start)
  } catch {
    toast.error(t('desktopOpenEditorFailed'))
  }
}

async function revealViewedFile() {
  editorMenuOpen.value = false
  if (!desktop?.revealFile) {
    toast.warning(t('desktopRequiresApp'))
    return
  }
  try {
    await desktop.revealFile(fileBreadcrumbs.value.fullPath)
  } catch {
    toast.error(t('workspaceRevealFileFailed'))
  }
}

async function copyContent() {
  if (!file.value || file.value.binary) return
  if (await copyTextToClipboard(fileText.value)) {
    toast.success(t('messageCopySuccess'))
    contentCopied.value = true
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => { contentCopied.value = false }, 1500)
  } else {
    toast.error(t('messageCopyFailed'))
  }
}

async function handleWorkspaceMarkdownClick(event: MouseEvent) {
  const target = event.target instanceof Element ? event.target : null
  const localFileLink = target?.closest<HTMLAnchorElement>('a.markdown-file-link[data-local-file-path]')
  if (localFileLink) {
    event.preventDefault()
    const { localFilePath, lineStart, lineEnd } = localFileLink.dataset
    if (!localFilePath) return
    const path = resolveWorkspaceFilePreviewPath(props.directory, localFilePath, caseInsensitive.value)
    if (path) await selectFile(path, { lineStart: lineStart ? Number(lineStart) : undefined, lineEnd: lineEnd ? Number(lineEnd) : undefined })
    else toast.warning(t('workspaceInvalid'))
    return
  }
  const button = target?.closest<HTMLButtonElement>('.md-code-copy-btn, .markdown-code-copy-btn')
  if (!button) return
  const code = button.closest('.markdown-code-block')?.querySelector('pre code')?.textContent
    ?? button.parentElement?.querySelector('pre code')?.textContent
    ?? ''
  if (await copyTextToClipboard(code.replace(/\n+$/, ''))) toast.success(t('messageCopySuccess'))
  else toast.error(t('messageCopyFailed'))
}

function isHighlightedLine(line: number) {
  const range = highlightedLines.value
  return Boolean(range && line >= range.start && line <= range.end)
}
</script>

<template>
  <section class="workspace-drawer" :aria-label="t('workspaceDrawer')">
    <header v-if="tab === 'git' || !activePath" class="workspace-header workspace-subbar">
      <code class="workspace-path" v-tooltip="{ text: directory, truncate: directory === directoryName }">{{ directoryName }}</code>
      <div class="workspace-subbar-actions">
        <button v-if="tab === 'files'" type="button" class="workspace-icon" v-tooltip="t('workspaceHidden')" :aria-label="t('workspaceHidden')" :aria-pressed="hidden" @click="hidden = !hidden"><component :is="hidden ? Eye : EyeOff" :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
        <button v-if="tab === 'files'" type="button" class="workspace-icon" v-tooltip="t('workspaceCollapse')" :aria-label="t('workspaceCollapse')" @click="expanded.clear()"><ChevronsDownUp :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
        <button type="button" class="workspace-icon" v-tooltip="t('workspaceRefresh')" :aria-label="t('workspaceRefresh')" @click="refresh"><RefreshCw :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
        <button v-if="tab === 'git' && canCheckpoint" type="button" class="workspace-icon" :aria-label="t('checkpoints.title')" v-tooltip="t('checkpoints.title')" @click="emit('checkpoints')"><History :size="15" aria-hidden="true" /></button>
      </div>
    </header>
    <p v-if="showPermissionSettings" class="workspace-state" role="status">
      {{ t('workspacePermissionDenied') }}
      <button type="button" class="underline" @click="openPermissionSettings">{{ t('workspacePermissionSettings') }}</button>
    </p>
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
            <button v-for="change in group.items" :key="change.path" type="button" class="workspace-row" :aria-pressed="activeChange === `${change.staged}:${change.path}`" v-tooltip="{ text: change.oldPath ? `${change.oldPath} → ${change.path}` : change.path, truncate: !change.oldPath }" @click="selectChange(change.path, change.staged)">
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
      <template v-if="!activePath">
        <div class="workspace-list workspace-tree workspace-tree--full sb-scrollbar">
          <p v-if="loading.has('')" class="workspace-state">{{ t('loading') }}</p>
          <p v-else-if="folderErrors.has('')" class="workspace-state" role="alert">{{ t('workspaceLoadFailed') }}</p>
          <p v-else-if="!visibleEntries.length" class="workspace-state">{{ t('workspaceEmptyDirectory') }}</p>
          <template v-for="{ entry, depth } in visibleEntries" :key="entry.path">
            <button
              type="button" class="workspace-row" :style="{ paddingLeft: `${8 + depth * 14}px` }" v-tooltip="{ text: entry.path, truncate: entry.path === entry.name }"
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
      </template>
      <div v-else class="workspace-file-viewer" @keydown="handleViewerKeydown">
        <div class="workspace-file-viewer-bar workspace-subbar">
          <nav class="workspace-file-breadcrumbs" :aria-label="fileBreadcrumbs.fullPath">
            <button type="button" class="workspace-breadcrumb-root" v-tooltip="fileBreadcrumbs.isExternal ? t('workspaceBackToRoot') : directory" @click="closeFileView">
              {{ fileBreadcrumbs.rootLabel }}
            </button>
            <template v-for="segment in fileBreadcrumbs.segments" :key="segment.folderPath ?? `file:${fileBreadcrumbs.fullPath}`">
              <ChevronRight :size="12" :stroke-width="1.75" class="workspace-breadcrumb-separator" aria-hidden="true" />
              <code v-if="segment.isCurrent" class="workspace-breadcrumb-current" v-tooltip="{ text: fileBreadcrumbs.fullPath, truncate: fileBreadcrumbs.fullPath === segment.label }">{{ segment.label }}</code>
              <button v-else type="button" class="workspace-breadcrumb-folder" v-tooltip="{ text: segment.folderPath, truncate: segment.folderPath === segment.label }" @click="revealFolder(segment.folderPath!)">{{ segment.label }}</button>
            </template>
          </nav>
          <div class="workspace-file-actions workspace-subbar-actions">
            <div ref="editorMenu" class="workspace-editor-split">
              <button type="button" class="workspace-editor-main" :disabled="!canOpenEditor" v-tooltip="editorTooltip" :aria-label="t('workspaceOpenInVSCode')" @click="openViewedFileInEditor">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M23.15 2.587 18.21.21a1.494 1.494 0 0 0-1.705.29l-9.46 8.63-4.12-3.128a.999.999 0 0 0-1.276.057L.327 7.261A1 1 0 0 0 .326 8.74L3.899 12 .326 15.26a1 1 0 0 0 .001 1.479l1.34 1.201a.999.999 0 0 0 1.276.057l4.12-3.128 9.46 8.63a1.492 1.492 0 0 0 1.704.29l4.942-2.377A1.5 1.5 0 0 0 24 20.06V3.939a1.5 1.5 0 0 0-.85-1.352ZM18.004 17.448 10.826 12l7.178-5.448v10.896Z" /></svg>
              </button>
              <button type="button" class="workspace-editor-chevron" v-tooltip="t('workspaceOpenMenu')" :aria-label="t('workspaceOpenMenu')" aria-haspopup="menu" :aria-expanded="editorMenuOpen" @click.stop="editorMenuOpen = !editorMenuOpen">
                <ChevronDown :size="12" :stroke-width="1.75" aria-hidden="true" />
              </button>
              <div v-if="editorMenuOpen" class="workspace-editor-menu" role="menu" @click.stop>
                <button type="button" role="menuitem" :disabled="!canOpenEditor" v-tooltip="canOpenEditor ? undefined : editorTooltip" @click="openViewedFileInEditor">{{ t('workspaceOpenInVSCode') }}</button>
                <button type="button" role="menuitem" :disabled="!canRevealFile" v-tooltip="canRevealFile ? undefined : t('desktopRequiresApp')" @click="revealViewedFile">{{ revealLabel }}</button>
              </div>
            </div>
            <button v-if="markdownFile" type="button" class="workspace-icon" :aria-pressed="markdownPreview" v-tooltip="t(markdownPreview ? 'workspaceViewSource' : 'workspacePreviewMarkdown')" :aria-label="t(markdownPreview ? 'workspaceViewSource' : 'workspacePreviewMarkdown')" @click="markdownPreview = !markdownPreview">
              <component :is="markdownPreview ? EyeOff : Eye" :size="15" :stroke-width="1.75" aria-hidden="true" />
            </button>
            <button type="button" class="workspace-icon" :disabled="markdownPreview" :aria-pressed="wordWrap" v-tooltip="t(wordWrap ? 'workspaceWrapDisable' : 'workspaceWrapEnable')" :aria-label="t(wordWrap ? 'workspaceWrapDisable' : 'workspaceWrapEnable')" @click="wordWrap = !wordWrap"><WrapText :size="15" :stroke-width="1.75" aria-hidden="true" /></button>
            <button type="button" class="workspace-icon" :disabled="!file || file.binary" v-tooltip="t('workspaceCopyContent')" :aria-label="t('workspaceCopyContent')" @click="copyContent"><component :is="contentCopied ? Check : Copy" :size="14" :stroke-width="1.75" aria-hidden="true" /></button>
          </div>
        </div>
        <p v-if="file?.truncated" class="workspace-truncated" role="status">{{ t('workspaceTruncated') }}</p>
        <p v-if="previewBusy" class="workspace-state">{{ t('loading') }}</p>
        <p v-else-if="previewFailed" class="workspace-state" role="alert">{{ t('workspaceLoadFailed') }}</p>
        <p v-else-if="file?.binary" class="workspace-state">{{ t('workspaceBinary', { size: formatSize(file.size) }) }}</p>
        <template v-else-if="file">
          <div v-if="markdownPreview" class="workspace-markdown bubble-markdown sb-scrollbar" @click="handleWorkspaceMarkdownClick" v-html="renderedMarkdown" />
          <div v-else ref="codePane" class="workspace-code sb-scrollbar" :class="{ 'workspace-code--wrap': wordWrap }" :style="{ '--line-gutter-digits': Math.max(2, String(lineCount).length) }" tabindex="0" :aria-label="activePath">
            <div v-for="(line, index) in codeLines" :key="index" class="workspace-code-line" :class="{ 'workspace-code-line--highlighted': isHighlightedLine(index + 1) }" :data-line="index + 1">
              <span class="workspace-code-gutter" aria-hidden="true">{{ index + 1 }}</span>
              <code class="workspace-code-content hljs" v-html="line" />
            </div>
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
.workspace-subbar { display: flex; align-items: center; gap: 6px; min-width: 0; flex-shrink: 0; min-height: 40px; padding: 0 6px 0 10px; border-bottom: 1px solid var(--border-subtle); }
.workspace-summary { display: flex; align-items: center; gap: 6px; min-width: 0; flex-shrink: 0; min-height: 34px; padding: 0 8px; border-bottom: 1px solid var(--border-subtle); }
.workspace-tabs { display: flex; padding: 2px; gap: 2px; background: var(--bg-subtle); border-radius: 8px; }
.workspace-tabs button { display: inline-flex; align-items: center; justify-content: center; padding: 4px 7px; border-radius: 6px; color: var(--text-secondary); font-size: 12px; white-space: nowrap; cursor: pointer; }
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
.workspace-file-viewer { display: flex; flex-direction: column; flex: 1; min-height: 0; overflow: hidden; }
.workspace-file-breadcrumbs { display: flex; align-items: center; gap: 2px; min-width: 0; flex: 1; overflow: hidden; white-space: nowrap; }
.workspace-breadcrumb-root, .workspace-breadcrumb-folder { flex: 0 1 auto; min-width: 20px; max-width: 140px; overflow: hidden; text-overflow: ellipsis; color: var(--text-muted); font: 12px var(--font-mono); cursor: pointer; }
.workspace-breadcrumb-root:hover, .workspace-breadcrumb-folder:hover { color: var(--text-primary); }
.workspace-breadcrumb-separator { flex: 0 0 auto; color: var(--text-muted); opacity: .65; }
.workspace-breadcrumb-current { flex: 0 1 auto; min-width: 64px; overflow: hidden; text-overflow: ellipsis; color: var(--text-primary); font: 600 12px var(--font-mono); }
.workspace-subbar-actions { display: flex; align-items: center; gap: 2px; flex: 0 0 auto; }
.workspace-editor-split { position: relative; display: flex; align-items: center; height: 26px; margin-right: 2px; flex: 0 0 auto; }
.workspace-editor-main, .workspace-editor-chevron { display: grid; place-items: center; height: 26px; border: 1px solid var(--border-subtle); background: var(--bg-subtle); color: var(--text-secondary); cursor: pointer; }
.workspace-editor-main { width: 32px; border-radius: 7px 0 0 7px; color: #007acc; }
.workspace-editor-chevron { width: 23px; border-left: 0; border-radius: 0 7px 7px 0; }
.workspace-editor-main:hover:not(:disabled) { background: var(--bg-hover); }
.workspace-editor-chevron:hover { background: var(--bg-hover); color: var(--text-primary); }
.workspace-editor-main:disabled { color: var(--text-secondary); opacity: .45; cursor: default; }
.workspace-editor-menu { position: absolute; top: calc(100% + 5px); right: 0; z-index: 40; min-width: 184px; padding: 5px; border: 0.5px solid var(--glass-menu-border); border-radius: 14px; background: var(--glass-menu-bg); -webkit-backdrop-filter: var(--glass-menu-blur); backdrop-filter: var(--glass-menu-blur); box-shadow: var(--glass-menu-shadow); display: flex; flex-direction: column; gap: 1px; }
.workspace-editor-menu button { display: block; width: 100%; padding: 7px 9px; border-radius: 9px; color: var(--text-primary); text-align: left; font-size: 12.5px; white-space: nowrap; cursor: pointer; transition: background-color 110ms ease, color 110ms ease; }
.workspace-editor-menu button:hover:not(:disabled) { background: var(--glass-menu-active-bg); color: var(--glass-menu-active-fg); }
.workspace-editor-menu button:disabled { color: var(--text-muted); opacity: .55; cursor: default; }
.workspace-markdown { flex: 1; min-height: 0; overflow: auto; padding: 16px; background: var(--bg-subtle); font-size: 13px; line-height: 1.65; }
.workspace-markdown :deep(.markdown-code-block) { position: relative; max-width: 100%; margin: 10px 0; }
.workspace-markdown :deep(.markdown-code-block pre) { margin: 0; padding-right: 48px; }
.workspace-markdown :deep(.markdown-code-copy-btn)::before { content: ''; display: block; width: 14px; height: 14px; background: currentColor; -webkit-mask: url("data:image/svg+xml,%3Csvg viewBox='0 0 24 24' xmlns='http://www.w3.org/2000/svg'%3E%3Cpath d='M19,21H8V7H19M19,5H8A2,2 0 0,0 6,7V21A2,2 0 0,0 8,23H19A2,2 0 0,0 21,21V7A2,2 0 0,0 19,5M16,1H4A2,2 0 0,0 2,3V17H4V3H16V1Z'/%3E%3C/svg%3E") center / contain no-repeat; mask: url("data:image/svg+xml,%3Csvg viewBox='0 0 24 24' xmlns='http://www.w3.org/2000/svg'%3E%3Cpath d='M19,21H8V7H19M19,5H8A2,2 0 0,0 6,7V21A2,2 0 0,0 8,23H19A2,2 0 0,0 21,21V7A2,2 0 0,0 19,5M16,1H4A2,2 0 0,0 2,3V17H4V3H16V1Z'/%3E%3C/svg%3E") center / contain no-repeat; }
.workspace-code { position: relative; display: grid; grid-template-columns: minmax(0, 1fr); align-content: start; flex: 1; min-height: 0; overflow: auto; padding: 8px 0; color: var(--text-primary); background: var(--bg-subtle); font: 12px/1.6 var(--font-mono); }
.workspace-code-line { display: grid; grid-template-columns: calc(var(--line-gutter-digits, 2) * 1ch + 20px) minmax(0, 1fr); min-width: 100%; }
.workspace-code:not(.workspace-code--wrap) .workspace-code-line { width: 100%; min-width: max-content; }
.workspace-code-gutter { position: sticky; left: 0; z-index: 2; padding: 0 10px; color: var(--text-muted); background: var(--bg-subtle); text-align: right; font-variant-numeric: tabular-nums; user-select: none; }
.workspace-code-content { display: block; min-width: 0; padding: 0 8px; white-space: pre; tab-size: 4; }
.workspace-code--wrap .workspace-code-content { white-space: pre-wrap; overflow-wrap: anywhere; }
.workspace-code-line--highlighted { background: var(--primary-alpha-18); }
.workspace-code-line--highlighted .workspace-code-gutter { background: var(--bg-subtle); box-shadow: inset 0 0 0 999px var(--primary-alpha-18); }
.workspace-code :deep(.hljs-keyword), .workspace-code :deep(.hljs-type) { color: var(--sb-brand); }
.workspace-code :deep(.hljs-string) { color: var(--tool-success-text); }
.workspace-code :deep(.hljs-comment) { color: var(--text-muted); }
.workspace-code :deep(.hljs-number) { color: var(--tool-pending-text); }
.workspace-drawer button:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: -2px; }
</style>
