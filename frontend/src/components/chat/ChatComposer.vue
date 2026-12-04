<script setup lang="ts">
import { computed, nextTick, onUnmounted, proxyRefs, ref, useId, watch } from 'vue'
import { mdiCheck, mdiClose, mdiMicrophoneOutline, mdiPaperclip, mdiSend, mdiStop } from '@mdi/js'
import { useI18n } from 'vue-i18n'
import ProviderIcon from '@/components/ui/ProviderIcon.vue'
import MdiIcon from '@/components/ui/MdiIcon.vue'
import LoadingSpinner from '@/components/ui/LoadingSpinner.vue'
import TruncationTooltip from '@/components/ui/TruncationTooltip.vue'
import type { SelectOption } from '@/components/ui/AppSelect.vue'
import { formatSize } from '@/utils/format'
import { extractPastedFiles, isImageFile, MAX_CHAT_UPLOAD_FILES, mergePendingFiles } from '@/utils/chatAttachments'
import { insertFileReferences } from '@/utils/droppedFiles'
import { useToast } from '@/composables/useToast'
import type { BackgroundTaskData, ContextUsageData } from '@/api/chatSocket'
import type { ApprovalMode } from '@/types/settings'
import WorkspacePicker from '@/components/chat/WorkspacePicker.vue'
import BackgroundTasksBar from '@/components/chat/BackgroundTasksBar.vue'
import ContextUsagePopover from '@/components/chat/ContextUsagePopover.vue'
import ComposerModelMenu from '@/components/chat/ComposerModelMenu.vue'
import SlashCommandMenu from '@/components/chat/SlashCommandMenu.vue'
import FileMentionMenu from '@/components/chat/FileMentionMenu.vue'
import { workspaceAPI } from '@/api/workspace'
import { findFileMention, insertFileMention } from '../../../../shared/chat-protocol/fileMentions.js'
import { filterSlashCommands, slashQuery, type SlashCommand, type WorkspaceCommand } from '@/utils/slashCommands'
import { composerModelTriggerLabels } from '@/utils/composerModelMenu'
import { normalizePromptSuggestion, shouldShowPromptSuggestion } from '@/utils/promptSuggestion'
import { useVoiceInput } from '@/composables/chat/useVoiceInput'
import { formatRecordingDuration, insertTranscriptAtCursor, VOICE_INPUT_ENABLED } from '@/utils/voiceInput'

const props = defineProps<{
  modelValue: string
  selectedModelId: string
  modelSelectOptions: SelectOption[]
  selectedThinkingLevel: string
  thinkingSelectOptions: SelectOption[]
  thinkingStatus?: string
  selectedSubagentModelId: string
  subagentModelSelectOptions: SelectOption[]
  modelOptionsCount: number
  sendDisabled: boolean
  stopDisabled: boolean
  isStreaming: boolean
  backgroundTasks?: BackgroundTaskData[]
  backgroundTaskCount?: number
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
  send: []
  stop: []
  stopBackground: []
  stopBackgroundTask: [taskId: string]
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
}>()

const textareaRef = ref<HTMLTextAreaElement | null>(null)
const fileInputRef = ref<HTMLInputElement | null>(null)
const { t } = useI18n()
const toast = useToast()
const voiceButtonRef = ref<HTMLButtonElement | null>(null)
const voiceInput = VOICE_INPUT_ENABLED ? proxyRefs(useVoiceInput(insertVoiceTranscript)) : undefined
const voiceButtonLabel = computed(() => t(voiceInput?.state === 'recording'
  ? 'voiceFinishRecording'
  : voiceInput?.state === 'transcribing' ? 'voiceTranscribing' : 'voiceStartRecording'))

async function insertVoiceTranscript(text: string) {
  const field = textareaRef.value
  if (!field || props.planConfirmationVisible) return
  const result = insertTranscriptAtCursor(field.value, field.selectionStart, field.selectionEnd, text)
  emit('update:modelValue', result.value)
  await nextTick()
  if (textareaRef.value !== field) return
  field.focus()
  field.setSelectionRange(result.caret, result.caret)
  resizeTextarea(field)
  syncCaret()
}

function onVoiceCancelClick() {
  voiceInput?.cancel()
  voiceButtonRef.value?.focus()
}

const showStopAction = computed(() => props.isStreaming && props.sendDisabled)
const primaryActionDisabled = computed(() => (showStopAction.value ? props.stopDisabled : props.sendDisabled))
const primaryActionLabel = computed(() => {
  if (showStopAction.value) return t('shortcutStopStream')
  return props.isStreaming ? t('steerSend') : t('send')
})
function onPrimaryAction() {
  if (showStopAction.value) {
    emit('stop')
    return
  }
  emit('send')
}
const imagePreviewMap = new Map<File, string>()
const previewUrls = ref<Map<File, string>>(new Map())
const slashMenuId = useId()
const inputFocused = ref(false)
const composing = ref(false)
const caret = ref(0)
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
const mention = computed(() => inputFocused.value && !composing.value && !mentionDismissed.value && !props.planConfirmationVisible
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
  emit('update:modelValue', suggestion)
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

watch(() => props.modelValue, () => {
  slashDismissed.value = false
  mentionDismissed.value = false
  slashIndex.value = 0
})

async function selectMention(path: string) {
  if (!mention.value) return
  const result = insertFileMention(props.modelValue, mention.value, path)
  emit('update:modelValue', result.value)
  await nextTick()
  const field = textareaRef.value
  if (!field) return
  field.focus()
  field.setSelectionRange(result.caret, result.caret)
  syncCaret()
}
watch(slashMatches, matches => {
  if (slashIndex.value >= matches.length) slashIndex.value = 0
})

function syncCaret() {
  const field = textareaRef.value
  caret.value = field?.selectionStart === field?.selectionEnd ? field?.selectionStart ?? 0 : -1
}

async function selectSlashCommand(command: SlashCommand) {
  if (command.kind === 'workbench') {
    emit('update:modelValue', '')
    emit('slashAction', command.slash)
    return
  }
  emit('update:modelValue', command.content)
  await nextTick()
  const field = textareaRef.value
  if (!field) return
  field.focus()
  field.setSelectionRange(command.content.length, command.content.length)
  resizeTextarea(field)
  syncCaret()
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

function resizeTextarea(el: HTMLTextAreaElement) {
  el.style.height = 'auto'
  el.style.height = `${el.scrollHeight}px`
}

function onTextareaInput(e: Event) {
  const el = e.target as HTMLTextAreaElement
  resizeTextarea(el)
  syncCaret()
  emit('update:modelValue', el.value)
}

function onTextareaKeydown(e: KeyboardEvent) {
  if (e.isComposing || e.keyCode === 229) return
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
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    emit('send')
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
  if (result.skippedOverflow > 0) {
    toast.warning(t('uploadSkippedOverflow', { max: MAX_CHAT_UPLOAD_FILES }))
  }
  if (result.addedCount > 0) {
    emit('filesChange', result.files)
  }
}

function onFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  addFiles(Array.from(input.files || []))
  input.value = ''
}

function onTextareaPaste(event: ClipboardEvent) {
  const files = extractPastedFiles(event.clipboardData)
  if (files.length === 0) return
  event.preventDefault()
  addFiles(files)
}

function focus() {
  textareaRef.value?.focus()
}

async function insertReferences(paths: string[]) {
  if (paths.length === 0 || props.planConfirmationVisible) return
  if (props.isStreaming) {
    toast.warning(t('uploadBlockedStreaming'))
    return
  }
  const field = textareaRef.value
  if (!field) return
  const result = insertFileReferences(field.value, field.selectionStart, field.selectionEnd, paths)
  if (result.value === field.value) return
  emit('update:modelValue', result.value)
  await nextTick()
  if (textareaRef.value !== field) return
  field.focus()
  field.setSelectionRange(result.caret, result.caret)
  resizeTextarea(field)
  syncCaret()
}

function focusAtEnd() {
  const textarea = textareaRef.value
  if (!textarea) return
  textarea.focus()
  textarea.setSelectionRange(textarea.value.length, textarea.value.length)
  resizeTextarea(textarea)
  syncCaret()
}

defineExpose({ focus, focusAtEnd, addFiles, insertReferences })

function getFileExt(name: string) {
  const parts = name.split('.')
  if (parts.length <= 1) return ''
  return parts[parts.length - 1]?.toUpperCase() || ''
}

const menuOpen = ref(false)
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

watch([() => props.sessionId, () => props.planConfirmationVisible], () => {
  menuOpen.value = false
  voiceInput?.cancel()
})

watch(
  () => props.modelValue,
  () => {
    void nextTick(() => {
      if (textareaRef.value) {
        resizeTextarea(textareaRef.value)
      }
    })
  },
)

onUnmounted(() => {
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
    @stop-task="emit('stopBackgroundTask', $event)"
    @stop-all="emit('stopBackground')"
  />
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
      <textarea
        ref="textareaRef"
        data-chat-composer-input="true"
        :value="modelValue"
        class="textarea-primary block w-full resize-none border-0 outline-none bg-transparent px-4 pt-3.5 pb-1 text-sm leading-relaxed min-h-[76px] max-h-[220px] overflow-y-auto"
        :placeholder="showPromptSuggestion ? '' : (isStreaming ? t('steerPlaceholder') : placeholder)"
        rows="1"
        @keydown="onTextareaKeydown"
        @input="onTextareaInput"
        @focus="inputFocused = true; mentionDismissed = false; syncCaret()"
        @blur="inputFocused = false"
        @compositionstart="composing = true"
        @compositionend="composing = false; syncCaret()"
        @keyup="syncCaret"
        @click="syncCaret"
        @select="syncCaret"
        :aria-controls="mentionFiles.length ? mentionMenuId : slashMatches.length ? slashMenuId : undefined"
        :aria-activedescendant="mentionFiles.length ? `${mentionMenuId}-${mentionIndex}` : slashMatches.length ? `${slashMenuId}-${slashIndex}` : undefined"
        @paste="onTextareaPaste"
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
    <p v-if="VOICE_INPUT_ENABLED && voiceInput?.interimTranscript" class="composer-voice-preview truncate px-4 pt-1 text-xs" v-tooltip="voiceInput.interimTranscript">
      {{ voiceInput.interimTranscript }}
    </p>
    <div class="relative flex items-center justify-between gap-2 px-3 pt-0.5 pb-2 z-10">
      <div class="flex min-w-0 items-center gap-1.5">
        <button
          type="button"
          class="w-8 h-8 flex items-center justify-center rounded-xl transition-all duration-150 cursor-pointer flex-shrink-0 attach-btn"
          :disabled="isStreaming || pendingFiles.length >= MAX_CHAT_UPLOAD_FILES"
          :aria-label="t('uploadTipLine1')"
          v-tooltip="`${t('uploadTipLine1')}\n${t('uploadTipLine2')}`"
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
          v-tooltip="modelTriggerTitle"
          @click="menuOpen = !menuOpen"
        >
          <ProviderIcon v-if="currentModel?.icon || currentModel?.providerProtocol" :icon="currentModel.icon" :protocol="currentModel.providerProtocol" :size="15" />
          <span class="min-w-0 max-w-[150px] truncate">{{ triggerLabels.model }}</span>
          <span v-if="triggerLabels.thinking" class="composer-model-thinking min-w-0 truncate">{{ triggerLabels.thinking }}</span>
        </button>
        <div
          v-if="VOICE_INPUT_ENABLED && voiceInput && voiceInput.voiceStatus?.enabled !== false"
          class="composer-voice-controls flex h-8 shrink-0 items-center"
          :class="{ 'composer-voice-controls--recording': voiceInput.state === 'recording' }"
        >
          <template v-if="voiceInput.state === 'recording'">
            <span class="composer-voice-levels" aria-hidden="true">
              <span v-for="(level, index) in voiceInput.audioLevels" :key="index" :style="{ transform: `scaleY(${0.22 + level * 0.78})` }" />
            </span>
            <span class="composer-voice-timer tabular-nums" role="timer">{{ formatRecordingDuration(voiceInput.elapsedSeconds) }}</span>
            <button
              type="button"
              class="composer-voice-cancel flex size-6 items-center justify-center rounded-lg cursor-pointer"
              v-tooltip="t('voiceCancelRecording')"
              :aria-label="t('voiceCancelRecording')"
              @click="onVoiceCancelClick"
            >
              <MdiIcon :path="mdiClose" :size="13" />
            </button>
          </template>
          <button
            ref="voiceButtonRef"
            type="button"
            class="composer-voice-trigger flex w-8 h-8 items-center justify-center rounded-xl cursor-pointer"
            :class="{ 'attach-btn': voiceInput.state === 'idle' }"
            v-tooltip="voiceInput.state === 'idle' ? t('voiceRecordingHint') : voiceButtonLabel"
            :aria-label="voiceButtonLabel"
            :aria-busy="voiceInput.state === 'transcribing' ? true : undefined"
            :disabled="voiceInput.state === 'transcribing'"
            @pointerdown="voiceInput.onPointerDown"
            @pointerup="voiceInput.onPointerUp"
            @pointercancel="voiceInput.onPointerCancel"
            @lostpointercapture="voiceInput.onPointerCancel"
            @contextmenu.prevent
            @click="voiceInput.onClick"
          >
            <LoadingSpinner v-if="voiceInput.state === 'transcribing'" size-class="w-3.5 h-3.5" aria-hidden="true" />
            <MdiIcon v-else :path="voiceInput.state === 'recording' ? mdiCheck : mdiMicrophoneOutline" :size="15" />
          </button>
        </div>
        <button
          type="button"
          v-tooltip="showStopAction || isStreaming ? primaryActionLabel : undefined"
          :aria-label="primaryActionLabel"
          class="w-8 h-8 flex items-center justify-center rounded-xl transition-all duration-150 cursor-pointer flex-shrink-0"
          :class="primaryActionDisabled ? 'send-btn-disabled' : (showStopAction ? 'stop-btn' : 'send-btn btn-primary')"
          :disabled="primaryActionDisabled"
          @click="onPrimaryAction"
        >
          <MdiIcon :path="showStopAction ? mdiStop : mdiSend" :size="15" />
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
  color: var(--text-secondary);
}

.composer-voice-trigger:disabled {
  cursor: wait;
}

.composer-voice-controls--recording {
  gap: 2px;
  padding-left: 6px;
  border-radius: 12px;
  background: var(--danger-alpha-04);
  color: var(--color-danger);
}

.composer-voice-controls--recording .composer-voice-trigger {
  width: 25px;
  height: 26px;
  color: inherit;
}

.composer-voice-controls--recording button:hover {
  background: var(--danger-alpha-20);
}

.composer-voice-controls button:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
}

.composer-voice-levels {
  display: flex;
  align-items: center;
  gap: 2px;
  height: 12px;
}

.composer-voice-levels span {
  width: 2px;
  height: 100%;
  border-radius: 2px;
  background: currentColor;
}

.composer-voice-timer {
  min-width: 25px;
  font-size: 11px;
  text-align: center;
}

.composer-voice-preview {
  color: var(--text-secondary);
}

.input-container.glass-card {
  background: var(--glass-composer);
  backdrop-filter: blur(20px) saturate(125%);
  box-shadow: var(--glass-rim), 0 4px 14px rgb(0 0 0 / 6%);
}

.composer-textarea-wrap {
  position: relative;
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
