<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, proxyRefs, ref, useId, watch } from 'vue'
import { mdiCheck, mdiClose, mdiMicrophoneOff, mdiMicrophoneOutline, mdiPaperclip } from '@mdi/js'
import { useI18n } from 'vue-i18n'
import { ArrowUp, Copy, CornerUpLeft, ClipboardPaste, Eye, Pencil, Quote, Scissors, TextSelect, X } from 'lucide-vue-next'
import ProviderIcon from '@/components/ui/ProviderIcon.vue'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import TruncationTooltip from '@/components/ui/TruncationTooltip.vue'
import AppContextMenu, { type AppContextMenuItem } from '@/components/ui/AppContextMenu.vue'
import type { SelectOption } from '@/components/ui/AppSelect.vue'
import { formatSize } from '@/utils/format'
import { extractPastedFiles, isImageFile, mergePendingFiles } from '@/utils/chatAttachments'
import {
  classifyDroppedFiles,
  extractPickedFiles,
  type DroppedFileReference,
} from '@/utils/droppedFiles'
import {
  decorateComposerMarkdown,
  findAdjacentFileToken,
  getSerializedCaretOffset,
  getSerializedSelectionOffsets,
  insertFileTokensAtSelection,
  insertTextAtSelection,
  isComposerVisuallyEmpty,
  placeComposerCaretAtEnd,
  renderFileReferencesToComposer,
  renderPlainTextToComposer,
  replaceSerializedRangeWithFileTokens,
  replaceSerializedRangeWithText,
  serializeComposerNodes,
  setSerializedSelection,
} from '@/utils/composerRichInput'
import { hasMarkdownSyntax, markdownIndent, toggleMarkdownWrap, type ComposerMarkdownEdit } from '@/utils/composerMarkdown'
import { useToast } from '@/composables/useToast'
import type { BackgroundTaskData, ContextUsageData } from '@/api/chatSocket'
import type { ApprovalMode } from '@/types/settings'
import WorkspacePicker from '@/components/chat/WorkspacePicker.vue'
import BackgroundTasksBar from '@/components/chat/BackgroundTasksBar.vue'
import ContextUsagePopover from '@/components/chat/ContextUsagePopover.vue'
import ComposerModelMenu from '@/components/chat/ComposerModelMenu.vue'
import SlashCommandMenu from '@/components/chat/SlashCommandMenu.vue'
import FileMentionMenu from '@/components/chat/FileMentionMenu.vue'
import UserMarkdown from '@/components/chat/UserMarkdown.vue'
import { workspaceAPI } from '@/api/workspace'
import { findFileMention } from '../../../../shared/chat-protocol/fileMentions.js'
import { resolveWorkspaceFilePreviewPath } from '@/utils/workspaceInspector'
import { filterSlashCommands, slashQuery, type SlashCommand, type WorkspaceCommand } from '@/utils/slashCommands'
import { composerModelTriggerLabels } from '@/utils/composerModelMenu'
import { normalizePromptSuggestion, shouldShowPromptSuggestion } from '@/utils/promptSuggestion'
import { useVoiceInput } from '@/composables/chat/useVoiceInput'
import { detectMacPlatform } from '@/utils/shortcuts'
import { formatRecordingDuration, formatVoiceShortcut, insertTranscriptAtCursor, matchesVoiceShortcut, voicePressThreshold, voiceShortcutReleased } from '@/utils/voiceInput'
import type { ComposerReplyReference } from '@/utils/composerReply'
import { copyTextToClipboard } from '@/utils/clipboard'
import { selectElementContents } from '@/utils/messageSelection'

const props = defineProps<{
  modelValue: string
  replyReference?: ComposerReplyReference | null
  selectedModelId: string
  modelSelectOptions: SelectOption[]
  selectedThinkingLevel: string
  thinkingSelectOptions: SelectOption[]
  thinkingStatus?: string
  selectedSubagentModelId: string
  subagentModelSelectOptions: SelectOption[]
  modelOptionsCount: number
  sendDisabled: boolean
  sendBlocked: boolean
  stopDisabled: boolean
  isStreaming: boolean
  backgroundTasks?: BackgroundTaskData[]
  backgroundTaskCount?: number
  stopBackgroundTask: (taskId: string) => Promise<boolean>
  stopBackgroundTasks: () => boolean
  pendingFiles: File[]
  placeholder: string
  sessionId: string
  planMode: boolean
  approvalMode: ApprovalMode
  workingDirectory: string
  workspaceEditable: boolean
  planConfirmationVisible?: boolean
  contextUsage?: ContextUsageData | null
  contextCompacting?: boolean
  slashCommands?: SlashCommand[]
  externalEngine?: boolean
  promptSuggestion?: string
}>()

const emit = defineEmits<{
  'update:modelValue': [value: string]
  clearReplyReference: []
  send: []
  stop: []
  filesChange: [files: File[]]
  removeFile: [index: number]
  modelChange: [modelId: string]
  thinkingChange: [level: string]
  subagentModelChange: [modelId: string]
  planToggle: []
  approvalModeChange: [mode: ApprovalMode]
  planExecute: []
  planCancel: []
  workspaceChange: [path: string]
  compactContext: []
  slashAction: [command: WorkspaceCommand]
  dismissPromptSuggestion: []
  openFile: [path: string]
}>()

const editorRef = ref<HTMLDivElement | null>(null)
const composing = ref(false)
const markdownPreview = ref(false)
const canPreviewMarkdown = computed(() => !props.planConfirmationVisible && hasMarkdownSyntax(props.modelValue))
const markdownPreviewLabel = computed(() => t(markdownPreview.value ? 'composerMarkdownEdit' : 'composerMarkdownPreview'))
const editMenu = ref<{ x: number; y: number; sessionId: string; value: string; start: number; end: number } | null>(null)
const lastEmittedValue = ref(props.modelValue)
const fileInputRef = ref<HTMLInputElement | null>(null)
const { t } = useI18n()
const toast = useToast()
const voiceButtonRef = ref<HTMLButtonElement | null>(null)
let lastEditorSelection: { value: string; start: number; end: number } | undefined
let draftAtVoiceStart: string | undefined
const sendAfterDictation = ref(false)
const voiceInput = proxyRefs(useVoiceInput(() => props.sessionId, insertVoiceTranscript, () => {
  const editor = editorRef.value
  if (!editor) return ''
  const value = serializeComposerNodes(editor)
  const selection = editor.ownerDocument.defaultView?.getSelection() ?? null
  const offset = getSerializedSelectionOffsets(editor, selection)?.start
  return value.slice(0, offset ?? value.length)
}, { project: () => props.workingDirectory, feedback: 'tooltip' }))
watch(() => voiceInput.state, (state) => {
  if (state !== 'recording') return
  draftAtVoiceStart = editorRef.value ? serializeComposerNodes(editorRef.value) : props.modelValue
}, { flush: 'sync' })
const voiceUnavailable = computed(() => voiceInput.state === 'idle' &&
  Boolean(voiceInput.blockedReason || voiceInput.feedback?.level === 'error'))
const voiceButtonLabel = computed(() => t(voiceInput.state === 'recording'
  ? 'voiceFinishRecording'
  : voiceUnavailable.value ? 'voiceUnavailable' : 'voiceStartRecording'))
const isMac = detectMacPlatform()
const shortcutPrefix = isMac ? '⌘' : 'Ctrl+'
const voiceShortcut = computed(() => voiceInput.voiceStatus?.enabled === false || !window.slimebotDesktop?.speech
  ? ''
  : voiceInput.voiceStatus?.options?.shortcut ?? 'mod+shift+d')
const voiceButtonHint = computed(() => {
  if (voiceInput.state !== 'idle') return voiceButtonLabel.value
  const reason = voiceInput.blockedReason || voiceInput.feedback?.key
  if (reason) return t(reason)
  const gesture = voiceInput.voiceStatus?.options?.gesture
  const hint = t(gesture === 'hold' ? 'voiceGestureHold' : gesture === 'toggle' ? 'voiceGestureToggle' : 'voiceRecordingHint')
  return [hint, formatVoiceShortcut(voiceShortcut.value, isMac)].filter(Boolean).join(' · ')
})

function syncEditorEmpty() {
  const editor = editorRef.value
  if (!editor) return
  if (isComposerVisuallyEmpty(editor)) editor.setAttribute('data-empty', 'true')
  else editor.removeAttribute('data-empty')
}

function syncCaret() {
  const editor = editorRef.value
  const selection = editor?.ownerDocument.defaultView?.getSelection() ?? null
  caret.value = editor ? getSerializedCaretOffset(editor, selection) : -1
  caretAfterFileToken.value = !!editor && !!findAdjacentFileToken(editor, selection, 'backward')
}

function emitEditorValue() {
  const editor = editorRef.value
  if (!editor || composing.value) return
  const value = serializeComposerNodes(editor)
  decorateComposerMarkdown(editor, value)
  lastEmittedValue.value = value
  emit('update:modelValue', value)
  syncCaret()
  syncEditorEmpty()
}

function setEditorPlainText(value: string) {
  const editor = editorRef.value
  if (!editor) return
  renderPlainTextToComposer(editor, value)
  lastEmittedValue.value = value
  emit('update:modelValue', value)
  syncEditorEmpty()
}

function insertVoiceTranscript(text: string) {
  editMarkdown(() => insertVoiceTranscriptInEditor(text))
}

function insertVoiceTranscriptInEditor(text: string) {
  const editor = editorRef.value
  if (!editor || props.planConfirmationVisible) return
  const selection = editor.ownerDocument.defaultView?.getSelection() ?? null
  const value = serializeComposerNodes(editor)
  const offsets = getSerializedSelectionOffsets(editor, selection)
    ?? (lastEditorSelection?.value === value ? lastEditorSelection : undefined)
  const end = offsets?.end ?? value.length
  const start = value === draftAtVoiceStart ? offsets?.start ?? end : end
  const result = insertTranscriptAtCursor(value, start, end, text)
  const replacement = result.value.slice(start, result.value.length - (value.length - end))
  editor.focus()
  replaceSerializedRangeWithText(editor, start, end, replacement, result.caret - start)
  emitEditorValue()
}

function onVoiceCancelClick() {
  sendAfterDictation.value = false
  shortcutPress = undefined
  voiceInput.cancel()
  void nextTick(() => voiceButtonRef.value?.focus())
}

const showStopAction = computed(() => props.isStreaming &&
  (props.sendBlocked || (voiceInput.state === 'idle' && props.sendDisabled)))
const primaryActionDisabled = computed(() => showStopAction.value ? props.stopDisabled :
  props.sendBlocked || (voiceInput.state === 'idle' && props.sendDisabled))
const primaryActionLabel = computed(() => {
  if (showStopAction.value) return t('shortcutStopStream')
  return props.isStreaming ? t('steerSend') : t('send')
})
function requestSend() {
  if (props.sendBlocked || composing.value) return
  if (voiceInput.state === 'recording') {
    sendAfterDictation.value = true
    voiceInput.finish()
    return
  }
  if (voiceInput.state === 'transcribing') {
    sendAfterDictation.value = true
    return
  }
  sendDraft()
}
function sendDraft() {
  markdownPreview.value = false
  emit('send')
}

watch(() => voiceInput.completionRevision, () => {
  if (!sendAfterDictation.value) return
  sendAfterDictation.value = false
  void nextTick(() => { if (!props.sendDisabled) sendDraft() })
})
watch(() => voiceInput.failureRevision, () => {
  sendAfterDictation.value = false
})
watch(() => voiceInput.cancellationRevision, () => {
  sendAfterDictation.value = false
})
let shortcutPress: { event: KeyboardEvent; startedAt: number; startedRecording: boolean } | undefined
function onDictationShortcut(event: KeyboardEvent) {
  if (props.planConfirmationVisible || document.querySelector('[role="dialog"]') ||
    voiceInput.blockedReason || event.isComposing ||
    !matchesVoiceShortcut(voiceShortcut.value, event, isMac)) return
  event.preventDefault()
  event.stopPropagation()
  if (event.repeat) return
  const gesture = voiceInput.voiceStatus?.options?.gesture ?? 'both'
  if (gesture === 'toggle') {
    shortcutPress = undefined
    voiceInput.toggle()
    return
  }
  const startedRecording = voiceInput.state === 'idle'
  shortcutPress = { event, startedAt: performance.now(), startedRecording }
  if (startedRecording) voiceInput.toggle()
  else if (voiceInput.state === 'recording') voiceInput.finish()
}
function onDictationShortcutUp(event: KeyboardEvent) {
  const press = shortcutPress
  if (!press || event.isComposing || !voiceShortcutReleased(press.event, event)) return
  event.preventDefault()
  event.stopPropagation()
  shortcutPress = undefined
  if (press.startedRecording && (voiceInput.voiceStatus?.options?.gesture === 'hold' || performance.now() - press.startedAt >= voicePressThreshold)) voiceInput.finish()
}
function onWindowBlur() {
  const press = shortcutPress
  shortcutPress = undefined
  if (press?.startedRecording && (voiceInput.voiceStatus?.options?.gesture === 'hold' ||
    performance.now() - press.startedAt >= voicePressThreshold)) voiceInput.finish()
}
function onPrimaryAction() {
  if (showStopAction.value) {
    emit('stop')
    return
  }
  requestSend()
}
const imagePreviewMap = new Map<File, string>()
const previewUrls = ref<Map<File, string>>(new Map())
const slashMenuId = useId()
const inputFocused = ref(false)
const caret = ref(0)
const caretAfterFileToken = ref(false)
const slashDismissed = ref(false)
const slashIndex = ref(0)
const slashMatches = computed(() => {
  if (!inputFocused.value || composing.value || slashDismissed.value || props.planConfirmationVisible) return []
  const query = slashQuery(props.modelValue, caret.value)
  return query === undefined ? [] : filterSlashCommands(props.slashCommands ?? [], query)
})
const mentionMenuId = useId()
const mentionDismissed = ref(false)
const mentionIndex = ref(0)
const mentionFiles = ref<string[]>([])
const mentionStatus = ref('')
const mention = computed(() => inputFocused.value && !composing.value && !mentionDismissed.value && !caretAfterFileToken.value && !props.planConfirmationVisible
  ? findFileMention(props.modelValue, caret.value)
  : undefined)
const normalizedPromptSuggestion = computed(() => normalizePromptSuggestion(props.promptSuggestion))
const showPromptSuggestion = computed(() => shouldShowPromptSuggestion({
  suggestion: props.promptSuggestion,
  modelValue: props.modelValue,
  isStreaming: props.isStreaming,
  planConfirmationVisible: props.planConfirmationVisible,
  pendingFileCount: props.pendingFiles.length,
  composing: composing.value,
}))

async function acceptPromptSuggestion() {
  const suggestion = normalizedPromptSuggestion.value
  if (!suggestion) return
  setEditorPlainText(suggestion)
  emit('dismissPromptSuggestion')
  await nextTick()
  focusAtEnd()
}

watch([() => mention.value?.query, () => props.sessionId, () => props.workingDirectory], ([query, id, directory], _, onCleanup) => {
  mentionIndex.value = 0
  mentionFiles.value = []
  if (query === undefined) return
  if (!directory) {
    mentionStatus.value = 'fileMentionNoWorkspace'
    return
  }
  mentionStatus.value = 'fileMentionLoading'
  const controller = new AbortController()
  const timer = setTimeout(async () => {
    try {
      const files = await workspaceAPI.searchFiles(id, directory, query, controller.signal)
      if (controller.signal.aborted) return
      mentionFiles.value = files
      mentionStatus.value = 'fileMentionEmpty'
    } catch {
      if (!controller.signal.aborted) mentionStatus.value = 'fileMentionLoadFailed'
    }
  }, 160)
  onCleanup(() => {
    clearTimeout(timer)
    controller.abort()
  })
})

watch(() => props.modelValue, value => {
  slashDismissed.value = false
  mentionDismissed.value = false
  slashIndex.value = 0
  if (!canPreviewMarkdown.value) markdownPreview.value = false
  if (composing.value || value === lastEmittedValue.value) return
  restoreEditorValue(value)
})

function restoreEditorValue(value = props.modelValue) {
  if (composing.value) return
  lastEmittedValue.value = value
  const editor = editorRef.value
  if (!editor) return
  const selection = getSerializedSelectionOffsets(editor, editor.ownerDocument.getSelection())
  renderFileReferencesToComposer(editor, value)
  if (selection) setSerializedSelection(editor, Math.min(selection.start, value.length), Math.min(selection.end, value.length))
  syncEditorEmpty()
  syncCaret()
}

watch(editorRef, editor => {
  if (editor) restoreEditorValue()
}, { flush: 'post' })

async function selectMention(path: string) {
  const activeMention = mention.value
  if (!activeMention) return
  const editor = editorRef.value
  if (!editor) return
  const parts = path.split('/').filter(Boolean)
  const reference: DroppedFileReference = {
    path,
    fullPath: resolveWorkspaceFilePreviewPath(
      props.workingDirectory,
      path,
      window.slimebotDesktop?.platform === 'win32',
    ) || path,
    name: parts[parts.length - 1] || path,
    isDirectory: false,
  }
  editor.focus()
  replaceSerializedRangeWithFileTokens(editor, activeMention.start, activeMention.end, [reference])
  emitEditorValue()
}
watch(slashMatches, matches => {
  if (slashIndex.value >= matches.length) slashIndex.value = 0
})

async function selectSlashCommand(command: SlashCommand) {
  if (command.kind === 'workbench') {
    setEditorPlainText('')
    emit('slashAction', command.slash)
    return
  }
  setEditorPlainText(command.content)
  await nextTick()
  focusAtEnd()
}

function syncImagePreviews(files: File[]) {
  const currentSet = new Set(files)
  let changed = false
  for (const [file, url] of imagePreviewMap.entries()) {
    if (!currentSet.has(file)) {
      URL.revokeObjectURL(url)
      imagePreviewMap.delete(file)
      changed = true
    }
  }
  for (const file of files) {
    if (isImageFile(file) && !imagePreviewMap.has(file)) {
      imagePreviewMap.set(file, URL.createObjectURL(file))
      changed = true
    }
  }
  if (changed) {
    previewUrls.value = new Map(imagePreviewMap)
  }
}

watch(() => props.pendingFiles, (files) => {
  syncImagePreviews(files)
}, { immediate: true, deep: true })

function onEditorInput(event: InputEvent) {
  if (!event.isComposing) emitEditorValue()
}

function onEditorBlur() {
  const editor = editorRef.value
  if (editor) {
    const selection = editor.ownerDocument.defaultView?.getSelection() ?? null
    const offsets = getSerializedSelectionOffsets(editor, selection)
    if (offsets) lastEditorSelection = { ...offsets, value: serializeComposerNodes(editor) }
  }
  inputFocused.value = false
}

function onEditorClick(event: MouseEvent) {
  const path = event.target instanceof Element
    ? event.target.closest<HTMLElement>('.composer-file-token')?.dataset.fileRefPath
    : undefined
  if (path) emit('openFile', path)
  else syncCaret()
}

function onCompositionStart() {
  composing.value = true
  editorRef.value?.removeAttribute('data-empty')
}

function onCompositionEnd() {
  if (!composing.value) return
  composing.value = false
  if (props.modelValue !== lastEmittedValue.value) restoreEditorValue()
  else emitEditorValue()
}

function removeAdjacentFileToken(token: HTMLElement) {
  const editor = editorRef.value
  if (!editor) return
  const document = editor.ownerDocument
  const range = document.createRange()
  range.setStartBefore(token)
  range.collapse(true)
  const trailingSpace = token.nextSibling
  token.remove()
  if (trailingSpace?.nodeType === Node.TEXT_NODE && trailingSpace.textContent === ' ') {
    trailingSpace.parentNode?.removeChild(trailingSpace)
  }
  editor.focus()
  const selection = document.defaultView?.getSelection()
  selection?.removeAllRanges()
  selection?.addRange(range)
  emitEditorValue()
}

function deleteAdjacentFileToken(direction: 'backward' | 'forward'): boolean {
  const editor = editorRef.value
  const selection = editor?.ownerDocument.defaultView?.getSelection() ?? null
  const token = editor ? findAdjacentFileToken(editor, selection, direction) : null
  if (!token) return false
  removeAdjacentFileToken(token)
  return true
}

function onEditorBeforeInput(event: InputEvent) {
  if (composing.value || event.isComposing) return
  const direction = event.inputType === 'deleteContentBackward'
    ? 'backward'
    : event.inputType === 'deleteContentForward' ? 'forward' : undefined
  if (!direction) return
  if (deleteAdjacentFileToken(direction)) {
    event.preventDefault()
    event.stopPropagation()
  }
}

function applyMarkdownKey(event: KeyboardEvent): boolean {
  if (event.altKey) return false
  const modified = event.ctrlKey || event.metaKey
  const key = event.key.toLowerCase()
  const marker = !modified ? undefined : event.shiftKey
    ? ({ x: '~~', c: '\x60\x60\x60' } as Record<string, string>)[key]
    : ({ b: '**', i: '*', e: '\x60' } as Record<string, string>)[key]
  if (modified ? !marker : key !== 'tab') return false
  const editor = editorRef.value
  const selection = editor?.ownerDocument.defaultView?.getSelection() ?? null
  const offsets = editor ? getSerializedSelectionOffsets(editor, selection) : null
  if (!editor || !offsets) return false
  const { start, end } = offsets
  const text = serializeComposerNodes(editor)
  let edit: ComposerMarkdownEdit | undefined
  if (marker) {
    edit = toggleMarkdownWrap(text, start, end, marker)
  } else {
    edit = markdownIndent(text, start, end, event.shiftKey)
  }
  if (!edit) return false
  for (const replacement of [...edit.replacements].reverse()) {
    if (replacement.start === replacement.end && replacement.value === '') continue
    replaceSerializedRangeWithText(editor, replacement.start, replacement.end, replacement.value)
  }
  setSerializedSelection(editor, edit.selection.start, edit.selection.end)
  emitEditorValue()
  return true
}

function onEditorKeydown(e: KeyboardEvent) {
  if (composing.value || e.isComposing || e.keyCode === 229) return
  if (e.target instanceof Element && e.target.closest('.composer-file-token')) return
  const plainKey = !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey
  if (plainKey && mention.value) {
    const count = mentionFiles.value.length
    if (e.key === 'Escape' || (count && ['ArrowUp', 'ArrowDown', 'Enter', 'Tab'].includes(e.key))
      || (e.key === 'Enter' && mentionStatus.value === 'fileMentionLoading')) {
      e.preventDefault()
      e.stopPropagation()
      if (e.key === 'Escape') mentionDismissed.value = true
      else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        const step = e.key === 'ArrowDown' ? 1 : -1
        mentionIndex.value = (mentionIndex.value + step + count) % count
      } else if (count) {
        const path = mentionFiles.value[mentionIndex.value]
        if (path) void selectMention(path)
      }
      return
    }
  }
  const commands = slashMatches.value
  if (commands.length && plainKey) {
    if (['ArrowUp', 'ArrowDown', 'Enter', 'Tab', 'Escape'].includes(e.key)) {
      e.preventDefault()
      e.stopPropagation()
      if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        const step = e.key === 'ArrowDown' ? 1 : -1
        slashIndex.value = (slashIndex.value + step + commands.length) % commands.length
      } else if (e.key === 'Escape') {
        slashDismissed.value = true
      } else {
        const command = commands[slashIndex.value]
        if (command) void selectSlashCommand(command)
      }
      return
    }
  }
  if (showPromptSuggestion.value && plainKey) {
    if (e.key === 'Tab') {
      e.preventDefault()
      e.stopPropagation()
      void acceptPromptSuggestion()
      return
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      emit('dismissPromptSuggestion')
      return
    }
  }
  if (!e.ctrlKey && !e.metaKey && !e.altKey && (e.key === 'Backspace' || e.key === 'Delete')) {
    if (deleteAdjacentFileToken(e.key === 'Backspace' ? 'backward' : 'forward')) {
      e.preventDefault()
      e.stopPropagation()
      return
    }
  }
  if (!mention.value && !commands.length && applyMarkdownKey(e)) {
    e.preventDefault()
    e.stopPropagation()
    return
  }
  if (e.key === 'Enter') {
    e.preventDefault()
    if (e.shiftKey) {
      const editor = editorRef.value
      if (editor) {
        insertTextAtSelection(editor, '\n')
        emitEditorValue()
      }
    } else {
      requestSend()
    }
  }
}

function openFilePicker() {
  fileInputRef.value?.click()
}

function addFiles(incoming: File[]) {
  if (incoming.length === 0) return
  if (props.planConfirmationVisible) return
  if (props.isStreaming) {
    toast.warning(t('uploadBlockedStreaming'))
    return
  }
  const result = mergePendingFiles(props.pendingFiles, incoming)
  if (result.skippedTooLarge.length > 0) {
    toast.warning(t('uploadSkippedTooLarge', { names: result.skippedTooLarge.join(', ') }))
  }
  if (result.addedCount > 0) {
    emit('filesChange', result.files)
  }
}

function onFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  const candidates = extractPickedFiles(
    files,
    file => window.slimebotDesktop?.getPathForFile?.(file) || '',
  )
  const { attachments, references } = classifyDroppedFiles(candidates, {
    workspaceDirectory: props.workingDirectory,
    isWindows: window.slimebotDesktop?.platform === 'win32',
  })
  addFiles(attachments)
  if (references.length > 0) insertReferences(references)
}

function onEditorPaste(event: ClipboardEvent) {
  if (composing.value) return
  const files = extractPastedFiles(event.clipboardData)
  if (files.length > 0) {
    event.preventDefault()
    addFiles(files)
    return
  }
  event.preventDefault()
  const editor = editorRef.value
  const text = event.clipboardData?.getData('text/plain') ?? ''
  if (!editor || !text) return
  insertTextAtSelection(editor, text)
  emitEditorValue()
}

function openEditorContextMenu(event: MouseEvent) {
  const editor = editorRef.value
  if (!editor) return
  event.preventDefault()
  const value = serializeComposerNodes(editor)
  const offsets = getSerializedSelectionOffsets(editor, editor.ownerDocument.getSelection())
    ?? (lastEditorSelection?.value === value ? lastEditorSelection : { start: value.length, end: value.length })
  editMenu.value = { x: event.clientX, y: event.clientY, sessionId: props.sessionId, value, start: offsets.start, end: offsets.end }
}

const editorMenuItems = computed<AppContextMenuItem[]>(() => {
  const menu = editMenu.value
  const editor = editorRef.value
  if (!menu || !editor) return []
  const { start, end, value, sessionId } = menu
  const hasSelection = start !== end
  const replaceSelection = (text: string) => {
    // A pending clipboard permission prompt can outlive the draft it was opened from.
    if (props.sessionId !== sessionId || editorRef.value !== editor || serializeComposerNodes(editor) !== value) return
    editor.focus()
    replaceSerializedRangeWithText(editor, start, end, text, text.length)
    emitEditorValue()
  }
  const copy = async () => {
    const copied = await copyTextToClipboard(value.slice(start, end))
    if (!copied) toast.error(t('messageCopyFailed'))
    return copied
  }
  return [
    {
      id: 'cut', label: t('contextMenuCut'), icon: Scissors, shortcut: shortcutPrefix + 'X', disabled: !hasSelection,
      action: async () => { if (await copy()) replaceSelection('') },
    },
    {
      id: 'copy', label: t('contextMenuCopy'), icon: Copy, shortcut: shortcutPrefix + 'C', disabled: !hasSelection, action: copy,
    },
    {
      id: 'paste', label: t('contextMenuPaste'), icon: ClipboardPaste, shortcut: shortcutPrefix + 'V',
      action: async () => {
        try {
          const text = await navigator.clipboard.readText()
          if (text) replaceSelection(text)
        } catch {
          toast.error(t('contextMenuPasteFailed'))
        }
      },
    },
    {
      id: 'select-all', label: t('contextMenuSelectAll'), icon: TextSelect, shortcut: shortcutPrefix + 'A', disabled: !value,
      action: () => {
        editor.focus()
        selectElementContents(editor)
        syncCaret()
      },
    },
  ]
})

function editMarkdown(action: () => void) {
  if (!markdownPreview.value) {
    action()
    return
  }
  const sessionId = props.sessionId
  markdownPreview.value = false
  void nextTick(() => {
    if (props.sessionId === sessionId && !props.planConfirmationVisible) action()
  })
}

function toggleMarkdownPreview() {
  if (!canPreviewMarkdown.value || composing.value) return
  if (markdownPreview.value) {
    focus()
  } else {
    onEditorBlur()
    editMenu.value = null
    markdownPreview.value = true
  }
}

function focus() {
  editMarkdown(() => {
    const editor = editorRef.value
    if (!editor) return
    editor.focus()
    if (lastEditorSelection?.value === serializeComposerNodes(editor)) {
      setSerializedSelection(editor, lastEditorSelection.start, lastEditorSelection.end)
    }
    syncCaret()
  })
}

function insertReferences(references: DroppedFileReference[]) {
  if (references.length === 0 || props.planConfirmationVisible) return
  if (props.isStreaming) {
    toast.warning(t('uploadBlockedStreaming'))
    return
  }
  editMarkdown(() => {
    const editor = editorRef.value
    if (!editor) return
    editor.focus()
    if (lastEditorSelection?.value === serializeComposerNodes(editor)) {
      setSerializedSelection(editor, lastEditorSelection.start, lastEditorSelection.end)
    }
    insertFileTokensAtSelection(editor, references)
    emitEditorValue()
  })
}

function focusAtEnd() {
  editMarkdown(() => {
    const editor = editorRef.value
    if (!editor) return
    editor.focus()
    placeComposerCaretAtEnd(editor)
    syncCaret()
  })
}


function getFileExt(name: string) {
  const parts = name.split('.')
  if (parts.length <= 1) return ''
  return parts[parts.length - 1]?.toUpperCase() || ''
}

const menuOpen = ref(false)
defineExpose({ focus, focusInput: focus, focusAtEnd, restoreEditorValue, addFiles, insertReferences, menuOpen, voiceShortcut })
const menuTriggerRef = ref<HTMLButtonElement | null>(null)
const modelMenuId = useId()
const currentModel = computed(() => props.modelSelectOptions.find(option => option.value === props.selectedModelId))
const currentModelLabel = computed(() => currentModel.value?.label || props.selectedModelId)
const selectedThinkingLabel = computed(() => props.thinkingSelectOptions.find(option => option.value === props.selectedThinkingLevel)?.label)
const currentThinkingLabel = computed(() => props.externalEngine
  ? t('thinkingUnsupported')
  : props.thinkingStatus || selectedThinkingLabel.value || t('thinkingUnsupported'))
const triggerLabels = computed(() => composerModelTriggerLabels({
  modelLabel: currentModelLabel.value,
  fallbackLabel: t('model'),
  selectedThinkingLevel: props.selectedThinkingLevel,
  selectedThinkingLabel: selectedThinkingLabel.value,
  thinkingStatus: props.thinkingStatus,
  unsupportedThinkingLabel: t('thinkingUnsupported'),
  externalEngine: props.externalEngine,
}))
const modelTriggerTitle = computed(() => [triggerLabels.value.model, triggerLabels.value.thinking].filter(Boolean).join(' · '))

watch([() => props.sessionId, () => props.workingDirectory, () => props.planConfirmationVisible], () => {
  markdownPreview.value = false
  if (composing.value) {
    composing.value = false
    void nextTick(() => restoreEditorValue())
  }
  menuOpen.value = false
  editMenu.value = null
  lastEditorSelection = undefined
  sendAfterDictation.value = false
  shortcutPress = undefined
  voiceInput.cancel()
}, { flush: 'sync' })

onMounted(() => {
  restoreEditorValue()
  window.addEventListener('keydown', onDictationShortcut)
  window.addEventListener('keyup', onDictationShortcutUp)
  window.addEventListener('blur', onWindowBlur)
})

onUnmounted(() => {
  window.removeEventListener('keydown', onDictationShortcut)
  window.removeEventListener('keyup', onDictationShortcutUp)
  window.removeEventListener('blur', onWindowBlur)
  for (const url of imagePreviewMap.values()) {
    URL.revokeObjectURL(url)
  }
  imagePreviewMap.clear()
})
</script>

<template>
  <WorkspacePicker v-if="workspaceEditable" :path="workingDirectory" :editable="workspaceEditable" @select="emit('workspaceChange', $event)" />
  <BackgroundTasksBar
    v-else-if="backgroundTasks && backgroundTasks.length > 0"
    :tasks="backgroundTasks"
    :stop-task="stopBackgroundTask"
    :stop-all="stopBackgroundTasks"
  />
  <div v-if="replyReference" class="composer-reply-reference mb-1.5 flex min-w-0 items-center gap-2 rounded-xl px-3 py-1.5 text-xs">
    <component :is="replyReference.kind === 'reply' ? CornerUpLeft : Quote" :size="15" class="shrink-0" aria-hidden="true" />
    <strong class="shrink-0">{{ t(replyReference.kind === 'reply' ? 'composerReplyingTo' : 'composerQuoting') }}</strong>
    <span class="min-w-0 flex-1 truncate sb-text-muted">{{ replyReference.preview }}</span>
    <button type="button" class="composer-reply-dismiss grid h-6 w-6 shrink-0 place-items-center rounded-md"
      :aria-label="t('composerClearReply')" v-tooltip="t('composerClearReply')" @click="emit('clearReplyReference')">
      <X :size="14" aria-hidden="true" />
    </button>
  </div>
  <AppContextMenu v-if="editMenu" :position="editMenu" :items="editorMenuItems"
    :label="t('composerEditActions')" @close="editMenu = null" />
  <div class="input-container glass-card focus-ring rounded-xl">
    <FileMentionMenu
      v-if="mention" :id="mentionMenuId" :files="mentionFiles" :active="mentionIndex" :status="t(mentionStatus)"
      @highlight="mentionIndex = $event" @select="selectMention"
    />
    <SlashCommandMenu
      v-else-if="slashMatches.length" :id="slashMenuId" :commands="slashMatches" :active="slashIndex"
      @highlight="slashIndex = $event" @select="selectSlashCommand"
    />
    <div v-if="planConfirmationVisible" class="plan-confirm-inline" data-plan-confirmation="true">
      <div class="plan-confirm-copy">{{ t('planConfirmPrompt') }}</div>
      <div class="plan-confirm-actions">
        <button
          type="button"
          class="plan-confirm-btn plan-confirm-btn--cancel"
          @click="emit('planCancel')"
        >
          {{ t('planConfirmCancel') }}
        </button>
        <button
          type="button"
          class="plan-confirm-btn plan-confirm-btn--execute"
          @click="emit('planExecute')"
        >
          {{ t('planConfirmExecute') }}
        </button>
      </div>
    </div>
    <template v-else>
    <div v-if="pendingFiles.length > 0" class="px-3 pt-3 pb-1 flex flex-wrap gap-2">
      <div
        v-for="(file, idx) in pendingFiles"
        :key="`${file.name}-${idx}`"
        class="chat-upload-chip group/tip inline-flex min-w-0 items-center gap-2 rounded-lg px-2 py-1 max-w-[260px]"
      >
        <img
          v-if="previewUrls.get(file)"
          :src="previewUrls.get(file)"
          :alt="file.name"
          class="chat-upload-thumb"
        />
        <TruncationTooltip inherit-group :text="file.name" wrapper-class="min-w-0 flex-1" content-class="text-xs" />
        <span class="text-[10px] opacity-70">{{ getFileExt(file.name) }} {{ formatSize(file.size) }}</span>
        <button type="button" class="opacity-80 hover:opacity-100 cursor-pointer" @click="emit('removeFile', idx)">
          <MdiIcon :path="mdiClose" :size="12" />
        </button>
      </div>
    </div>
    <input
      ref="fileInputRef"
      type="file"
      class="hidden"
      multiple
      @change="onFileChange"
    >
    <div class="composer-textarea-wrap relative">
      <div
        v-show="!markdownPreview"
        ref="editorRef"
        data-chat-composer-input="true"
        role="textbox"
        aria-multiline="true"
        contenteditable="true"
        class="composer-rich-input textarea-primary block w-full border-0 outline-none bg-transparent px-4 pt-3.5 pb-1 text-sm leading-relaxed"
        :data-placeholder="showPromptSuggestion ? '' : (isStreaming ? t('steerPlaceholder') : placeholder)"
        @keydown="onEditorKeydown"
        @beforeinput="onEditorBeforeInput"
        @input="onEditorInput"
        @focus="inputFocused = true; mentionDismissed = false; syncCaret()"
        @blur="onEditorBlur"
        @compositionstart="onCompositionStart"
        @compositionend="onCompositionEnd"
        @keyup="syncCaret"
        @click="onEditorClick"
        @mouseup="syncCaret"
        :aria-controls="mentionFiles.length ? mentionMenuId : slashMatches.length ? slashMenuId : undefined"
        :aria-activedescendant="mentionFiles.length ? `${mentionMenuId}-${mentionIndex}` : slashMatches.length ? `${slashMenuId}-${slashIndex}` : undefined"
        @paste="onEditorPaste"
        @contextmenu="openEditorContextMenu"
      />
      <div v-if="markdownPreview" class="composer-markdown-preview scroll-area px-4 pt-3.5 pb-1 text-sm">
        <UserMarkdown :content="modelValue" :session-id="sessionId" />
      </div>
      <Transition name="prompt-suggestion-fade">
        <div
          v-if="showPromptSuggestion"
          class="prompt-suggestion-overlay"
          data-prompt-suggestion="true"
        >
          <span class="prompt-suggestion-text">{{ normalizedPromptSuggestion }}</span>
          <button
            type="button"
            tabindex="-1"
            class="prompt-suggestion-tab-pill"
            v-tooltip="t('promptSuggestionAcceptHint')"
            @mousedown.prevent="acceptPromptSuggestion"
          >
            <span class="prompt-suggestion-tab-glyph" aria-hidden="true">⇥</span>
            <span>Tab</span>
          </button>
        </div>
      </Transition>
    </div>
    <div class="relative flex items-center justify-between gap-2 px-3 pt-0.5 pb-2 z-10">
      <div class="flex min-w-0 items-center gap-1.5">
        <button
          type="button"
          class="w-8 h-8 flex items-center justify-center rounded-xl transition-all duration-150 cursor-pointer flex-shrink-0 attach-btn"
          :disabled="isStreaming"
          :aria-label="t('uploadAttachLabel')"
          v-tooltip="`${t('uploadAttachLabel')}\n${t('uploadDropHint')}`"
          @click="openFilePicker"
        >
          <MdiIcon :path="mdiPaperclip" :size="15" />
        </button>
        <button
          v-if="canPreviewMarkdown"
          type="button"
          class="w-8 h-8 flex items-center justify-center rounded-xl transition-all duration-150 cursor-pointer flex-shrink-0 attach-btn"
          :aria-label="markdownPreviewLabel"
          :aria-pressed="markdownPreview"
          v-tooltip="markdownPreviewLabel"
          @click="toggleMarkdownPreview"
        >
          <Pencil v-if="markdownPreview" :size="15" aria-hidden="true" />
          <Eye v-else :size="15" aria-hidden="true" />
        </button>
        <button
          v-if="planMode"
          type="button"
          class="composer-plan-chip min-w-0 group/plan-chip"
          @click="emit('planToggle')"
        >
          <span class="composer-plan-chip-label truncate">{{ t('planModeLabel') }}</span>
          <MdiIcon :path="mdiClose" :size="12" class="composer-plan-chip-icon" />
        </button>
      </div>
      <div class="flex min-w-0 items-center gap-2">
        <ContextUsagePopover
          v-if="contextUsage"
          :usage="contextUsage"
          :model-label="currentModelLabel"
          :compacting="contextCompacting"
          :disabled="isStreaming"
          @compact="emit('compactContext')"
        />
        <button
          ref="menuTriggerRef"
          type="button"
          class="composer-model-trigger flex min-w-0 items-center rounded-lg transition-colors duration-150 cursor-pointer"
          :aria-label="modelTriggerTitle"
          :aria-expanded="menuOpen"
          :aria-controls="menuOpen ? modelMenuId : undefined"
          aria-haspopup="dialog"
          v-tooltip.truncate="modelTriggerTitle"
          @click="menuOpen = !menuOpen"
        >
          <ProviderIcon v-if="currentModel?.icon || currentModel?.providerProtocol" :icon="currentModel.icon" :protocol="currentModel.providerProtocol" :size="15" />
          <span class="min-w-0 max-w-[150px] truncate">{{ triggerLabels.model }}</span>
          <span v-if="triggerLabels.thinking" class="composer-model-thinking min-w-0 truncate">{{ triggerLabels.thinking }}</span>
        </button>
        <div class="composer-voice-controls flex h-8 shrink-0 items-center"
          :class="{ 'composer-voice-pill': voiceInput.state !== 'idle' }">
          <button
            v-if="voiceInput.state !== 'idle'"
            type="button"
            class="composer-voice-cancel flex size-6 items-center justify-center rounded-full cursor-pointer"
            v-tooltip="t('voiceCancelRecording')"
            :aria-label="t('voiceCancelRecording')"
            @pointerdown.prevent
            @click="onVoiceCancelClick"
          >
            <MdiIcon :path="mdiClose" :size="13" />
          </button>
          <template v-if="voiceInput.state === 'recording'">
            <span class="composer-voice-dot" aria-hidden="true" />
            <span v-if="voiceInput.interimTranscript" class="composer-voice-preview" role="status">
              {{ voiceInput.interimTranscript }}
            </span>
            <span class="composer-voice-timer tabular-nums" role="timer">{{ formatRecordingDuration(voiceInput.elapsedSeconds) }}</span>
            <span class="composer-voice-wave" aria-hidden="true">
              <span v-for="(level, index) in voiceInput.audioLevels" :key="index" :style="{ transform: `scaleY(${0.18 + level * 0.82})` }" />
            </span>
          </template>
          <button
            v-if="voiceInput.state !== 'transcribing'"
            ref="voiceButtonRef"
            type="button"
            class="composer-voice-trigger flex items-center justify-center"
            :class="{
              'attach-btn': voiceInput.state === 'idle',
              'composer-voice-trigger--unavailable': voiceUnavailable,
              'composer-voice-trigger--confirm btn-primary': voiceInput.state === 'recording',
            }"
            v-tooltip="voiceButtonHint"
            :aria-label="voiceButtonLabel"
            :aria-disabled="voiceInput.blockedReason ? true : undefined"
            @pointerdown="!voiceInput.blockedReason && voiceInput.onPointerDown($event)"
            @pointerup="voiceInput.onPointerUp"
            @pointercancel="voiceInput.onPointerCancel"
            @lostpointercapture="voiceInput.onPointerCancel"
            @contextmenu.prevent
            @click="!voiceInput.blockedReason && voiceInput.onClick($event)"
          >
            <MdiIcon :path="voiceInput.state === 'recording' ? mdiCheck : voiceUnavailable ? mdiMicrophoneOff : mdiMicrophoneOutline" :size="17" />
          </button>
          <template v-else>
            <span class="composer-voice-transcribing" role="status">
              <LoadingSpinner size-class="w-3 h-3" aria-hidden="true" />
              <span class="truncate">{{ t('voiceTranscribing') }}</span>
            </span>
            <button v-if="voiceInput.canSkipPostProcessing" type="button" class="composer-voice-skip"
              v-tooltip="t('voiceSkipCleanup')" @pointerdown.prevent @click="voiceInput.skipPostProcessing">
              {{ t('voiceSkipCleanup') }}
            </button>
          </template>
        </div>
        <button
          type="button"
          v-tooltip="showStopAction || isStreaming ? primaryActionLabel : undefined"
          :aria-label="primaryActionLabel"
          class="composer-primary-action flex size-8 shrink-0 items-center justify-center rounded-full cursor-pointer"
          :class="showStopAction ? 'stop-btn' : 'send-btn'"
          :disabled="primaryActionDisabled"
          @click="onPrimaryAction"
        >
          <span v-if="showStopAction" class="composer-stop-icon" aria-hidden="true" />
          <ArrowUp v-else class="composer-send-icon" :size="16" :stroke-width="2.2" aria-hidden="true" />
        </button>
      </div>
    </div>
    <ComposerModelMenu
      :id="modelMenuId"
      :open="menuOpen"
      :trigger="menuTriggerRef"
      :model-select-options="modelSelectOptions"
      :selected-model-id="selectedModelId"
      :current-model-label="currentModelLabel"
      :thinking-select-options="thinkingSelectOptions"
      :selected-thinking-level="selectedThinkingLevel"
      :current-thinking-label="currentThinkingLabel"
      :subagent-model-select-options="subagentModelSelectOptions"
      :selected-subagent-model-id="selectedSubagentModelId"
      :external-engine="externalEngine"
      :plan-mode="planMode"
      :approval-mode="approvalMode"
      @close="menuOpen = false"
      @model-change="emit('modelChange', $event)"
      @thinking-change="emit('thinkingChange', $event)"
      @subagent-model-change="emit('subagentModelChange', $event)"
      @plan-toggle="emit('planToggle')"
      @approval-mode-change="emit('approvalModeChange', $event)"
    />
    </template>
  </div>
</template>

<style scoped>
.chat-upload-thumb {
  width: 28px;
  height: 28px;
  border-radius: 6px;
  object-fit: cover;
  flex-shrink: 0;
  border: 1px solid rgba(148, 163, 184, 0.25);
}

.plan-confirm-inline {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 88px;
  padding: 16px;
}

.plan-confirm-copy {
  min-width: 0;
  color: var(--text-primary);
  font-size: 14px;
  font-weight: 650;
  line-height: 1.4;
}

.plan-confirm-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.plan-confirm-btn {
  min-height: 36px;
  border-radius: 10px;
  padding: 8px 16px;
  border: 1px solid transparent;
  font-size: 14px;
  font-weight: 650;
  cursor: pointer;
  transition: background-color 160ms ease, border-color 160ms ease, box-shadow 160ms ease;
}

.plan-confirm-btn:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.plan-confirm-btn--cancel {
  color: var(--text-primary);
  border-color: var(--tool-section-border);
  background: var(--tool-section-bg);
}

.plan-confirm-btn--cancel:hover {
  border-color: var(--tool-error-border);
  background: var(--tool-error-bg);
}

.plan-confirm-btn--execute {
  color: var(--tool-success-text);
  border-color: var(--tool-success-border);
  background: var(--tool-success-bg);
}

.plan-confirm-btn--execute:hover {
  background: var(--tool-success-bg-hover);
}

@media (max-width: 640px) {
  .plan-confirm-inline {
    align-items: stretch;
    flex-direction: column;
  }

  .plan-confirm-actions {
    justify-content: flex-end;
  }
}

.composer-model-trigger {
  min-height: 30px;
  gap: 6px;
  padding: 2px 7px;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
}

.composer-model-trigger:hover,
.composer-model-trigger[aria-expanded='true'] {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.composer-model-trigger:focus-visible {
  outline: 1px solid var(--sb-brand);
  outline-offset: -1px;
}

.composer-model-thinking {
  max-width: min(76px, 18vw);
  color: var(--text-muted);
  font-size: 11px;
  font-weight: 400;
}

.composer-voice-trigger {
  touch-action: none;
  user-select: none;
  width: 32px;
  height: 32px;
  border-radius: 12px;
  color: var(--text-secondary);
  cursor: pointer;
}

.composer-voice-trigger--unavailable {
  color: var(--color-danger);
}

.composer-voice-trigger[aria-disabled="true"] {
  cursor: not-allowed;
}

.composer-voice-pill {
  gap: 6px;
  padding: 2px 3px;
  border: 1px solid var(--input-border);
  border-radius: 999px;
  background: var(--bg-subtle);
  color: var(--text-secondary);
}

.composer-voice-trigger--confirm {
  width: 26px;
  height: 26px;
  border-radius: 50%;
  color: white;
}

.composer-voice-cancel:hover,
.composer-voice-skip:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.composer-voice-controls button:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
}

.composer-voice-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--color-danger);
}

.composer-voice-wave {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: clamp(50px, 12vw, 98px);
  height: 16px;
}

.composer-voice-wave span {
  width: 1.5px;
  height: 100%;
  border-radius: 2px;
  background: currentColor;
  opacity: .7;
}

.composer-voice-preview {
  max-width: min(22vw, 180px);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-secondary);
  font-size: 12px;
}

.composer-voice-timer {
  min-width: 25px;
  font-size: 11px;
  text-align: center;
}

.composer-voice-transcribing {
  display: flex;
  align-items: center;
  gap: 6px;
  max-width: 112px;
  padding-inline-end: 6px;
  font-size: 12px;
  white-space: nowrap;
}

.composer-voice-skip {
  max-width: 92px;
  overflow: hidden;
  text-overflow: ellipsis;
  border-radius: 999px;
  padding: 3px 7px;
  font-size: 11px;
  white-space: nowrap;
}

.composer-reply-reference {
  border: 1px solid var(--input-border);
  background: var(--bg-elevated);
  color: var(--text-secondary);
}

.composer-reply-dismiss {
  color: var(--text-muted);
  cursor: pointer;
}

.composer-reply-dismiss:is(:hover, :focus-visible) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.input-container.glass-card {
  background: var(--glass-composer);
  backdrop-filter: blur(20px) saturate(125%);
  box-shadow: var(--glass-rim), 0 4px 14px rgb(0 0 0 / 6%);
}

.composer-textarea-wrap {
  position: relative;
}

.composer-rich-input, .composer-markdown-preview {
  min-height: 76px;
  max-height: 220px;
  overflow: auto;
  overflow-wrap: break-word;
}

.composer-rich-input {
  white-space: pre-wrap;
  cursor: text;
}

.composer-rich-input :deep(.composer-md-heading),
.composer-rich-input :deep(.composer-md-bold) { font-weight: 650; }
.composer-rich-input :deep(.composer-md-h1) { font-size: 1.25em; }
.composer-rich-input :deep(.composer-md-h2) { font-size: 1.15em; }
.composer-rich-input :deep(.composer-md-h3) { font-size: 1.07em; }
.composer-rich-input :deep(.composer-md-italic) { font-style: italic; }
.composer-rich-input :deep(.composer-md-strike) { text-decoration: line-through; }
.composer-rich-input :deep(.composer-md-code),
.composer-rich-input :deep(.composer-md-codeblock) {
  font-family: 'JetBrains Mono Variable', ui-monospace, monospace;
  background: var(--primary-alpha-06);
  border-radius: 3px;
}
.composer-rich-input :deep(.composer-md-quote) { color: var(--text-secondary); }
.composer-rich-input :deep(.composer-md-quote-marker) { box-shadow: -2px 0 var(--primary-alpha-40); }
.composer-rich-input :deep(.composer-md-list-marker),
.composer-rich-input :deep(.composer-md-link) { color: var(--color-primary); }
.composer-rich-input :deep(.composer-md-link) { text-decoration: underline; }
.composer-rich-input :deep(.composer-md-syntax) { color: var(--text-muted); }

.composer-rich-input[data-empty='true']::before {
  content: attr(data-placeholder);
  position: absolute;
  top: 0.875rem;
  right: 1rem;
  left: 1rem;
  color: var(--text-muted);
  pointer-events: none;
  white-space: pre-wrap;
  opacity: 0.72;
}

.composer-rich-input :deep(.composer-file-token) {
  display: inline-flex;
  align-items: baseline;
  gap: 3px;
  max-width: 100%;
  margin: 0 1px;
  padding: 0 2px;
  border-radius: 4px;
  vertical-align: baseline;
  user-select: none;
  cursor: pointer;
  transition: background-color 140ms ease;
}

.composer-rich-input :deep(.composer-file-token:hover) {
  background: var(--primary-alpha-06);
}

.composer-rich-input :deep(.composer-file-token:focus-visible) {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.composer-rich-input :deep(.composer-file-token-icon) {
  width: 13px;
  height: 13px;
  flex: 0 0 13px;
  align-self: center;
  color: var(--text-secondary);
}

.composer-rich-input :deep(.composer-file-token-link) {
  display: inline-flex;
  align-items: baseline;
  min-width: 0;
  color: var(--sb-brand);
  text-decoration: underline;
  text-decoration-thickness: 1px;
  text-underline-offset: 2px;
}

.composer-rich-input :deep(.composer-file-token-name) {
  max-width: min(260px, 55vw);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.composer-rich-input :deep(.composer-file-token-size) {
  margin-left: 4px;
  flex-shrink: 0;
  font-size: 0.85em;
  opacity: 0.82;
}

.prompt-suggestion-overlay {
  position: absolute;
  inset: 0;
  padding: 0.875rem 1rem 0.25rem;
  font-size: 0.875rem;
  line-height: 1.625;
  color: var(--text-muted);
  pointer-events: none;
  overflow: hidden;
  white-space: pre-wrap;
  word-break: break-word;
  user-select: none;
}

.prompt-suggestion-text {
  opacity: 0.82;
}

.prompt-suggestion-tab-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-left: 8px;
  padding: 1px 7px;
  border-radius: 6px;
  border: 1px solid var(--border-default);
  background: var(--bg-subtle);
  color: var(--text-secondary);
  font-family: var(--font-sans);
  font-size: 11.5px;
  font-weight: 500;
  line-height: 1.45;
  vertical-align: 1px;
  pointer-events: auto;
  cursor: pointer;
  transition: background 140ms ease, border-color 140ms ease, color 140ms ease;
}

.prompt-suggestion-tab-pill:hover {
  background: var(--bg-hover);
  border-color: var(--border-strong);
  color: var(--text-primary);
}

.prompt-suggestion-tab-glyph {
  font-size: 11px;
  line-height: 1;
  opacity: 0.85;
}

.prompt-suggestion-fade-enter-active,
.prompt-suggestion-fade-leave-active {
  transition: opacity 160ms ease;
}

.prompt-suggestion-fade-enter-from,
.prompt-suggestion-fade-leave-to {
  opacity: 0;
}

@media (prefers-reduced-motion: reduce) {
  .prompt-suggestion-fade-enter-active,
  .prompt-suggestion-fade-leave-active {
    transition: none;
  }
}

.composer-option-dot {
  width: 6px;
  height: 6px;
  flex-shrink: 0;
  border-radius: 50%;
  background: var(--sb-brand);
}

.context-usage-tip-wrap {
  --context-usage-size: 14px;
  --context-usage-core-size: 10px;
}

.context-usage-indicator {
  --context-usage-color: #22c55e;
  --context-usage-bg: color-mix(in srgb, var(--context-usage-color) 18%, transparent);
  width: var(--context-usage-size);
  height: var(--context-usage-size);
  flex: 0 0 var(--context-usage-size);
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background:
    conic-gradient(var(--context-usage-color) var(--context-usage-deg, 0deg), rgba(148, 163, 184, 0.28) 0),
    var(--context-usage-bg);
  box-shadow: inset 0 0 0 1px rgba(148, 163, 184, 0.22);
}

.context-usage-indicator--warning {
  --context-usage-color: #f59e0b;
}

.context-usage-indicator--danger {
  --context-usage-color: #ef4444;
}

.context-usage-core {
  width: var(--context-usage-core-size);
  height: var(--context-usage-core-size);
  border-radius: 999px;
  background: var(--input-bg);
  box-shadow: inset 0 0 0 1px rgba(148, 163, 184, 0.16);
}

.composer-plan-chip {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 24px;
  padding: 0 8px;
  border-radius: 6px;
  border: 1px solid rgba(251, 191, 36, 0.22);
  background: linear-gradient(90deg, rgba(251, 191, 36, 0.1), rgba(251, 191, 36, 0.04));
  cursor: pointer;
  transition: background 150ms ease, border-color 150ms ease;
}

.composer-plan-chip-label {
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
  color: #d97706;
  transition: opacity 120ms ease;
}

.composer-plan-chip-icon {
  color: #d97706;
  position: absolute;
  opacity: 0;
  transition: opacity 120ms ease;
}

.composer-plan-chip:hover {
  background: rgba(251, 191, 36, 0.22);
  border-color: rgba(245, 158, 11, 0.4);
}

.composer-plan-chip:hover .composer-plan-chip-label {
  opacity: 0;
}

.composer-plan-chip:hover .composer-plan-chip-icon {
  opacity: 1;
}

:root:not(.dark) .composer-plan-chip {
  border-color: rgba(251, 191, 36, 0.28);
}

.dark .composer-plan-chip {
  border-color: rgba(253, 224, 71, 0.24);
  background: linear-gradient(90deg, rgba(253, 224, 71, 0.14), rgba(253, 224, 71, 0.06));
}

.dark .composer-plan-chip:hover {
  background: rgba(253, 224, 71, 0.26);
  border-color: rgba(253, 224, 71, 0.4);
}

.dark .composer-plan-chip-label,
.dark .composer-plan-chip-icon {
  color: #fcd34d;
}

</style>
