<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, proxyRefs, ref, useId, watch } from 'vue'
import { EditorContent, useEditor } from '@tiptap/vue-3'
import StarterKit from '@tiptap/starter-kit'
import { mdiCheck, mdiClose, mdiMicrophoneOff, mdiMicrophoneOutline, mdiPaperclip } from '@mdi/js'
import { useI18n } from 'vue-i18n'
import { ArrowUp, Copy, CornerUpLeft, CornerUpRight, ClipboardPaste, Quote, Scissors, TextSelect, X } from 'lucide-vue-next'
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
  extractDroppedFiles,
  extractPickedFiles,
  type DroppedFileCandidate,
  type DroppedFileReference,
} from '@/utils/droppedFiles'
import {
  FileMention,
  getTiptapCaretContext,
  insertFileMentionsInEditor,
  markdownToTiptapDoc,
  replaceBeforeCaretWithFileMention,
  tiptapDocToMarkdown,
} from '@/utils/composerTiptap'
import { useToast } from '@/composables/useToast'
import { closeImageLightbox, imageLightboxState, openImageLightbox } from '@/composables/useImageLightbox'
import type { BackgroundTaskData, ContextUsageData } from '@/api/chatSocket'
import type { TurnMetrics } from '../../../../shared/chat-protocol/events.js'
import type { ApprovalMode } from '@/types/settings'
import WorkspacePicker from '@/components/chat/WorkspacePicker.vue'
import BackgroundTasksBar from '@/components/chat/BackgroundTasksBar.vue'
import ContextUsagePopover from '@/components/chat/ContextUsagePopover.vue'
import ComposerModelMenu from '@/components/chat/ComposerModelMenu.vue'
import SlashCommandMenu from '@/components/chat/SlashCommandMenu.vue'
import FileMentionMenu from '@/components/chat/FileMentionMenu.vue'
import { workspaceAPI } from '@/api/workspace'
import { findFileMention } from '../../../../shared/chat-protocol/fileMentions.js'
import { resolveWorkspaceFilePreviewPath } from '@/utils/workspaceInspector'
import { filterSlashCommands, slashQuery, type SlashCommand, type WorkspaceCommand } from '@/utils/slashCommands'
import { composerModelTriggerLabels } from '@/utils/composerModelMenu'
import { normalizePromptSuggestion, shouldShowPromptSuggestion } from '@/utils/promptSuggestion'
import { useVoiceInput } from '@/composables/chat/useVoiceInput'
import { detectMacPlatform, formatActionShortcut, formatTooltipWithShortcut } from '@/utils/shortcuts'
import { useShortcutSettings } from '@/composables/useShortcutSettings'
import { formatRecordingDuration, formatVoiceShortcut, insertTranscriptAtCursor, matchesVoiceShortcut, voicePressThreshold, voiceShortcutReleased } from '@/utils/voiceInput'
import type { ComposerReplyReference } from '@/utils/composerReply'
import { copyTextToClipboard } from '@/utils/clipboard'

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
  waitingInteraction?: boolean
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
  turnMetrics?: TurnMetrics | null
  contextCompacting?: boolean
  slashCommands?: SlashCommand[]
  externalEngine?: boolean
  promptSuggestion?: string
  promptHistory?: string[]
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

const composing = ref(false)
const editMenu = ref<{ x: number; y: number; sessionId: string; value: string; from: number; to: number; selectedText: string } | null>(null)
const lastEmittedValue = ref(props.modelValue)
const fileInputRef = ref<HTMLInputElement | null>(null)
const { t } = useI18n()
const toast = useToast()
const voiceButtonRef = ref<HTMLButtonElement | null>(null)
let lastEditorSelection: { value: string; from: number; to: number } | undefined
let draftAtVoiceStart: string | undefined
const sendAfterDictation = ref(false)

const caretText = ref('')
const caretOffset = ref(-1)
const caretIsFirstBlock = ref(true)
const caretInCodeBlock = ref(false)

const canMountTiptap = typeof document !== 'undefined' && typeof document.createRange === 'function'

const editor = canMountTiptap ? useEditor({
  extensions: [
    StarterKit.configure({
      heading: { levels: [1, 2, 3] },
    }),
    FileMention,
  ],
  content: markdownToTiptapDoc(props.modelValue),
  editorProps: {
    attributes: {
      'data-chat-composer-input': 'true',
      role: 'textbox',
      'aria-multiline': 'true',
      class: 'composer-rich-input textarea-primary block w-full border-0 outline-none bg-transparent px-4 pt-3.5 pb-1 text-sm leading-relaxed',
    },
    handleKeyDown: (_view, event) => onEditorKeydown(event),
    handlePaste: (_view, event) => onEditorPaste(event),
    handleClick: (_view, _pos, event) => {
      onEditorClick(event)
      return false
    },
    handleDOMEvents: {
      compositionstart: () => {
        composing.value = true
        syncEditorEmpty()
        return false
      },
      compositionend: () => {
        if (!composing.value) return false
        composing.value = false
        emitEditorValue()
        return false
      },
      contextmenu: (_view, event) => {
        openEditorContextMenu(event)
        return true
      },
    },
  },
  onUpdate: () => {
    if (!composing.value) emitEditorValue()
  },
  onSelectionUpdate: () => {
    syncCaret()
  },
  onFocus: () => {
    inputFocused.value = true
    mentionDismissed.value = false
    syncCaret()
  },
  onBlur: () => {
    onEditorBlur()
  },
}) : ref(undefined)

function currentEditorMarkdown(): string {
  const ed = editor.value
  return ed ? tiptapDocToMarkdown(ed.state.doc) : props.modelValue
}

const voiceInput = proxyRefs(useVoiceInput(() => props.sessionId, insertVoiceTranscript, () => {
  const ed = editor.value
  if (!ed) return ''
  const { from } = ed.state.selection
  return ed.state.doc.textBetween(0, from, '\n')
}, { project: () => props.workingDirectory, feedback: 'tooltip' }))
watch(() => voiceInput.state, (state) => {
  if (state !== 'recording') return
  draftAtVoiceStart = currentEditorMarkdown()
}, { flush: 'sync' })
const voiceUnavailable = computed(() => voiceInput.state === 'idle' &&
  Boolean(voiceInput.blockedReason || voiceInput.feedback?.level === 'error'))
const voiceButtonLabel = computed(() => t(voiceInput.state === 'recording'
  ? 'voiceFinishRecording'
  : voiceUnavailable.value ? 'voiceUnavailable' : 'voiceStartRecording'))
const isMac = detectMacPlatform()
const isDesktop = typeof window !== 'undefined' && Boolean(window.slimebotDesktop)
const { shortcutOverrides } = useShortcutSettings()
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
  const ed = editor.value
  const dom = ed?.view?.dom
  if (!ed || !dom) return
  const empty = !composing.value && tiptapDocToMarkdown(ed.state.doc) === '' && ed.isEmpty
  if (empty) dom.setAttribute('data-empty', 'true')
  else dom.removeAttribute('data-empty')
  const placeholderText = showPromptSuggestion.value ? '' : (props.isStreaming ? t('steerPlaceholder') : props.placeholder)
  dom.setAttribute('data-placeholder', placeholderText)
}

function syncCaret() {
  const ed = editor.value
  if (!ed) {
    caretText.value = ''
    caretOffset.value = -1
    caretIsFirstBlock.value = false
    caretInCodeBlock.value = false
    return
  }
  const ctx = getTiptapCaretContext(ed)
  caretText.value = ctx.text
  caretOffset.value = ctx.caret
  caretIsFirstBlock.value = ctx.isFirstBlock
  caretInCodeBlock.value = ctx.inCodeBlock
}

function emitEditorValue() {
  const ed = editor.value
  if (!ed || composing.value) return
  const value = tiptapDocToMarkdown(ed.state.doc)
  lastEmittedValue.value = value
  emit('update:modelValue', value)
  syncCaret()
  syncEditorEmpty()
}

function setEditorPlainText(value: string) {
  const ed = editor.value
  if (!ed) return
  ed.commands.setContent(markdownToTiptapDoc(value), { emitUpdate: false })
  lastEmittedValue.value = value
  emit('update:modelValue', value)
  syncCaret()
  syncEditorEmpty()
}

function insertVoiceTranscript(text: string) {
  const ed = editor.value
  if (!ed || props.planConfirmationVisible) return
  const value = currentEditorMarkdown()
  const { from, to } = ed.state.selection
  const docSize = ed.state.doc.content.size
  const atSaved = lastEditorSelection?.value === value ? lastEditorSelection : undefined
  const targetFrom = value === draftAtVoiceStart ? (atSaved?.from ?? from) : docSize
  const targetTo = value === draftAtVoiceStart ? (atSaved?.to ?? to) : docSize
  const prefix = ed.state.doc.textBetween(0, Math.min(targetFrom, docSize), '\n')
  const suffix = ed.state.doc.textBetween(Math.min(targetTo, docSize), docSize, '\n')
  const result = insertTranscriptAtCursor(prefix + suffix, prefix.length, prefix.length, text)
  const inserted = result.value.slice(prefix.length, result.value.length - suffix.length)
  ed.chain().focus().insertContentAt({ from: Math.min(targetFrom, docSize), to: Math.min(targetTo, docSize) }, inserted).run()
  emitEditorValue()
}

function onVoiceCancelClick() {
  sendAfterDictation.value = false
  shortcutPress = undefined
  voiceInput.cancel()
  void nextTick(() => voiceButtonRef.value?.focus())
}

const activity = computed(() => props.waitingInteraction ? 'waiting' : props.isStreaming ? 'streaming' : undefined)
// Keep the last palette and orbit only until the opacity transition finishes.
const glow = ref(activity.value)
watch(activity, (next, _, onCleanup) => {
  if (next || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
    glow.value = next
    return
  }
  const timer = window.setTimeout(() => { glow.value = undefined }, 220)
  onCleanup(() => window.clearTimeout(timer))
})

const showStopAction = computed(() => props.isStreaming &&
  (props.sendBlocked || (voiceInput.state === 'idle' && props.sendDisabled)))
const showSteerAction = computed(() => props.isStreaming && !showStopAction.value)
const primaryActionDisabled = computed(() => showStopAction.value ? props.stopDisabled :
  props.sendBlocked || (voiceInput.state === 'idle' && props.sendDisabled))
const primaryActionLabel = computed(() => {
  if (showStopAction.value) return t('shortcutStopStream')
  return props.isStreaming ? t('steerSend') : t('send')
})
const primaryActionTooltip = computed(() => {
  if (showStopAction.value) {
    return formatTooltipWithShortcut(
      t('shortcutStopStream'),
      formatActionShortcut('stop-stream', isMac, isDesktop, shortcutOverrides.value),
    )
  }
  return props.isStreaming ? t('steerSend') : undefined
})
function matchWorkbenchSlashCommand(text: string): SlashCommand | undefined {
  const match = /^\/([a-z\d_-]+)$/i.exec(text.trim())
  if (!match) return undefined
  const slug = match[1]!.toLowerCase()
  return props.slashCommands?.find(cmd => cmd.kind === 'workbench' && cmd.slash.toLowerCase() === slug)
}

function requestSend() {
  if (props.sendBlocked || composing.value) return
  const wbCommand = matchWorkbenchSlashCommand(props.modelValue)
  if (wbCommand && wbCommand.kind === 'workbench') {
    historyState = undefined
    setEditorPlainText('')
    emit('slashAction', wbCommand.slash)
    return
  }
  if (voiceInput.state === 'recording') {
    sendAfterDictation.value = true
    voiceInput.finish()
    return
  }
  if (voiceInput.state === 'transcribing') {
    sendAfterDictation.value = true
    return
  }
  historyState = undefined
  emit('send')
}
watch(() => voiceInput.completionRevision, () => {
  if (!sendAfterDictation.value) return
  sendAfterDictation.value = false
  void nextTick(() => { if (!props.sendDisabled) emit('send') })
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
const slashDismissed = ref(false)
const slashIndex = ref(0)
const slashMatches = computed(() => {
  if (!inputFocused.value || composing.value || slashDismissed.value || props.planConfirmationVisible || !caretIsFirstBlock.value || caretInCodeBlock.value) return []
  const query = slashQuery(caretText.value, caretOffset.value)
  return query === undefined ? [] : filterSlashCommands(props.slashCommands ?? [], query)
})
const mentionMenuId = useId()
const mentionDismissed = ref(false)
const mentionIndex = ref(0)
const mentionFiles = ref<string[]>([])
const mentionStatus = ref('')
const mention = computed(() => inputFocused.value && !composing.value && !mentionDismissed.value && !caretInCodeBlock.value && !props.planConfirmationVisible
  ? findFileMention(caretText.value, caretOffset.value)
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

let historyState: { index: number; draft: string } | undefined
let applyingHistory = false

watch(() => props.sessionId, () => {
  historyState = undefined
})

watch(() => props.modelValue, value => {
  slashDismissed.value = false
  mentionDismissed.value = false
  slashIndex.value = 0
  if (!applyingHistory && historyState && value !== props.promptHistory?.[historyState.index]) {
    historyState = undefined
  }
  if (composing.value || value === lastEmittedValue.value) return
  restoreEditorValue(value)
})

function restoreEditorValue(value = props.modelValue) {
  if (composing.value) return
  lastEmittedValue.value = value
  const ed = editor.value
  if (!ed) return
  if (tiptapDocToMarkdown(ed.state.doc) !== value) {
    ed.commands.setContent(markdownToTiptapDoc(value), { emitUpdate: false })
  }
  syncEditorEmpty()
  syncCaret()
}

watch([editor, () => props.placeholder, () => props.isStreaming, showPromptSuggestion], () => {
  syncEditorEmpty()
}, { flush: 'post' })

async function selectMention(path: string) {
  const activeMention = mention.value
  const ed = editor.value
  if (!activeMention || !ed) return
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
  replaceBeforeCaretWithFileMention(ed, activeMention.end - activeMention.start, reference)
  emitEditorValue()
}
watch(slashMatches, matches => {
  if (slashIndex.value >= matches.length) slashIndex.value = 0
})

async function completeSlashCommand(command: SlashCommand) {
  const raw = command.kind === 'workbench' ? `/${command.slash} ` : command.content
  const text = raw.endsWith(' ') ? raw : `${raw} `
  setEditorPlainText(text)
  slashDismissed.value = true
  await nextTick()
  focusAtEnd()
  slashDismissed.value = true
}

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

function openPendingImagePreview(file: File) {
  const url = previewUrls.value.get(file)
  if (!url) return
  openImageLightbox({ src: url, alt: file.name })
}

function revokePreviewUrl(url: string) {
  if (imageLightboxState.visible && imageLightboxState.src === url) {
    closeImageLightbox()
  }
  URL.revokeObjectURL(url)
}

function syncImagePreviews(files: File[]) {
  const currentSet = new Set(files)
  let changed = false
  for (const [file, url] of imagePreviewMap.entries()) {
    if (!currentSet.has(file)) {
      revokePreviewUrl(url)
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

const lastVoiceStage = ref<'recording' | 'transcribing'>('recording')
watch(() => voiceInput.state, (state) => {
  if (state === 'recording' || state === 'transcribing') {
    lastVoiceStage.value = state
  }
})

function onEditorBlur() {
  const ed = editor.value
  if (ed) {
    const { from, to } = ed.state.selection
    lastEditorSelection = { value: currentEditorMarkdown(), from, to }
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

function onEditorKeydown(e: KeyboardEvent): boolean {
  if (composing.value || e.isComposing || e.keyCode === 229) return false
  if (e.target instanceof Element && e.target.closest('.composer-file-token')) return false
  const ed = editor.value
  if (!ed) return false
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
      return true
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
      } else if (e.key === 'Tab') {
        const command = commands[slashIndex.value]
        if (command) void completeSlashCommand(command)
      } else {
        const command = commands[slashIndex.value]
        if (command) void selectSlashCommand(command)
      }
      return true
    }
  }
  if (showPromptSuggestion.value && plainKey) {
    if (e.key === 'Tab') {
      e.preventDefault()
      e.stopPropagation()
      void acceptPromptSuggestion()
      return true
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      emit('dismissPromptSuggestion')
      return true
    }
  }
  if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'e') {
    e.preventDefault()
    ed.chain().focus().toggleCode().run()
    return true
  }
  if (e.key === 'Tab' && !e.ctrlKey && !e.metaKey && !e.altKey) {
    if (ed.isActive('listItem')) {
      e.preventDefault()
      if (e.shiftKey) ed.commands.liftListItem('listItem')
      else ed.commands.sinkListItem('listItem')
      return true
    }
    if (ed.isActive('codeBlock')) {
      e.preventDefault()
      ed.commands.insertContent('  ')
      return true
    }
  }
  if (plainKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown') && props.promptHistory?.length) {
    const direction = e.key === 'ArrowUp' ? -1 : 1
    const sel = ed.state.selection
    const docSize = ed.state.doc.content.size
    const isEmpty = !props.modelValue.trim()
    const isCollapsed = sel.empty
    const nearBoundary = direction < 0
      ? (sel.from <= 1 || isEmpty || !props.modelValue.slice(0, sel.from - 1).includes('\n'))
      : (sel.to >= docSize - 1 || isEmpty || !props.modelValue.slice(Math.max(0, sel.to - 1)).includes('\n'))
    const canNavigate = direction < 0
      ? isCollapsed && nearBoundary
      : isCollapsed && historyState !== undefined && nearBoundary
    if (canNavigate) {
      const prompts = props.promptHistory
      const nextIndex = (historyState?.index ?? prompts.length) + direction
      if (nextIndex >= 0 && nextIndex <= prompts.length && (historyState || nextIndex < prompts.length)) {
        e.preventDefault()
        e.stopPropagation()
        applyingHistory = true
        let nextText = ''
        if (nextIndex === prompts.length && historyState) {
          nextText = historyState.draft
          historyState = undefined
        } else {
          const prompt = prompts[nextIndex]
          if (prompt !== undefined) {
            historyState = { index: nextIndex, draft: historyState?.draft ?? props.modelValue }
            nextText = prompt
          }
        }
        setEditorPlainText(nextText)
        void nextTick(() => {
          applyingHistory = false
          focusAtEnd()
        })
        return true
      }
    }
  }
  if (e.key === 'Enter') {
    if (e.shiftKey) {
      e.preventDefault()
      if (ed.isActive('codeBlock')) {
        ed.commands.insertContent('\n')
      } else if (ed.isActive('listItem')) {
        if (ed.state.selection.$from.parent.textContent === '') {
          ed.commands.liftListItem('listItem')
        } else {
          ed.commands.splitListItem('listItem')
        }
      } else {
        ed.commands.setHardBreak()
      }
      return true
    }
    e.preventDefault()
    requestSend()
    return true
  }
  return false
}

function openFilePicker() {
  fileInputRef.value?.click()
}

function addFiles(incoming: File[]) {
  if (incoming.length === 0) return
  if (props.planConfirmationVisible) return
  const result = mergePendingFiles(props.pendingFiles, incoming)
  if (result.skippedTooLarge.length > 0) {
    toast.warning(t('uploadSkippedTooLarge', { names: result.skippedTooLarge.join(', ') }))
  }
  if (result.addedCount > 0) {
    emit('filesChange', result.files)
  }
}

function getNativeFilePath(file: File) {
  return window.slimebotDesktop?.getPathForFile?.(file) || ''
}

function addFileCandidates(candidates: DroppedFileCandidate[]) {
  const { attachments, references } = classifyDroppedFiles(candidates, {
    workspaceDirectory: props.workingDirectory.trim(),
    isWindows: window.slimebotDesktop?.platform === 'win32',
  })
  addFiles(attachments)
  insertReferences(references)
}

function addDroppedFiles(transfer: DataTransfer) {
  const candidates = extractDroppedFiles(transfer, getNativeFilePath)
  if (candidates.some(candidate => candidate.isDirectory && !candidate.path)) {
    toast.warning(t('uploadFolderNotSupported'))
  }
  addFileCandidates(candidates)
}

function onFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  addFileCandidates(extractPickedFiles(files, getNativeFilePath))
}

function onEditorPaste(event: ClipboardEvent): boolean {
  if (composing.value) return false
  const files = extractPastedFiles(event.clipboardData)
  if (files.length > 0) {
    event.preventDefault()
    addFiles(files)
    return true
  }
  return false
}

function openEditorContextMenu(event: MouseEvent) {
  const ed = editor.value
  if (!ed) return
  event.preventDefault()
  const value = currentEditorMarkdown()
  let { from, to } = ed.state.selection
  if (from === to) {
    const domSel = ed.view.dom.ownerDocument.getSelection()
    if (domSel && !domSel.isCollapsed && domSel.anchorNode && domSel.focusNode
      && ed.view.dom.contains(domSel.anchorNode) && ed.view.dom.contains(domSel.focusNode)) {
      try {
        const a = ed.view.posAtDOM(domSel.anchorNode, domSel.anchorOffset)
        const b = ed.view.posAtDOM(domSel.focusNode, domSel.focusOffset)
        from = Math.min(a, b)
        to = Math.max(a, b)
      } catch {
        // Fall back to ProseMirror selection.
      }
    }
  }
  const selectedText = from === to ? '' : ed.state.doc.textBetween(from, to, '\n')
  editMenu.value = { x: event.clientX, y: event.clientY, sessionId: props.sessionId, value, from, to, selectedText }
}

const editorMenuItems = computed<AppContextMenuItem[]>(() => {
  const menu = editMenu.value
  const ed = editor.value
  if (!menu || !ed) return []
  const { from, to, value, selectedText, sessionId } = menu
  const hasSelection = from !== to
  const isCurrentDraft = () => props.sessionId === sessionId && editor.value === ed && currentEditorMarkdown() === value
  const replaceSelection = (text: string) => {
    // A pending clipboard permission prompt can outlive the draft it was opened from.
    if (!isCurrentDraft()) return
    ed.view.dom.focus()
    if (text === '') {
      ed.chain().deleteRange({ from, to }).setTextSelection(from).run()
    } else {
      ed.chain().insertContentAt({ from, to }, text).run()
    }
    emitEditorValue()
  }
  const copy = async () => {
    const copied = await copyTextToClipboard(selectedText)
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
          if (window.slimebotDesktop?.paste) {
            if (!isCurrentDraft()) return
            ed.commands.setTextSelection({ from, to })
            ed.view.focus()
            await window.slimebotDesktop.paste()
            return
          }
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
        ed.view.dom.focus()
        ed.commands.selectAll()
        syncCaret()
      },
    },
  ]
})

function focus() {
  const ed = editor.value
  if (!ed) return
  ed.view.dom.focus()
  if (lastEditorSelection?.value === currentEditorMarkdown()) {
    const maxPos = ed.state.doc.content.size
    ed.commands.setTextSelection({
      from: Math.min(lastEditorSelection.from, maxPos),
      to: Math.min(lastEditorSelection.to, maxPos),
    })
  }
  syncCaret()
}

function insertReferences(references: DroppedFileReference[]) {
  if (references.length === 0 || props.planConfirmationVisible) return
  const ed = editor.value
  if (!ed) return
  ed.view.dom.focus()
  insertFileMentionsInEditor(ed, references)
  emitEditorValue()
}

function focusAtEnd() {
  const ed = editor.value
  if (!ed) return
  ed.view.dom.focus()
  ed.commands.setTextSelection(ed.state.doc.content.size)
  syncCaret()
}


function getFileExt(name: string) {
  const parts = name.split('.')
  if (parts.length <= 1) return ''
  return parts[parts.length - 1]?.toUpperCase() || ''
}

const menuOpen = ref(false)
defineExpose({ focus, focusInput: focus, focusAtEnd, restoreEditorValue, addFiles, addDroppedFiles, insertReferences, menuOpen, voiceShortcut })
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

const BACKGROUND_TASKS_BAR_GRACE_MS = 250
const showBackgroundTasksBar = ref(Boolean(props.backgroundTasks && props.backgroundTasks.length > 0))
let backgroundTasksBarTimer: ReturnType<typeof setTimeout> | undefined

function clearBackgroundTasksBarTimer() {
  if (backgroundTasksBarTimer !== undefined) {
    clearTimeout(backgroundTasksBarTimer)
    backgroundTasksBarTimer = undefined
  }
}

watch(
  () => (props.backgroundTasks?.length ?? 0) > 0,
  (hasTasks) => {
    clearBackgroundTasksBarTimer()
    if (!hasTasks) {
      showBackgroundTasksBar.value = false
      return
    }
    if (showBackgroundTasksBar.value) return
    backgroundTasksBarTimer = setTimeout(() => {
      backgroundTasksBarTimer = undefined
      if ((props.backgroundTasks?.length ?? 0) > 0) showBackgroundTasksBar.value = true
    }, BACKGROUND_TASKS_BAR_GRACE_MS)
  },
)

onUnmounted(() => {
  clearBackgroundTasksBarTimer()
  window.removeEventListener('keydown', onDictationShortcut)
  window.removeEventListener('keyup', onDictationShortcutUp)
  window.removeEventListener('blur', onWindowBlur)
  for (const url of imagePreviewMap.values()) {
    revokePreviewUrl(url)
  }
  imagePreviewMap.clear()
})
</script>

<template>
  <div v-if="mention || slashMatches.length" class="composer-suggestions-anchor">
    <FileMentionMenu
      v-if="mention" :id="mentionMenuId" :files="mentionFiles" :active="mentionIndex" :status="t(mentionStatus)"
      @highlight="mentionIndex = $event" @select="selectMention"
    />
    <SlashCommandMenu
      v-else :id="slashMenuId" :commands="slashMatches" :active="slashIndex"
      @highlight="slashIndex = $event" @select="selectSlashCommand"
    />
  </div>
  <WorkspacePicker v-if="workspaceEditable" :path="workingDirectory" :editable="workspaceEditable" @select="emit('workspaceChange', $event)" />
  <BackgroundTasksBar
    v-else-if="showBackgroundTasksBar && backgroundTasks && backgroundTasks.length > 0"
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
  <div
    class="composer-shell rounded-xl"
    :data-activity="activity"
    :data-glow="glow"
  >
    <div class="input-container composer-focus-glow glass-card focus-ring rounded-xl">
      <div v-if="planConfirmationVisible" class="plan-confirm-inline" data-plan-confirmation="true">
        <div class="plan-confirm-copy">{{ t('planConfirmPrompt') }}</div>
        <div class="plan-confirm-actions">
          <button
            type="button"
            class="plan-confirm-btn plan-confirm-btn--cancel"
            @click="emit('planCancel')"
          >
            <span class="control-label">{{ t('planConfirmCancel') }}</span>
          </button>
          <button
            type="button"
            class="plan-confirm-btn plan-confirm-btn--execute"
            @click="emit('planExecute')"
          >
            <span class="control-label">{{ t('planConfirmExecute') }}</span>
          </button>
        </div>
      </div>
      <template v-else>
        <div v-if="pendingFiles.length > 0" class="px-3 pt-3 pb-1 flex flex-wrap gap-2">
          <div v-if="isStreaming" role="status" class="basis-full text-xs sb-text-muted">{{ t('uploadPendingStreaming') }}</div>
          <div
            v-for="(file, idx) in pendingFiles"
            :key="`${file.name}-${idx}`"
            class="chat-upload-chip group/tip inline-flex min-w-0 items-center gap-2 rounded-lg px-2 py-1 max-w-[260px]"
          >
            <button
              v-if="previewUrls.get(file)"
              type="button"
              class="chat-upload-preview-trigger inline-flex min-w-0 flex-1 items-center gap-2 text-left"
              :aria-label="file.name"
              @click="openPendingImagePreview(file)"
            >
              <img
                :src="previewUrls.get(file)"
                :alt="file.name"
                class="chat-upload-thumb"
              />
              <TruncationTooltip inherit-group :text="file.name" wrapper-class="min-w-0 flex-1" content-class="text-xs" />
              <span class="text-[10px] opacity-70 shrink-0">{{ getFileExt(file.name) }} {{ formatSize(file.size) }}</span>
            </button>
            <template v-else>
              <TruncationTooltip inherit-group :text="file.name" wrapper-class="min-w-0 flex-1" content-class="text-xs" />
              <span class="text-[10px] opacity-70 shrink-0">{{ getFileExt(file.name) }} {{ formatSize(file.size) }}</span>
            </template>
            <button type="button" class="opacity-80 hover:opacity-100 cursor-pointer shrink-0" @click="emit('removeFile', idx)">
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
          <EditorContent
            :editor="editor"
            class="composer-tiptap-host"
          />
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
              :aria-label="t('uploadAttachLabel')"
              v-tooltip="`${t('uploadAttachLabel')}\n${t('uploadDropHint')}`"
              @click="openFilePicker"
            >
              <MdiIcon :path="mdiPaperclip" :size="15" />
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
              :turn-metrics="turnMetrics"
              :is-streaming="isStreaming"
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
              <span class="min-w-0 max-w-[min(360px,42vw)] truncate">{{ triggerLabels.model }}</span>
              <span v-if="triggerLabels.thinking" class="composer-model-thinking min-w-0 truncate">{{ triggerLabels.thinking }}</span>
            </button>
            <div class="composer-voice-controls flex h-8 shrink-0 items-center"
              :class="{ 'composer-voice-pill': voiceInput.state !== 'idle' }">
              <div
                class="composer-voice-expand"
                :inert="voiceInput.state === 'idle' || undefined"
              >
                <div class="composer-voice-expand-inner">
                  <button
                    type="button"
                    class="composer-voice-cancel flex size-6 items-center justify-center rounded-full cursor-pointer"
                    v-tooltip="t('voiceCancelRecording')"
                    :aria-label="t('voiceCancelRecording')"
                    @pointerdown.prevent
                    @click="onVoiceCancelClick"
                  >
                    <MdiIcon :path="mdiClose" :size="13" />
                  </button>
                  <Transition name="voice-stage-fade" mode="out-in">
                    <div v-if="lastVoiceStage === 'recording'" key="recording" class="composer-voice-stage">
                      <span class="composer-voice-dot" aria-hidden="true" />
                      <span v-if="voiceInput.interimTranscript" class="composer-voice-preview" role="status">
                        {{ voiceInput.interimTranscript }}
                      </span>
                      <span class="composer-voice-timer tabular-nums" role="timer">{{ formatRecordingDuration(voiceInput.elapsedSeconds) }}</span>
                      <span class="composer-voice-wave" aria-hidden="true">
                        <span
                          v-for="(level, index) in voiceInput.audioLevels"
                          :key="index"
                          :style="{ height: `${Math.round(3 + level * 11)}px`, opacity: (0.45 + level * 0.47).toFixed(2) }"
                        />
                      </span>
                    </div>
                    <div v-else key="transcribing" class="composer-voice-stage">
                      <span class="composer-voice-transcribing" role="status">
                        <LoadingSpinner size-class="w-3 h-3" aria-hidden="true" />
                        <span class="truncate">{{ t('voiceTranscribing') }}</span>
                      </span>
                      <button v-if="voiceInput.canSkipPostProcessing" type="button" class="composer-voice-skip"
                        v-tooltip="t('voiceSkipCleanup')" @pointerdown.prevent @click="voiceInput.skipPostProcessing">
                        {{ t('voiceSkipCleanup') }}
                      </button>
                    </div>
                  </Transition>
                </div>
              </div>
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
                <Transition name="voice-icon-swap" mode="out-in">
                  <MdiIcon
                    :key="voiceInput.state === 'recording' ? 'check' : voiceUnavailable ? 'off' : 'mic'"
                    :path="voiceInput.state === 'recording' ? mdiCheck : voiceUnavailable ? mdiMicrophoneOff : mdiMicrophoneOutline"
                    :size="17"
                  />
                </Transition>
              </button>
            </div>
            <button
              type="button"
              v-tooltip="primaryActionTooltip"
              :aria-label="primaryActionLabel"
              class="composer-primary-action flex size-8 shrink-0 items-center justify-center rounded-full cursor-pointer"
              :class="showStopAction ? 'stop-btn' : 'send-btn'"
              :disabled="primaryActionDisabled"
              @click="onPrimaryAction"
            >
              <span v-if="showStopAction" class="composer-stop-icon" aria-hidden="true" />
              <CornerUpRight v-else-if="showSteerAction" class="composer-send-icon composer-send-icon--steer" :size="16" :stroke-width="2.2" aria-hidden="true" />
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
  display: inline-flex;
  align-items: center;
  justify-content: center;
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
  font-size: 13px;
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
  font-size: 12px;
  font-weight: 400;
}

.composer-voice-controls {
  border: 1px solid transparent;
  border-radius: 999px;
  padding-block: 2px;
  transition:
    padding-inline 280ms cubic-bezier(0.22, 1, 0.36, 1),
    background-color 300ms cubic-bezier(0.22, 1, 0.36, 1),
    border-color 300ms cubic-bezier(0.22, 1, 0.36, 1),
    box-shadow 300ms cubic-bezier(0.22, 1, 0.36, 1);
}

.composer-voice-expand {
  display: grid;
  grid-template-columns: 0fr;
  align-items: center;
  height: 100%;
  opacity: 0;
  transition: grid-template-columns 280ms cubic-bezier(0.22, 1, 0.36, 1), opacity 180ms ease;
}

.composer-voice-expand-inner {
  display: flex;
  align-items: center;
  height: 100%;
  min-width: 0;
  overflow: hidden;
  gap: 6px;
  white-space: nowrap;
  transform: translateX(6px);
  transition: transform 280ms cubic-bezier(0.22, 1, 0.36, 1);
}

.composer-voice-pill .composer-voice-expand {
  grid-template-columns: 1fr;
  opacity: 1;
}

.composer-voice-pill .composer-voice-expand-inner {
  transform: translateX(0);
}

.composer-voice-cancel,
.composer-voice-stage {
  flex-shrink: 0;
}

.composer-voice-stage {
  display: flex;
  align-items: center;
  gap: 6px;
  padding-inline-end: 6px;
}

.voice-stage-fade-enter-active,
.voice-stage-fade-leave-active {
  transition: opacity 180ms ease, transform 220ms cubic-bezier(0.22, 1, 0.36, 1);
}

.voice-stage-fade-enter-from {
  opacity: 0;
  transform: translateY(3px);
}

.voice-stage-fade-leave-to {
  opacity: 0;
  transform: translateY(-3px);
}

.voice-icon-swap-enter-active,
.voice-icon-swap-leave-active {
  transition: opacity 150ms ease, transform 220ms cubic-bezier(0.22, 1, 0.36, 1);
}

.voice-icon-swap-enter-from {
  opacity: 0;
  transform: scale(0.65) rotate(-18deg);
}

.voice-icon-swap-leave-to {
  opacity: 0;
  transform: scale(0.65) rotate(18deg);
}

.composer-voice-trigger {
  touch-action: none;
  user-select: none;
  width: 32px;
  height: 32px;
  border-radius: 12px;
  color: var(--text-secondary);
  cursor: pointer;
  transition:
    width 320ms cubic-bezier(0.22, 1, 0.36, 1),
    height 320ms cubic-bezier(0.22, 1, 0.36, 1),
    border-radius 320ms cubic-bezier(0.22, 1, 0.36, 1),
    background-color 240ms ease,
    color 240ms ease,
    box-shadow 260ms ease,
    transform 180ms ease;
}

.composer-voice-trigger--unavailable {
  color: var(--color-danger);
}

.composer-voice-trigger[aria-disabled="true"] {
  cursor: not-allowed;
}

.composer-voice-pill {
  padding-inline: 3px;
  border-color: var(--input-border);
  border-radius: 999px;
  background: var(--bg-subtle);
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.06);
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
  flex-shrink: 0;
  border-radius: 50%;
  background: var(--color-danger);
  animation: composer-voice-dot-pulse 1.8s cubic-bezier(0.4, 0, 0.6, 1) infinite;
}

@keyframes composer-voice-dot-pulse {
  0% { box-shadow: 0 0 0 0 rgba(239, 68, 68, 0.45); opacity: 1; }
  70% { box-shadow: 0 0 0 5px rgba(239, 68, 68, 0); opacity: 0.85; }
  100% { box-shadow: 0 0 0 0 rgba(239, 68, 68, 0); opacity: 1; }
}

.composer-voice-wave {
  display: flex;
  align-items: center;
  gap: 2px;
  width: 46px;
  height: 16px;
}

.composer-voice-wave span {
  width: 2px;
  flex-shrink: 0;
  border-radius: 999px;
  background: currentColor;
  transition: height 110ms cubic-bezier(0.22, 1, 0.36, 1), opacity 110ms ease;
}

@media (prefers-reduced-motion: reduce) {
  .composer-voice-controls,
  .composer-voice-expand,
  .composer-voice-expand-inner,
  .composer-voice-trigger,
  .composer-voice-wave span,
  .voice-stage-fade-enter-active,
  .voice-stage-fade-leave-active,
  .voice-icon-swap-enter-active,
  .voice-icon-swap-leave-active {
    transition: none !important;
  }
  .composer-voice-dot {
    animation: none;
  }
}

.composer-voice-preview {
  max-width: min(22vw, 180px);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1;
}

.composer-voice-timer {
  min-width: 25px;
  font-size: 11px;
  line-height: 1;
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

@property --composer-beam-angle {
  syntax: "<angle>";
  inherits: false;
  initial-value: 0deg;
}

@keyframes composer-orbit {
  to { --composer-beam-angle: 360deg; }
}

.composer-shell {
  --composer-color: var(--sb-brand);
  --composer-focus-halo: var(--primary-alpha-12);
}

:global(.dark) .composer-shell {
  --composer-focus-halo: var(--primary-alpha-18);
}

.composer-shell[data-glow="streaming"] {
  --composer-beam-mid: #818cf8;
  --composer-beam-tip: #38bdf8;
  --composer-beam-light: #c7d2fe;
}

.composer-shell[data-glow="waiting"] {
  --composer-color: var(--color-warning);
  --composer-focus-halo: var(--warning-alpha-12);
  --composer-beam-mid: #f59e0b;
  --composer-beam-tip: #fbbf24;
  --composer-beam-light: #fde68a;
}

.composer-focus-glow {
  --composer-focus-spread: 4px;
}

.composer-suggestions-anchor {
  position: relative;
  z-index: 25;
  height: 0;
}

.input-container.glass-card {
  background: var(--glass-composer);
  backdrop-filter: blur(20px) saturate(125%);
  box-shadow: var(--glass-rim), 0 4px 14px rgb(0 0 0 / 6%);
  transition: border-color 200ms ease, box-shadow 200ms ease;
}

.input-container.glass-card:focus-within {
  border-color: var(--composer-color);
  box-shadow: var(--glass-rim), 0 0 0 1px var(--composer-color), 0 0 0 var(--composer-focus-spread) var(--composer-focus-halo), 0 4px 14px rgb(0 0 0 / 6%);
}

.composer-shell[data-glow] {
  position: relative;
  isolation: isolate;
}

.composer-shell[data-glow] > .input-container {
  /* The idle composer is translucent. Keep the rotating halo behind an opaque surface. */
  position: relative;
  background: var(--bg-elevated);
  backdrop-filter: none;
}

.composer-shell[data-glow] > .input-container::before,
.composer-shell[data-glow]::after {
  content: "";
  position: absolute;
  pointer-events: none;
  border-radius: inherit;
  background: conic-gradient(from var(--composer-beam-angle),
    transparent 0deg, var(--composer-color) 48deg, var(--composer-beam-mid) 64deg,
    var(--composer-beam-tip) 76deg, var(--composer-beam-light) 82deg, transparent 100deg,
    transparent 180deg, var(--composer-color) 228deg, var(--composer-beam-mid) 244deg,
    var(--composer-beam-tip) 256deg, var(--composer-beam-light) 262deg, transparent 280deg);
  animation: composer-orbit 4.6s linear infinite;
  transition: opacity 220ms ease-out;
}

.composer-shell[data-glow] > .input-container::before {
  inset: -1px;
  padding: 1.5px;
  mask: linear-gradient(#000 0 0) content-box, linear-gradient(#000 0 0);
  -webkit-mask: linear-gradient(#000 0 0) content-box, linear-gradient(#000 0 0);
  -webkit-mask-composite: xor;
  mask-composite: exclude;
}

.composer-shell[data-glow]::after {
  inset: 0;
  z-index: -1;
  filter: blur(8px);
  opacity: 0.72;
}

.composer-shell[data-glow="streaming"]:focus-within::after {
  opacity: 1;
}

/* Also start transparent when the footer mounts mid-turn. */
@starting-style {
  .composer-shell[data-glow] > .input-container::before,
  .composer-shell[data-glow]::after,
  .composer-shell[data-glow]:focus-within::after { opacity: 0; }
}

.composer-shell[data-glow]:not([data-activity]) > .input-container::before,
.composer-shell[data-glow]:not([data-activity])::after { opacity: 0; }

@media (prefers-reduced-motion: reduce) {
  .composer-shell[data-glow] > .input-container::before,
  .composer-shell[data-glow]::after {
    content: none;
    animation: none;
    filter: none;
  }

  .composer-shell[data-glow] > .input-container {
    border-color: var(--composer-color);
  }
}

.composer-textarea-wrap {
  position: relative;
}

.chat-upload-preview-trigger {
  background: transparent;
  border: 0;
  padding: 0;
  color: inherit;
  cursor: zoom-in;
  border-radius: 6px;
}

.chat-upload-preview-trigger:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.composer-tiptap-host :deep(.composer-rich-input) {
  min-height: 76px;
  max-height: 220px;
  overflow-y: auto;
  overflow-wrap: break-word;
  cursor: text;
  color: var(--text-primary);
}

.composer-tiptap-host :deep(.composer-rich-input > :first-child) {
  margin-top: 0;
}

.composer-tiptap-host :deep(.composer-rich-input > :last-child) {
  margin-bottom: 0;
}

.composer-tiptap-host :deep(.composer-rich-input p) {
  margin: 0.25em 0;
}

.composer-tiptap-host :deep(.composer-rich-input h1),
.composer-tiptap-host :deep(.composer-rich-input h2),
.composer-tiptap-host :deep(.composer-rich-input h3) {
  margin: 0.35em 0 0.2em;
  font-weight: 650;
  line-height: 1.35;
}
.composer-tiptap-host :deep(.composer-rich-input h1) { font-size: 1.25em; }
.composer-tiptap-host :deep(.composer-rich-input h2) { font-size: 1.14em; }
.composer-tiptap-host :deep(.composer-rich-input h3) { font-size: 1.05em; }

.composer-tiptap-host :deep(.composer-rich-input ul),
.composer-tiptap-host :deep(.composer-rich-input ol) {
  margin: 0.25em 0;
  padding-left: 1.35em;
}
.composer-tiptap-host :deep(.composer-rich-input ul) { list-style-type: disc; }
.composer-tiptap-host :deep(.composer-rich-input ul ul) { list-style-type: circle; }
.composer-tiptap-host :deep(.composer-rich-input ol) { list-style-type: decimal; }
.composer-tiptap-host :deep(.composer-rich-input li) { margin: 0.1em 0; }
.composer-tiptap-host :deep(.composer-rich-input li > p) { margin: 0; }

.composer-tiptap-host :deep(.composer-rich-input blockquote) {
  margin: 0.3em 0;
  padding-left: 0.75em;
  border-left: 2.5px solid var(--border-subtle);
  color: var(--text-secondary);
}

.composer-tiptap-host :deep(.composer-rich-input code) {
  font-family: 'JetBrains Mono Variable', ui-monospace, monospace;
  font-size: 0.9em;
  padding: 0.08em 0.32em;
  border-radius: 4px;
  background: var(--primary-alpha-06);
}

.composer-tiptap-host :deep(.composer-rich-input pre) {
  margin: 0.35em 0;
  padding: 0.55em 0.75em;
  border-radius: 8px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
  overflow-x: auto;
}
.composer-tiptap-host :deep(.composer-rich-input pre code) {
  padding: 0;
  background: transparent;
  font-size: 0.88em;
}

.composer-tiptap-host :deep(.composer-rich-input hr) {
  margin: 0.5em 0;
  border: 0;
  border-top: 1px solid var(--border-subtle);
}

.composer-tiptap-host :deep(.composer-rich-input[data-empty='true']::before) {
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

.composer-tiptap-host :deep(.composer-file-token) {
  display: inline-flex;
  align-items: baseline;
  gap: 3px;
  max-width: 100%;
  margin: 0 1px;
  padding: 0 4px;
  border-radius: 4px;
  vertical-align: baseline;
  user-select: none;
  cursor: pointer;
  color: var(--sb-brand);
  text-decoration: underline;
  text-decoration-thickness: 1px;
  text-underline-offset: 2px;
  transition: background-color 140ms ease;
}

.composer-tiptap-host :deep(.composer-file-token:hover) {
  background: var(--primary-alpha-06);
}

.composer-tiptap-host :deep(.composer-file-token:focus-visible) {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.composer-tiptap-host :deep(.composer-file-token-label) {
  max-width: min(260px, 55vw);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.prompt-suggestion-overlay {
  position: absolute;
  inset: 0;
  padding: 0.875rem 1rem 0.25rem;
  font-size: 14px;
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
  font-size: 12px;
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
